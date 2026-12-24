package anim3d_test

import (
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"math"
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/anim3d"
	"github.com/nsgo-dev/nsgo-game/pkg/gltf"
	"github.com/nsgo-dev/nsgo-game/pkg/loaderr"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
)

// makeHairRig builds a simple rig:
// 0: Root (0,0,0) -> 1: Head (0, 1.5, 0) -> 2..6: Hair1..Hair5 hanging straight down (-Y) by segLen each.
func makeHairRig(t *testing.T, segLen float32) *anim3d.Rig {
	t.Helper()
	bones := []anim3d.BoneDesc{
		{Name: "Root", Parent: -1, Rest: math3d.TransformIdentity()},
		{Name: "Head", Parent: 0, Rest: math3d.Transform{Pos: math3d.Vec3{Y: 1.5}, Rot: math3d.QuatIdentity(), Scale: math3d.Vec3One()}},
		{Name: "Hair1", Parent: 1, Rest: math3d.Transform{Pos: math3d.Vec3{Y: 0.1}, Rot: math3d.QuatIdentity(), Scale: math3d.Vec3One()}},
		{Name: "Hair2", Parent: 2, Rest: math3d.Transform{Pos: math3d.Vec3{Y: -segLen}, Rot: math3d.QuatIdentity(), Scale: math3d.Vec3One()}},
		{Name: "Hair3", Parent: 3, Rest: math3d.Transform{Pos: math3d.Vec3{Y: -segLen}, Rot: math3d.QuatIdentity(), Scale: math3d.Vec3One()}},
		{Name: "Hair4", Parent: 4, Rest: math3d.Transform{Pos: math3d.Vec3{Y: -segLen}, Rot: math3d.QuatIdentity(), Scale: math3d.Vec3One()}},
		{Name: "Hair5", Parent: 5, Rest: math3d.Transform{Pos: math3d.Vec3{Y: -segLen}, Rot: math3d.QuatIdentity(), Scale: math3d.Vec3One()}},
	}
	rig, err := anim3d.NewRigFromBones(bones)
	if err != nil {
		t.Fatalf("NewRigFromBones: %v", err)
	}
	return rig
}

func rigWorldPositions(rig *anim3d.Rig, pose anim3d.Pose, modelWorld math3d.Mat4) []math3d.Vec3 {
	n := rig.JointCount()
	mats := make([]math3d.Mat4, n)
	out := make([]math3d.Vec3, n)
	var eval func(int)
	done := make([]bool, n)
	eval = func(i int) {
		if done[i] {
			return
		}
		p := rig.Parent(i)
		tr := rig.RestTransform(i)
		if i < len(pose.Joints) {
			tr = pose.Joints[i]
		}
		if p < 0 {
			mats[i] = modelWorld.Mul(tr.ToMat4())
		} else {
			eval(p)
			mats[i] = mats[p].Mul(tr.ToMat4())
		}
		out[i] = math3d.Vec3{X: mats[i][12], Y: mats[i][13], Z: mats[i][14]}
		done[i] = true
	}
	for i := range n {
		eval(i)
	}
	return out
}

func TestSpringBonesAtRestStaysAtRest(t *testing.T) {
	rig := makeHairRig(t, 0.15)
	rest := rig.RestPose()

	for _, tc := range []struct {
		name    string
		gravity math3d.Vec3
	}{
		{"zero-gravity", math3d.Vec3Zero()},
		{"downward-gravity-aligned", math3d.Vec3{Y: -1}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			springs := anim3d.NewSpringBones(rig, anim3d.SpringChain{
				Root: "Hair1", Tip: "Hair5",
				Stiffness: 0.8, Drag: 0.4, Gravity: tc.gravity, Radius: 0.02,
			})
			modelWorld := math3d.Mat4Identity()
			wantPos := rigWorldPositions(rig, rest, modelWorld)

			var got anim3d.Pose
			for range 60 {
				got = springs.Apply(rest, modelWorld, 1.0/60.0)
			}
			gotPos := rigWorldPositions(rig, got, modelWorld)
			for i := range wantPos {
				if !gotPos[i].ApproxEqual(wantPos[i], 1e-5) {
					t.Fatalf("joint %d (%s) drifted at rest: got=%v want=%v", i, rig.BoneName(i), gotPos[i], wantPos[i])
				}
			}
			for i := range rest.Joints {
				if !got.Joints[i].Rot.ApproxEqual(rest.Joints[i].Rot, 1e-5) {
					t.Fatalf("joint %d rotation changed at rest: got=%v want=%v", i, got.Joints[i].Rot, rest.Joints[i].Rot)
				}
			}
		})
	}
}

func TestSpringBonesSwingsAndSettlesAfterRootMove(t *testing.T) {
	const segLen float32 = 0.15
	rig := makeHairRig(t, segLen)
	rest := rig.RestPose()
	springs := anim3d.NewSpringBones(rig, anim3d.SpringChain{
		Root: "Hair1", Tip: "Hair5",
		Stiffness: 1.0, Drag: 0.35, Gravity: math3d.Vec3{Y: -1}, Radius: 0.02,
	})

	// Start at rest at X=0.
	springs.Apply(rest, math3d.Mat4Identity(), 1.0/60.0)

	// Move root smoothly along +X over 10 frames so hair trails behind (-X).
	var maxLag float32
	var curX float32
	for step := 1; step <= 10; step++ {
		curX = float32(step) * 0.08
		mw := math3d.Translate(math3d.Vec3{X: curX})
		out := springs.Apply(rest, mw, 1.0/60.0)
		pos := rigWorldPositions(rig, out, mw)

		// Verify bone segment lengths are preserved strictly.
		for j := 2; j < 6; j++ {
			d := pos[j+1].Dist(pos[j])
			if !(math.Abs(float64(d-segLen)) <= 1e-4) {
				t.Fatalf("step %d segment %d->%d length = %v, want %v", step, j, j+1, d, segLen)
			}
		}
		// Hair5 should lag behind Hair1 in X (pos[6].X < pos[2].X).
		lag := pos[2].X - pos[6].X
		maxLag = max(maxLag, lag)
	}
	if !(maxLag >= 0.05) {
		t.Fatalf("expected noticeable trailing swing after root move, got maxLag=%v", maxLag)
	}

	// Stop moving root and let the chain swing and settle back to vertical rest.
	finalWorld := math3d.Translate(math3d.Vec3{X: curX})
	restFinalPos := rigWorldPositions(rig, rest, finalWorld)
	var settled anim3d.Pose
	for range 240 {
		settled = springs.Apply(rest, finalWorld, 1.0/60.0)
	}
	settledPos := rigWorldPositions(rig, settled, finalWorld)
	if !settledPos[6].ApproxEqual(restFinalPos[6], 2e-3) {
		t.Fatalf("chain did not settle: tip=%v want=%v", settledPos[6], restFinalPos[6])
	}
}

func TestSpringBonesSphereCapsulePlaneColliders(t *testing.T) {
	t.Run("sphere-never-penetrates", func(t *testing.T) {
		const segLen float32 = 0.15
		const hitRadius float32 = 0.02
		const sphereRadius float32 = 0.15
		rig := makeHairRig(t, segLen)
		rest := rig.RestPose()

		springs := anim3d.NewSpringBones(rig, anim3d.SpringChain{
			Root: "Hair1", Tip: "Hair5",
			Stiffness: 0.6, Drag: 0.3, Gravity: math3d.Vec3{Y: -1}, Radius: hitRadius,
		})
		// Place sphere right in the path of the hair when wind blows toward +X.
		sphereOff := math3d.Vec3{X: 0.12, Y: -0.20, Z: 0}
		springs.AddCollider(anim3d.SphereCollider{
			Bone:   "Head",
			Offset: sphereOff,
			Radius: sphereRadius,
		})
		springs.SetWind(math3d.Vec3{X: 3.0})

		mw := math3d.Mat4Identity()
		minAllowed := sphereRadius + hitRadius - 1e-4

		for step := range 120 {
			out := springs.Apply(rest, mw, 1.0/60.0)
			pos := rigWorldPositions(rig, out, mw)
			sphereCenter := pos[1].Add(sphereOff)
			for j := 3; j <= 6; j++ {
				dist := pos[j].Dist(sphereCenter)
				if !(dist >= minAllowed) {
					t.Fatalf("step %d joint %d penetrated sphere: dist=%v < %v", step, j, dist, minAllowed)
				}
			}
			for j := 2; j < 6; j++ {
				if d := pos[j+1].Dist(pos[j]); !(math.Abs(float64(d-segLen)) <= 1e-4) {
					t.Fatalf("step %d segment %d length=%v want %v", step, j, d, segLen)
				}
			}
		}
	})

	t.Run("sphere-inside-keeps-joint-inside", func(t *testing.T) {
		rig := makeHairRig(t, 0.15)
		rest := rig.RestPose()
		springs := anim3d.NewSpringBones(rig, anim3d.SpringChain{
			Root: "Hair1", Tip: "Hair3",
			Stiffness: 0.2, Drag: 0.2, Radius: 0.02,
		})
		centerOff := math3d.Vec3{Y: -0.1}
		const r float32 = 0.25
		springs.AddCollider(anim3d.SphereCollider{
			Bone:   "Head",
			Offset: centerOff,
			Radius: r,
			Inside: true,
		})
		springs.SetWind(math3d.Vec3{X: 5.0})
		mw := math3d.Mat4Identity()
		for step := range 60 {
			out := springs.Apply(rest, mw, 1.0/60.0)
			pos := rigWorldPositions(rig, out, mw)
			c := pos[1].Add(centerOff)
			if dist := pos[3].Dist(c); !(dist <= (r-0.02)+1e-3) {
				t.Fatalf("step %d joint escaped inside sphere: dist=%v > %v", step, dist, r-0.02)
			}
		}
	})

	t.Run("capsule-never-penetrates", func(t *testing.T) {
		const hitRadius float32 = 0.02
		const capRadius float32 = 0.12
		rig := makeHairRig(t, 0.15)
		rest := rig.RestPose()
		springs := anim3d.NewSpringBones(rig, anim3d.SpringChain{
			Root: "Hair1", Tip: "Hair5",
			Stiffness: 0.5, Drag: 0.3, Gravity: math3d.Vec3{Y: -1}, Radius: hitRadius,
		})
		p0Off := math3d.Vec3{X: 0.10, Y: -0.05, Z: 0}
		p1Off := math3d.Vec3{X: 0.10, Y: -0.45, Z: 0}
		springs.AddCollider(anim3d.CapsuleCollider{
			Bone:   "Head",
			Offset: p0Off,
			Tail:   p1Off,
			Radius: capRadius,
		})
		springs.SetWind(math3d.Vec3{X: 3.5})

		mw := math3d.Mat4Identity()
		minAllowed := capRadius + hitRadius - 1e-4
		for step := range 120 {
			out := springs.Apply(rest, mw, 1.0/60.0)
			pos := rigWorldPositions(rig, out, mw)
			a := pos[1].Add(p0Off)
			b := pos[1].Add(p1Off)
			seg := b.Sub(a)
			for j := 3; j <= 6; j++ {
				u := math3d.Clamp(pos[j].Sub(a).Dot(seg)/seg.LenSq(), 0, 1)
				closest := a.Add(seg.Scale(u))
				if dist := pos[j].Dist(closest); !(dist >= minAllowed) {
					t.Fatalf("step %d joint %d penetrated capsule: dist=%v < %v", step, j, dist, minAllowed)
				}
			}
		}
	})

	t.Run("plane-never-penetrates", func(t *testing.T) {
		const hitRadius float32 = 0.02
		rig := makeHairRig(t, 0.15)
		rest := rig.RestPose()
		springs := anim3d.NewSpringBones(rig, anim3d.SpringChain{
			Root: "Hair1", Tip: "Hair5",
			Stiffness: 0.5, Drag: 0.3, Gravity: math3d.Vec3{Y: -1}, Radius: hitRadius,
		})
		// Vertical plane at X = 0.05 with normal (-1, 0, 0) keeps hair at X <= 0.05 - hitRadius.
		planeOff := math3d.Vec3{X: 0.05, Y: 0, Z: 0}
		planeNorm := math3d.Vec3{X: -1, Y: 0, Z: 0}
		springs.AddCollider(anim3d.PlaneCollider{
			Bone:   "Head",
			Offset: planeOff,
			Normal: planeNorm,
		})
		springs.SetWind(math3d.Vec3{X: 4.0})

		mw := math3d.Mat4Identity()
		for step := range 120 {
			out := springs.Apply(rest, mw, 1.0/60.0)
			pos := rigWorldPositions(rig, out, mw)
			p0 := pos[1].Add(planeOff)
			for j := 3; j <= 6; j++ {
				sd := pos[j].Sub(p0).Dot(planeNorm)
				if !(sd >= hitRadius-1e-4) {
					t.Fatalf("step %d joint %d penetrated plane: signedDist=%v < %v", step, j, sd, hitRadius)
				}
			}
		}
	})
}

func TestSpringBonesColliderGroups(t *testing.T) {
	rig := makeHairRig(t, 0.15)
	rest := rig.RestPose()

	// Chain only subscribes to "head", not "other".
	springs := anim3d.NewSpringBones(rig, anim3d.SpringChain{
		Root: "Hair1", Tip: "Hair5",
		Stiffness: 0.4, Drag: 0.3, Radius: 0.02,
		ColliderGroups: []string{"head"},
	})
	// Blocking plane in unrelated group "other" must NOT block the chain.
	springs.AddColliderGroup("other", anim3d.PlaneCollider{
		Bone:   "Head",
		Offset: math3d.Vec3{X: 0.02},
		Normal: math3d.Vec3{X: -1},
	})
	springs.SetWind(math3d.Vec3{X: 3.0})

	mw := math3d.Mat4Identity()
	var out anim3d.Pose
	for range 60 {
		out = springs.Apply(rest, mw, 1.0/60.0)
	}
	pos := rigWorldPositions(rig, out, mw)
	if !(pos[6].X > 0.10) {
		t.Fatalf("chain should ignore unrelated collider group, got tip X=%v", pos[6].X)
	}
}

func TestSpringBonesResetRemovesVelocity(t *testing.T) {
	rig := makeHairRig(t, 0.15)
	rest := rig.RestPose()

	withReset := anim3d.NewSpringBones(rig, anim3d.SpringChain{
		Root: "Hair1", Tip: "Hair5",
		Stiffness: 0.8, Drag: 0.2, Gravity: math3d.Vec3{Y: -1}, Radius: 0.02,
	})
	withoutReset := anim3d.NewSpringBones(rig, anim3d.SpringChain{
		Root: "Hair1", Tip: "Hair5",
		Stiffness: 0.8, Drag: 0.2, Gravity: math3d.Vec3{Y: -1}, Radius: 0.02,
	})

	// Build up velocity on both.
	for step := range 10 {
		mw := math3d.Translate(math3d.Vec3{X: float32(step) * 0.1})
		withReset.Apply(rest, mw, 1.0/60.0)
		withoutReset.Apply(rest, mw, 1.0/60.0)
	}

	// Teleport 10 meters away.
	teleportWorld := math3d.Translate(math3d.Vec3{X: 10})
	withReset.Reset()

	poseAfterReset := withReset.Apply(rest, teleportWorld, 1.0/60.0)
	poseWithoutReset := withoutReset.Apply(rest, teleportWorld, 1.0/60.0)

	restTeleportPos := rigWorldPositions(rig, rest, teleportWorld)
	resetPos := rigWorldPositions(rig, poseAfterReset, teleportWorld)
	noResetPos := rigWorldPositions(rig, poseWithoutReset, teleportWorld)

	// After Reset(), the chain must be strictly at rest with zero deflection.
	if !resetPos[6].ApproxEqual(restTeleportPos[6], 1e-5) {
		t.Fatalf("after Reset, tip=%v want rest=%v", resetPos[6], restTeleportPos[6])
	}
	// Without Reset(), teleporting must create a large trailing deflection.
	if !(noResetPos[6].Dist(restTeleportPos[6]) >= 0.2) {
		t.Fatalf("expected large deflection without Reset, got dist=%v", noResetPos[6].Dist(restTeleportPos[6]))
	}
}

func TestSpringBonesWindAndDeterminism(t *testing.T) {
	rig := makeHairRig(t, 0.15)
	rest := rig.RestPose()

	run := func() anim3d.Pose {
		s := anim3d.NewSpringBones(rig, anim3d.SpringChain{
			Root: "Hair1", Tip: "Hair5",
			Stiffness: 0.8, Drag: 0.4, Gravity: math3d.Vec3{Y: -1}, Radius: 0.02,
		})
		s.SetWind(math3d.Vec3{X: 1.5, Z: 0.5})
		if got := s.Wind(); !got.ApproxEqual(math3d.Vec3{X: 1.5, Z: 0.5}, 1e-6) {
			t.Fatalf("Wind() = %v", got)
		}
		var out anim3d.Pose
		for step := range 45 {
			mw := math3d.Translate(math3d.Vec3{Z: float32(step) * 0.01})
			out = s.Apply(rest, mw, 1.0/60.0)
		}
		return out.Clone()
	}

	a := run()
	b := run()

	for i := range a.Joints {
		if a.Joints[i] != b.Joints[i] {
			t.Fatalf("non-deterministic pose at joint %d: a=%+v b=%+v", i, a.Joints[i], b.Joints[i])
		}
	}

	mw := math3d.Translate(math3d.Vec3{Z: 44 * 0.01})
	pos := rigWorldPositions(rig, a, mw)
	restPos := rigWorldPositions(rig, rest, mw)
	if !(pos[6].X > restPos[6].X+0.05) {
		t.Fatalf("wind along +X did not displace tip: got X=%v rest X=%v", pos[6].X, restPos[6].X)
	}
}

func TestSpringBonesRotationAxisConstraint(t *testing.T) {
	rig := makeHairRig(t, 0.15)
	rest := rig.RestPose()

	// Constrain every joint to hinge only around local X axis (motion only in Y-Z plane, X stays 0!).
	springs := anim3d.NewSpringBones(rig, anim3d.SpringChain{
		Root: "Hair1", Tip: "Hair5",
		Stiffness: 0.6, Drag: 0.3, Gravity: math3d.Vec3{Y: -1},
		RotationAxis: math3d.Vec3{X: 1},
	})
	// Blow diagonal wind in X and Z.
	springs.SetWind(math3d.Vec3{X: 2.5, Z: 2.0})

	mw := math3d.Mat4Identity()
	var out anim3d.Pose
	for range 60 {
		out = springs.Apply(rest, mw, 1.0/60.0)
	}
	pos := rigWorldPositions(rig, out, mw)
	// Z must displace significantly, while X must stay strictly near 0.
	if !(math.Abs(float64(pos[6].Z)) >= 0.05) {
		t.Fatalf("expected hinge motion in Z, got tip=%v", pos[6])
	}
	for j := 2; j <= 6; j++ {
		if !(math.Abs(float64(pos[j].X)) <= 1e-4) {
			t.Fatalf("joint %d violated X-axis hinge constraint: pos=%v", j, pos[j])
		}
	}
}

func TestSpringBonesCenterSpace(t *testing.T) {
	rig := makeHairRig(t, 0.15)
	rest := rig.RestPose()

	// Center = "Head": moving modelWorld translates Head and Hair together -> zero swing in center space!
	springs := anim3d.NewSpringBones(rig, anim3d.SpringChain{
		Root: "Hair1", Tip: "Hair5", Center: "Head",
		Stiffness: 0.8, Drag: 0.3, Gravity: math3d.Vec3{Y: -1},
	})

	for step := range 20 {
		mw := math3d.Translate(math3d.Vec3{X: float32(step) * 0.5})
		out := springs.Apply(rest, mw, 1.0/60.0)
		pos := rigWorldPositions(rig, out, mw)
		wantPos := rigWorldPositions(rig, rest, mw)
		if !pos[6].ApproxEqual(wantPos[6], 1e-4) {
			t.Fatalf("step %d: center-space chain swung during root translation: got=%v want=%v", step, pos[6], wantPos[6])
		}
	}
}

func TestSpringBonesModifierStackIntegration(t *testing.T) {
	rig := makeHairRig(t, 0.15)
	rest := rig.RestPose()

	springs := anim3d.NewSpringBones(rig, anim3d.SpringChain{
		Root: "Hair1", Tip: "Hair5",
		Stiffness: 0.6, Drag: 0.3, Gravity: math3d.Vec3{Y: -1}, Radius: 0.02,
	})
	springs.SetWind(math3d.Vec3{X: 2.0})

	stack := anim3d.NewModifierStack(rig, springs.Modifier())
	mw := math3d.Mat4Identity()

	var full anim3d.Pose
	for range 30 {
		full = stack.ApplyStep(rest, mw, 1.0/60.0)
	}
	fullPos := rigWorldPositions(rig, full, mw)
	restPos := rigWorldPositions(rig, rest, mw)
	if !(fullPos[6].X > restPos[6].X+0.05) {
		t.Fatalf("expected modifier stack spring displacement, got %v", fullPos[6])
	}

	// Influence 0 returns rest pose unchanged.
	stack.SetInfluence(0, 0)
	zeroed := stack.ApplyStep(rest, mw, 1.0/60.0)
	zeroPos := rigWorldPositions(rig, zeroed, mw)
	if !zeroPos[6].ApproxEqual(restPos[6], 1e-5) {
		t.Fatalf("influence 0 should leave pose unchanged: got=%v want=%v", zeroPos[6], restPos[6])
	}

	// Reset via ModifierStack clears spring velocity.
	stack.SetInfluence(0, 1)
	springs.SetWind(math3d.Vec3Zero())
	stack.Reset()
	teleported := math3d.Translate(math3d.Vec3{X: 20})
	afterReset := stack.ApplyStep(rest, teleported, 1.0/60.0)
	afterResetPos := rigWorldPositions(rig, afterReset, teleported)
	wantTelePos := rigWorldPositions(rig, rest, teleported)
	if !afterResetPos[6].ApproxEqual(wantTelePos[6], 1e-5) {
		t.Fatalf("stack.Reset did not reset spring bones: got=%v want=%v", afterResetPos[6], wantTelePos[6])
	}
}

func TestSpringBonesFromGLTFFixture(t *testing.T) {
	raw := map[string]any{
		"asset": map[string]any{"version": "2.0"},
		"nodes": []map[string]any{
			{"name": "Root", "children": []int{1}},
			{"name": "Head", "translation": []float32{0, 1.5, 0}, "children": []int{2}},
			{"name": "Hair1", "translation": []float32{0, 0.1, 0}, "children": []int{3}},
			{"name": "Hair2", "translation": []float32{0, -0.15, 0}, "children": []int{4}},
			{"name": "Hair3", "translation": []float32{0, -0.15, 0}, "children": []int{5}},
			{"name": "Hair4", "translation": []float32{0, -0.15, 0}},
		},
		"scenes":         []map[string]any{{"nodes": []int{0}}},
		"scene":          0,
		"extensionsUsed": []string{gltf.ExtVRMCSpringBone},
		"extensions": map[string]any{
			gltf.ExtVRMCSpringBone: map[string]any{
				"specVersion": "1.0",
				"colliders": []map[string]any{
					{
						"node": 1,
						"shape": map[string]any{
							"sphere": map[string]any{
								"offset": []float32{0.1, -0.15, 0},
								"radius": 0.12,
							},
						},
					},
					{
						"node": 0,
						"shape": map[string]any{
							"capsule": map[string]any{
								"offset": []float32{0, 0.4, 0},
								"tail":   []float32{0, 1.0, 0},
								"radius": 0.14,
							},
						},
					},
					{
						"node": 0,
						"shape": map[string]any{
							"plane": map[string]any{
								"offset": []float32{0, 0.1, 0},
								"normal": []float32{0, 1, 0},
							},
						},
					},
				},
				"colliderGroups": []map[string]any{
					{"name": "HeadGroup", "colliders": []int{0}},
					{"name": "BodyGroup", "colliders": []int{1, 2}},
				},
				"springs": []map[string]any{
					{
						"name": "Ponytail",
						"joints": []map[string]any{
							{"node": 2, "hitRadius": 0.02, "stiffness": 0.8, "gravityPower": 1.0, "gravityDir": []float32{0, -1, 0}, "dragForce": 0.4},
							{"node": 3, "hitRadius": 0.02, "stiffness": 0.7, "gravityPower": 1.0, "gravityDir": []float32{0, -1, 0}, "dragForce": 0.45},
							{"node": 4, "hitRadius": 0.02, "stiffness": 0.6, "gravityPower": 1.0, "gravityDir": []float32{0, -1, 0}, "dragForce": 0.5},
							{"node": 5},
						},
						"colliderGroups": []int{0, 1},
					},
				},
			},
		},
	}
	jsonBytes, err := json.Marshal(raw)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}

	// Build a GLB wrapper too so we test both JSON and GLB loading paths.
	pad := (4 - len(jsonBytes)%4) % 4
	chunkLen := len(jsonBytes) + pad
	glbBytes := make([]byte, 12+8+chunkLen)
	binary.LittleEndian.PutUint32(glbBytes[0:4], 0x46546C67)
	binary.LittleEndian.PutUint32(glbBytes[4:8], 2)
	binary.LittleEndian.PutUint32(glbBytes[8:12], uint32(len(glbBytes)))
	binary.LittleEndian.PutUint32(glbBytes[12:16], uint32(chunkLen))
	binary.LittleEndian.PutUint32(glbBytes[16:20], 0x4E4F534A)
	copy(glbBytes[20:], jsonBytes)
	for i := range pad {
		glbBytes[20+len(jsonBytes)+i] = 0x20
	}

	for _, tc := range []struct {
		name string
		data []byte
	}{
		{"json", jsonBytes},
		{"glb", glbBytes},
	} {
		t.Run(tc.name, func(t *testing.T) {
			doc, err := gltf.Load(tc.data, nil)
			if err != nil {
				t.Fatalf("gltf.Load: %v", err)
			}
			springs, err := anim3d.SpringBonesFromGLTF(doc)
			if err != nil {
				t.Fatalf("SpringBonesFromGLTF: %v", err)
			}
			if len(springs.Chains) != 1 {
				t.Fatalf("len(Chains) = %d, want 1", len(springs.Chains))
			}
			ch := springs.Chains[0]
			if ch.Name != "Ponytail" || ch.Root != "Hair1" || ch.Tip != "Hair4" || len(ch.Joints) != 4 {
				t.Fatalf("unexpected chain: %+v", ch)
			}
			if ch.Joints[0].Stiffness != 0.8 || ch.Joints[1].Stiffness != 0.7 || ch.Joints[2].Drag != 0.5 {
				t.Fatalf("unexpected joint params: %+v", ch.Joints)
			}
			if len(springs.Colliders) != 3 {
				t.Fatalf("len(Colliders) = %d, want 3", len(springs.Colliders))
			}
			if _, ok := springs.Colliders[0].(anim3d.SphereCollider); !ok {
				t.Fatalf("collider 0 = %T, want SphereCollider", springs.Colliders[0])
			}
			if _, ok := springs.Colliders[1].(anim3d.CapsuleCollider); !ok {
				t.Fatalf("collider 1 = %T, want CapsuleCollider", springs.Colliders[1])
			}
			if _, ok := springs.Colliders[2].(anim3d.PlaneCollider); !ok {
				t.Fatalf("collider 2 = %T, want PlaneCollider", springs.Colliders[2])
			}

			// Simulate with wind toward the head sphere collider and verify no penetration.
			rest := springs.Rig().RestPose()
			springs.SetWind(math3d.Vec3{X: 3.0})
			mw := math3d.Mat4Identity()
			for step := range 60 {
				out := springs.Apply(rest, mw, 1.0/60.0)
				pos := rigWorldPositions(springs.Rig(), out, mw)
				sphereCenter := pos[1].Add(math3d.Vec3{X: 0.1, Y: -0.15, Z: 0})
				for j := 3; j <= 5; j++ {
					if dist := pos[j].Dist(sphereCenter); !(dist >= 0.12+0.02-1e-4) {
						t.Fatalf("step %d joint %d penetrated VRM sphere collider: dist=%v", step, j, dist)
					}
				}
			}
		})
	}
}

func TestSpringBonesFromGLTFErrors(t *testing.T) {
	if _, err := anim3d.SpringBonesFromGLTF(nil); err == nil {
		t.Fatal("expected error for nil document")
	}

	makeDoc := func(exts map[string]any) *gltf.Document {
		raw := map[string]any{
			"asset": map[string]any{"version": "2.0"},
			"nodes": []map[string]any{{"name": "Root"}},
		}
		if exts != nil {
			raw["extensions"] = exts
		}
		b, err := json.Marshal(raw)
		if err != nil {
			t.Fatalf("marshal: %v", err)
		}
		doc, err := gltf.Load(b, nil)
		if err != nil {
			t.Fatalf("gltf.Load: %v", err)
		}
		return doc
	}

	// Absent extension -> valid empty SpringBones.
	empty, err := anim3d.SpringBonesFromGLTF(makeDoc(nil))
	if err != nil {
		t.Fatalf("absent extension err: %v", err)
	}
	if empty == nil || len(empty.Chains) != 0 {
		t.Fatalf("expected empty SpringBones, got %+v", empty)
	}

	// Unknown VRMC_springBone specVersion -> clear error.
	_, err = anim3d.SpringBonesFromGLTF(makeDoc(map[string]any{
		gltf.ExtVRMCSpringBone: map[string]any{"specVersion": "2.0"},
	}))
	if err == nil || !strings.Contains(err.Error(), "specVersion") {
		t.Fatalf("expected specVersion error, got %v", err)
	}

	// Legacy VRM 0.x -> clear error.
	_, err = anim3d.SpringBonesFromGLTF(makeDoc(map[string]any{
		"VRM": map[string]any{"specVersion": "0.0", "secondaryAnimation": map[string]any{}},
	}))
	if err == nil || !strings.Contains(err.Error(), "VRM 0.x") {
		t.Fatalf("expected VRM 0.x error, got %v", err)
	}
}

func TestSpringBonesDegenerateAndNaNSafety(t *testing.T) {
	nan := float32(math.NaN())
	inf := float32(math.Inf(1))

	// Nil receiver never panics.
	var nilSprings *anim3d.SpringBones
	nilSprings.AddCollider(anim3d.SphereCollider{Bone: "Head", Radius: 0.1})
	nilSprings.SetWind(math3d.Vec3{X: 1})
	nilSprings.Reset()
	p := anim3d.NewPose(2)
	if got := nilSprings.Apply(p, math3d.Mat4Identity(), 1.0/60.0); len(got.Joints) != 2 {
		t.Fatalf("nil Apply changed pose")
	}

	// Zero-length bone segment + invalid bone names + NaN/Inf inputs.
	rig, err := anim3d.NewRigFromBones([]anim3d.BoneDesc{
		{Name: "Root", Parent: -1, Rest: math3d.TransformIdentity()},
		{Name: "ZeroA", Parent: 0, Rest: math3d.TransformIdentity()},
		{Name: "ZeroB", Parent: 1, Rest: math3d.TransformIdentity()}, // zero length from ZeroA!
		{Name: "Normal", Parent: 2, Rest: math3d.Transform{Pos: math3d.Vec3{Y: -0.2}, Rot: math3d.QuatIdentity(), Scale: math3d.Vec3One()}},
	})
	if err != nil {
		t.Fatalf("NewRigFromBones: %v", err)
	}
	springs := anim3d.NewSpringBones(rig,
		anim3d.SpringChain{Root: "NoSuchBone", Tip: "Normal", Stiffness: 1, Drag: 0.5},
		anim3d.SpringChain{Root: "ZeroA", Tip: "Normal", Stiffness: nan, Drag: inf, Gravity: math3d.Vec3{X: nan}, Radius: -5},
	)
	springs.AddCollider(anim3d.SphereCollider{Bone: "NoSuchBone", Radius: 0.2})
	springs.AddCollider(anim3d.SphereCollider{Bone: "Root", Offset: math3d.Vec3{X: nan}, Radius: inf})
	springs.SetWind(math3d.Vec3{X: nan})

	rest := rig.RestPose()

	// Non-finite dt, negative dt, zero dt, huge dt, NaN modelWorld, singular modelWorld.
	badWorld := math3d.Mat4Identity()
	badWorld[0] = nan
	singularWorld := math3d.Mat4{} // all zeros

	for _, tc := range []struct {
		mw math3d.Mat4
		dt float32
	}{
		{math3d.Mat4Identity(), 1.0 / 60.0},
		{math3d.Mat4Identity(), 0},
		{math3d.Mat4Identity(), -1},
		{math3d.Mat4Identity(), nan},
		{math3d.Mat4Identity(), inf},
		{math3d.Mat4Identity(), 100},
		{badWorld, 1.0 / 60.0},
		{singularWorld, 1.0 / 60.0},
	} {
		out := springs.Apply(rest, tc.mw, tc.dt)
		for i, j := range out.Joints {
			if !j.Pos.IsFinite() || !j.Scale.IsFinite() ||
				math.IsNaN(float64(j.Rot.X)) || math.IsNaN(float64(j.Rot.Y)) ||
				math.IsNaN(float64(j.Rot.Z)) || math.IsNaN(float64(j.Rot.W)) {
				t.Fatalf("non-finite joint %d after Apply(dt=%v): %+v", i, tc.dt, j)
			}
		}
	}

	// Paused frame (dt == 0) preserves deflected spring pose instead of snapping back.
	hairRig := makeHairRig(t, 0.15)
	hairRest := hairRig.RestPose()
	hairSprings := anim3d.NewSpringBones(hairRig, anim3d.SpringChain{
		Root: "Hair1", Tip: "Hair5", Stiffness: 0.6, Drag: 0.3,
	})
	hairSprings.SetWind(math3d.Vec3{X: 2.0})
	mw := math3d.Mat4Identity()
	var deflected anim3d.Pose
	for range 20 {
		deflected = hairSprings.Apply(hairRest, mw, 1.0/60.0).Clone()
	}
	paused := hairSprings.Apply(hairRest, mw, 0)
	for i := range deflected.Joints {
		if !paused.Joints[i].Rot.ApproxEqual(deflected.Joints[i].Rot, 1e-5) {
			t.Fatalf("dt=0 paused frame snapped joint %d: got=%v want=%v", i, paused.Joints[i].Rot, deflected.Joints[i].Rot)
		}
	}
}

func make8x5SpringSetup(tb testing.TB) (*anim3d.Rig, *anim3d.SpringBones, anim3d.Pose) {
	tb.Helper()
	// Root -> Spine -> Head, plus 8 hair chains × 5 joints each = 3 + 40 = 43 bones.
	bones := make([]anim3d.BoneDesc, 0, 3+8*5)
	bones = append(bones,
		anim3d.BoneDesc{Name: "Root", Parent: -1, Rest: math3d.TransformIdentity()},
		anim3d.BoneDesc{Name: "Spine", Parent: 0, Rest: math3d.Transform{Pos: math3d.Vec3{Y: 0.9}, Rot: math3d.QuatIdentity(), Scale: math3d.Vec3One()}},
		anim3d.BoneDesc{Name: "Head", Parent: 1, Rest: math3d.Transform{Pos: math3d.Vec3{Y: 0.6}, Rot: math3d.QuatIdentity(), Scale: math3d.Vec3One()}},
	)
	chains := make([]anim3d.SpringChain, 0, 8)
	for c := range 8 {
		angle := float64(c) * (2 * math.Pi / 8)
		rx := float32(math.Cos(angle)) * 0.1
		rz := float32(math.Sin(angle)) * 0.1
		parentIdx := 2 // Head
		for j := range 5 {
			idx := len(bones)
			pos := math3d.Vec3{Y: -0.12}
			if j == 0 {
				pos = math3d.Vec3{X: rx, Y: 0.05, Z: rz}
			}
			bones = append(bones, anim3d.BoneDesc{
				Name:   fmt.Sprintf("Hair%d_%d", c, j),
				Parent: parentIdx,
				Rest:   math3d.Transform{Pos: pos, Rot: math3d.QuatIdentity(), Scale: math3d.Vec3One()},
			})
			parentIdx = idx
		}
		chains = append(chains, anim3d.SpringChain{
			Name:      fmt.Sprintf("Hair%d", c),
			Root:      fmt.Sprintf("Hair%d_0", c),
			Tip:       fmt.Sprintf("Hair%d_4", c),
			Stiffness: 0.8,
			Drag:      0.4,
			Gravity:   math3d.Vec3{Y: -1},
			Radius:    0.02,
		})
	}
	rig, err := anim3d.NewRigFromBones(bones)
	if err != nil {
		tb.Fatalf("NewRigFromBones: %v", err)
	}
	springs := anim3d.NewSpringBones(rig, chains...)
	springs.AddCollider(anim3d.SphereCollider{Bone: "Head", Offset: math3d.Vec3{Y: 0.05}, Radius: 0.11})
	springs.AddCollider(anim3d.CapsuleCollider{Bone: "Spine", Offset: math3d.Vec3{Y: -0.2}, Tail: math3d.Vec3{Y: 0.4}, Radius: 0.14})
	springs.AddCollider(anim3d.PlaneCollider{Bone: "Root", Offset: math3d.Vec3Zero(), Normal: math3d.Vec3Up()})
	springs.SetWind(math3d.Vec3{X: 0.4, Z: -0.2})
	return rig, springs, rig.RestPose()
}

func TestSpringBonesZeroAllocs(t *testing.T) {
	rig, springs, rest := make8x5SpringSetup(t)
	mw := math3d.Mat4Identity()
	// Warm up initialization.
	springs.Apply(rest, mw, 1.0/60.0)

	allocs := testing.AllocsPerRun(100, func() {
		_ = springs.Apply(rest, mw, 1.0/60.0)
	})
	if allocs != 0 {
		t.Fatalf("SpringBones.Apply allocated %v times per run, want 0", allocs)
	}

	stack := anim3d.NewModifierStack(rig, springs.Modifier())
	stack.ApplyStep(rest, mw, 1.0/60.0)
	stackAllocs := testing.AllocsPerRun(100, func() {
		_ = stack.ApplyStep(rest, mw, 1.0/60.0)
	})
	if stackAllocs != 0 {
		t.Fatalf("ModifierStack with SpringBones allocated %v times per run, want 0", stackAllocs)
	}
}

func BenchmarkSpringBones8Chains5Joints(b *testing.B) {
	_, springs, rest := make8x5SpringSetup(b)
	mw := math3d.Mat4Identity()
	springs.Apply(rest, mw, 1.0/60.0)

	b.ReportAllocs()
	b.ResetTimer()
	for i := range b.N {
		mw[12] = float32(math.Sin(float64(i)*0.05)) * 0.2
		_ = springs.Apply(rest, mw, 1.0/60.0)
	}
}

func makeAnimatedHairGLTF(t *testing.T, withVRMC bool) *gltf.Document {
	t.Helper()
	// 2 keyframes at t=0 and t=1 with identity rotation on node 0 (Root).
	var bin []byte
	putF := func(fs ...float32) (int, int) {
		off := len(bin)
		for _, f := range fs {
			var b [4]byte
			binary.LittleEndian.PutUint32(b[:], math.Float32bits(f))
			bin = append(bin, b[:]...)
		}
		return off, len(bin) - off
	}
	tOff, tLen := putF(0, 1)
	rOff, rLen := putF(0, 0, 0, 1, 0, 0, 0, 1)

	raw := map[string]any{
		"asset": map[string]any{"version": "2.0"},
		"buffers": []map[string]any{{
			"byteLength": len(bin),
			"uri":        "data:application/octet-stream;base64," + base64.StdEncoding.EncodeToString(bin),
		}},
		"bufferViews": []map[string]any{
			{"buffer": 0, "byteOffset": tOff, "byteLength": tLen},
			{"buffer": 0, "byteOffset": rOff, "byteLength": rLen},
		},
		"accessors": []map[string]any{
			{"bufferView": 0, "componentType": 5126, "count": 2, "type": "SCALAR", "min": []float32{0}, "max": []float32{1}},
			{"bufferView": 1, "componentType": 5126, "count": 2, "type": "VEC4"},
		},
		"nodes": []map[string]any{
			{"name": "Root", "children": []int{1}},
			{"name": "Head", "translation": []float32{0, 1.5, 0}, "children": []int{2}},
			{"name": "Hair1", "translation": []float32{0, 0.1, 0}, "children": []int{3}},
			{"name": "Hair2", "translation": []float32{0, -0.15, 0}, "children": []int{4}},
			{"name": "Hair3", "translation": []float32{0, -0.15, 0}},
		},
		"scenes": []map[string]any{{"nodes": []int{0}}},
		"scene":  0,
		"animations": []map[string]any{{
			"name": "Idle",
			"samplers": []map[string]any{{
				"input": 0, "output": 1, "interpolation": "LINEAR",
			}},
			"channels": []map[string]any{{
				"sampler": 0,
				"target":  map[string]any{"node": 0, "path": "rotation"},
			}},
		}},
	}
	if withVRMC {
		raw["extensionsUsed"] = []string{gltf.ExtVRMCSpringBone}
		raw["extensions"] = map[string]any{
			gltf.ExtVRMCSpringBone: map[string]any{
				"specVersion": "1.0",
				"springs": []map[string]any{{
					"name": "Hair",
					"joints": []map[string]any{
						{"node": 2, "stiffness": 0.7, "dragForce": 0.35, "hitRadius": 0.02},
						{"node": 3, "stiffness": 0.7, "dragForce": 0.35, "hitRadius": 0.02},
						{"node": 4},
					},
				}},
			},
		}
	}
	b, err := json.Marshal(raw)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	doc, err := gltf.Load(b, nil)
	if err != nil {
		t.Fatalf("gltf.Load: %v", err)
	}
	return doc
}

func TestGraphSpringBonesYAMLAndGLTF(t *testing.T) {
	doc := makeAnimatedHairGLTF(t, true)

	const yamlChains = `type: animgraph
version: 1
model: models/avatar.glb
root:
  layers:
    - name: base
      clip: Idle
modifiers:
  - name: hair
    springBones:
      wind: [2, 0, 0]
      chains:
        - name: ponytail
          root: Hair1
          tip: Hair3
          stiffness: 0.6
          drag: 0.3
          gravity: [0, -1, 0]
          radius: 0.02
      colliders:
        - bone: Head
          sphere:
            offset: [0.1, -0.1, 0]
            radius: 0.1
`
	g, err := anim3d.ParseGraph([]byte(yamlChains), doc)
	if err != nil {
		t.Fatalf("ParseGraph(yamlChains): %v", err)
	}
	mw := math3d.Mat4Identity()
	dt := time.Second / 60
	basePose := g.Rig().RestPose()
	var pose anim3d.Pose
	for range 30 {
		_ = g.Update(dt)
		pose = g.ApplyModifiers(basePose, mw, dt)
	}
	pos := rigWorldPositions(g.Rig(), pose, mw)
	restPos := rigWorldPositions(g.Rig(), basePose, mw)
	if !(pos[4].X > restPos[4].X+0.02) {
		t.Fatalf("expected graph YAML springBones wind displacement, got tip=%v rest=%v", pos[4], restPos[4])
	}

	// fromGLTF: true imports VRMC_springBone directly from doc and respects SetSpringWind.
	const yamlFromGLTF = `type: animgraph
version: 1
model: models/avatar.glb
root:
  layers:
    - name: base
      clip: Idle
modifiers:
  - name: vrm_hair
    springBones:
      fromGLTF: true
`
	g2, err := anim3d.ParseGraph([]byte(yamlFromGLTF), doc)
	if err != nil {
		t.Fatalf("ParseGraph(fromGLTF): %v", err)
	}
	g2.SetSpringWind(math3d.Vec3{Z: 2.5})
	basePose2 := g2.Rig().RestPose()
	var pose2 anim3d.Pose
	for range 30 {
		_ = g2.Update(dt)
		pose2 = g2.ApplyModifiers(basePose2, mw, dt)
	}
	pos2 := rigWorldPositions(g2.Rig(), pose2, mw)
	if !(pos2[4].Z > restPos[4].Z+0.03) {
		t.Fatalf("expected fromGLTF graph springBones wind displacement in Z, got tip=%v", pos2[4])
	}

	// Unknown bone in springBones chain returns located *loaderr.Error.
	const badBone = `type: animgraph
version: 1
model: models/avatar.glb
root:
  layers:
    - name: base
      clip: Idle
modifiers:
  - springBones:
      chains:
        - root: Hair1
          tip: DoesNotExist
`
	_, err = anim3d.ParseGraph([]byte(badBone), doc)
	if le, ok := loaderr.As(err); !ok || le.Field != "modifiers[0].springBones.chains[0].tip" || le.Line == 0 {
		t.Fatalf("expected located *loaderr.Error for bad tip bone, got %v", err)
	}

	// Reversed hierarchy (tip is ancestor of root) returns located *loaderr.Error.
	const reversed = `type: animgraph
version: 1
model: models/avatar.glb
root:
  layers:
    - name: base
      clip: Idle
modifiers:
  - springBones:
      chains:
        - root: Hair3
          tip: Hair1
`
	_, err = anim3d.ParseGraph([]byte(reversed), doc)
	if le, ok := loaderr.As(err); !ok || le.Field != "modifiers[0].springBones.chains[0].tip" {
		t.Fatalf("expected *loaderr.Error for non-descendant tip, got %v", err)
	}

	// Explicit joints list with reversed/cyclic hierarchy returns located *loaderr.Error.
	const reversedJoints = `type: animgraph
version: 1
model: models/avatar.glb
root:
  layers:
    - name: base
      clip: Idle
modifiers:
  - springBones:
      chains:
        - joints:
            - bone: Hair3
            - bone: Hair1
`
	_, err = anim3d.ParseGraph([]byte(reversedJoints), doc)
	if le, ok := loaderr.As(err); !ok || le.Field != "modifiers[0].springBones.chains[0].joints[1].bone" {
		t.Fatalf("expected *loaderr.Error for non-descendant explicit joint, got %v", err)
	}
}

func TestSpringBonesHingeWithOffAxisColliderAndEdgeCases(t *testing.T) {
	t.Run("hinge-with-off-axis-sphere-collider", func(t *testing.T) {
		const hitRadius float32 = 0.02
		const sphereRadius float32 = 0.14
		rig := makeHairRig(t, 0.15)
		rest := rig.RestPose()

		// Hinge around local X axis (motion restricted to Y-Z plane, X == 0).
		springs := anim3d.NewSpringBones(rig, anim3d.SpringChain{
			Root: "Hair1", Tip: "Hair5",
			Stiffness: 0.5, Drag: 0.3, Gravity: math3d.Vec3{Y: -1}, Radius: hitRadius,
			RotationAxis: math3d.Vec3{X: 1},
		})
		// Sphere is offset in X so raw sphere resolution pushes off the hinge plane;
		// alternating projection must keep the hair both on X==0 AND outside the sphere.
		sphereOff := math3d.Vec3{X: 0.06, Y: -0.20, Z: 0.08}
		springs.AddCollider(anim3d.SphereCollider{
			Bone:   "Head",
			Offset: sphereOff,
			Radius: sphereRadius,
		})
		springs.SetWind(math3d.Vec3{Z: 3.0})

		mw := math3d.Mat4Identity()
		minAllowed := sphereRadius + hitRadius - 2e-3
		for step := range 90 {
			out := springs.Apply(rest, mw, 1.0/60.0)
			pos := rigWorldPositions(rig, out, mw)
			sphereCenter := pos[1].Add(sphereOff)
			for j := 3; j <= 6; j++ {
				if !(math.Abs(float64(pos[j].X)) <= 1e-4) {
					t.Fatalf("step %d joint %d violated hinge plane: pos=%v", step, j, pos[j])
				}
				if dist := pos[j].Dist(sphereCenter); !(dist >= minAllowed) {
					t.Fatalf("step %d joint %d penetrated sphere on hinge plane: dist=%v < %v", step, j, dist, minAllowed)
				}
			}
		}
	})

	t.Run("hinge-180-flip-and-parallel-axis", func(t *testing.T) {
		rig := makeHairRig(t, 0.15)
		rest := rig.RestPose()
		// 180-degree opposite wind on X-hinge chain.
		hinge := anim3d.NewSpringBones(rig, anim3d.SpringChain{
			Root: "Hair1", Tip: "Hair3", Stiffness: 0.1, Drag: 0.2,
			RotationAxis: math3d.Vec3{X: 1},
		})
		hinge.SetWind(math3d.Vec3{Y: 25.0, Z: 0.01})
		mw := math3d.Mat4Identity()
		for range 60 {
			out := hinge.Apply(rest, mw, 1.0/60.0)
			pos := rigWorldPositions(rig, out, mw)
			for j := 2; j <= 4; j++ {
				if !pos[j].IsFinite() || !(math.Abs(float64(pos[j].X)) <= 1e-4) {
					t.Fatalf("180-flip hinge invalid pos[%d]=%v", j, pos[j])
				}
			}
		}

		// RotationAxis parallel to bone (-Y) stays at rest cleanly.
		twist := anim3d.NewSpringBones(rig, anim3d.SpringChain{
			Root: "Hair1", Tip: "Hair3", Stiffness: 0.5, Drag: 0.3,
			RotationAxis: math3d.Vec3{Y: 1},
		})
		twist.SetWind(math3d.Vec3{X: 5.0})
		want := rigWorldPositions(rig, rest, mw)
		for range 30 {
			out := twist.Apply(rest, mw, 1.0/60.0)
			got := rigWorldPositions(rig, out, mw)
			if !got[4].ApproxEqual(want[4], 1e-5) {
				t.Fatalf("parallel RotationAxis moved bone: got=%v want=%v", got[4], want[4])
			}
		}
	})

	t.Run("scaled-center-space-matches-world-space-response", func(t *testing.T) {
		const scale float32 = 0.01
		rig := makeHairRig(t, 15.0) // 15 cm in cm units -> 0.15 m when scaled by 0.01
		rest := rig.RestPose()

		worldSprings := anim3d.NewSpringBones(rig, anim3d.SpringChain{
			Root: "Hair1", Tip: "Hair5",
			Stiffness: 0.8, Drag: 0.4, Gravity: math3d.Vec3{Y: -1},
		})
		centerSprings := anim3d.NewSpringBones(rig, anim3d.SpringChain{
			Root: "Hair1", Tip: "Hair5", Center: "Head",
			Stiffness: 0.8, Drag: 0.4, Gravity: math3d.Vec3{Y: -1},
		})
		worldSprings.SetWind(math3d.Vec3{X: 2.0})
		centerSprings.SetWind(math3d.Vec3{X: 2.0})

		mw := math3d.Scale(math3d.Vec3{X: scale, Y: scale, Z: scale})
		var wp, cp anim3d.Pose
		for range 40 {
			wp = worldSprings.Apply(rest, mw, 1.0/60.0)
			cp = centerSprings.Apply(rest, mw, 1.0/60.0)
		}
		wPos := rigWorldPositions(rig, wp, mw)
		cPos := rigWorldPositions(rig, cp, mw)
		if !wPos[6].ApproxEqual(cPos[6], 1e-3) {
			t.Fatalf("scaled Center space diverged from world space: center=%v world=%v", cPos[6], wPos[6])
		}
	})

	t.Run("degenerate-capsule-plane-and-cyclic-chain", func(t *testing.T) {
		rig := makeHairRig(t, 0.15)
		rest := rig.RestPose()
		springs := anim3d.NewSpringBones(rig,
			anim3d.SpringChain{
				Root: "Hair1", Tip: "Hair3", Stiffness: 0.4, Drag: 0.3, Radius: 0.02,
			},
			// Cyclic / reversed explicit joints chain must be ignored safely.
			anim3d.SpringChain{
				Joints: []anim3d.SpringJoint{
					{Bone: "Hair3", Stiffness: 0.5, Drag: 0.5},
					{Bone: "Hair1", Stiffness: 0.5, Drag: 0.5},
					{Bone: "Hair3", Stiffness: 0.5, Drag: 0.5},
				},
			},
		)
		// Zero-length capsule (Tail == Offset) behaves like a sphere.
		springs.AddCollider(anim3d.CapsuleCollider{
			Bone: "Head", Offset: math3d.Vec3{X: 0.1, Y: -0.1}, Tail: math3d.Vec3{X: 0.1, Y: -0.1}, Radius: 0.12,
		})
		// Inside capsule keeps joints inside.
		springs.AddCollider(anim3d.CapsuleCollider{
			Bone: "Head", Offset: math3d.Vec3{Y: 0.1}, Tail: math3d.Vec3{Y: -0.4}, Radius: 0.35, Inside: true,
		})
		// Plane with zero normal defaults to +Y cleanly.
		springs.AddCollider(anim3d.PlaneCollider{
			Bone: "Root", Offset: math3d.Vec3Zero(), Normal: math3d.Vec3Zero(),
		})
		springs.SetWind(math3d.Vec3{X: 3.0})

		mw := math3d.Mat4Identity()
		for range 40 {
			out := springs.Apply(rest, mw, 1.0/60.0)
			pos := rigWorldPositions(rig, out, mw)
			for i, p := range pos {
				if !p.IsFinite() {
					t.Fatalf("non-finite pos[%d]=%v", i, p)
				}
			}
			// Zero-length capsule at Head + (0.1, -0.1, 0), radius 0.12 + hitRadius 0.02.
			capCenter := pos[1].Add(math3d.Vec3{X: 0.1, Y: -0.1})
			if dist := pos[3].Dist(capCenter); !(dist >= 0.14-1e-4) {
				t.Fatalf("joint penetrated zero-length capsule: dist=%v", dist)
			}
		}
	})
}

package skeletal_test

import (
	"bytes"
	"math"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/skeletal"
	"github.com/nsgo-dev/nsgo-game/pkg/sprite"
	"github.com/nsgo-dev/nsgo-game/pkg/tween"
	"github.com/nsgo-dev/nsgo/core"
)

func dist2D(ax, ay, bx, by float32) float32 {
	return float32(math.Hypot(float64(ax-bx), float64(ay-by)))
}

func newTwoBoneArmRig(t *testing.T, bend skeletal.BendDirection, stretch bool, maxStretch, softness float32) (*skeletal.SkeletonData, *skeletal.Skeleton) {
	t.Helper()
	sd := &skeletal.SkeletonData{
		Version: skeletal.FormatVersion,
		Name:    "arm",
		Bones: []skeletal.BoneData{
			{Name: "root", ScaleX: 1, ScaleY: 1},
			{Name: "upper", Parent: "root", ScaleX: 1, ScaleY: 1, Length: 30},
			{Name: "lower", Parent: "upper", X: 30, ScaleX: 1, ScaleY: 1, Length: 20},
			{Name: "hand", Parent: "lower", X: 20, ScaleX: 1, ScaleY: 1},
			{Name: "target", Parent: "root", X: 35, Y: 10, ScaleX: 1, ScaleY: 1},
		},
		Constraints: []skeletal.ConstraintData{
			{
				TwoBoneIK: &skeletal.TwoBoneIK{
					Name:       "arm_ik",
					Root:       "upper",
					Mid:        "lower",
					Tip:        "hand",
					TargetBone: "target",
					Bend:       bend,
					Mix:        1,
					Stretch:    stretch,
					MaxStretch: maxStretch,
					Softness:   softness,
				},
			},
		},
	}
	if err := sd.Compile(); err != nil {
		t.Fatalf("Compile: %v", err)
	}
	return sd, skeletal.NewSkeleton(sd, nil)
}

func TestTwoBoneIKBendDirectionsAndPrecision(t *testing.T) {
	targets := [][2]float32{
		{35, 10},
		{25, -25},
		{-20, 30},
		{15, 0},
		{0, 40},
		{-30, -15},
	}
	for _, bend := range []skeletal.BendDirection{skeletal.Clockwise, skeletal.CounterClockwise} {
		_, skel := newTwoBoneArmRig(t, bend, false, 0, 0)
		skel.X, skel.Y = 100, 50
		skel.Rotation = 0.35
		for _, tc := range targets {
			tx, ty := skel.X+tc[0], skel.Y+tc[1]
			if err := skel.SetConstraintTarget("arm_ik", tx, ty); err != nil {
				t.Fatalf("SetConstraintTarget: %v", err)
			}
			skel.UpdateWorldTransforms()
			upper, _ := skel.WorldBone("upper")
			lower, _ := skel.WorldBone("lower")
			hand, _ := skel.WorldBone("hand")

			if errDist := dist2D(hand.X, hand.Y, tx, ty); !(errDist <= 1e-4) {
				t.Fatalf("bend=%s target=(%v,%v): hand=(%v,%v) dist=%v > 1e-4", bend, tx, ty, hand.X, hand.Y, errDist)
			}
			// Bone lengths preserved exactly.
			if d1 := dist2D(upper.X, upper.Y, lower.X, lower.Y); !near(d1, 30, 1e-4) {
				t.Fatalf("bend=%s upper len=%v, want 30", bend, d1)
			}
			if d2 := dist2D(lower.X, lower.Y, hand.X, hand.Y); !near(d2, 20, 1e-4) {
				t.Fatalf("bend=%s lower len=%v, want 20", bend, d2)
			}
			// Cross product of (lower-upper) x (hand-lower) in +X right / +Y down screen space:
			// > 0 means clockwise turn at knee, < 0 means counter-clockwise turn at knee.
			ux, uy := lower.X-upper.X, lower.Y-upper.Y
			lx, ly := hand.X-lower.X, hand.Y-lower.Y
			cross := ux*ly - uy*lx
			if bend == skeletal.Clockwise && !(cross > 0) {
				t.Fatalf("bend=clockwise expected positive screen cross product, got %v", cross)
			}
			if bend == skeletal.CounterClockwise && !(cross < 0) {
				t.Fatalf("bend=counterclockwise expected negative screen cross product, got %v", cross)
			}
		}
	}
}

func TestTwoBoneIKFlipXAndFlipY(t *testing.T) {
	// Baseline unflipped pose at target (30, 10) relative to root (0, 0).
	_, base := newTwoBoneArmRig(t, skeletal.Clockwise, false, 0, 0)
	if err := base.SetConstraintTarget("arm_ik", 30, 10); err != nil {
		t.Fatal(err)
	}
	base.UpdateWorldTransforms()
	baseLower, _ := base.WorldBone("lower")

	cases := []struct {
		name     string
		flipX    bool
		flipY    bool
		tx, ty   float32
		wantMidX float32
		wantMidY float32
	}{
		{"FlipX", true, false, -30, 10, -baseLower.X, baseLower.Y},
		{"FlipY", false, true, 30, -10, baseLower.X, -baseLower.Y},
		{"FlipXY", true, true, -30, -10, -baseLower.X, -baseLower.Y},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, skel := newTwoBoneArmRig(t, skeletal.Clockwise, false, 0, 0)
			skel.FlipX = tc.flipX
			skel.FlipY = tc.flipY
			if err := skel.SetConstraintTarget("arm_ik", tc.tx, tc.ty); err != nil {
				t.Fatal(err)
			}
			skel.UpdateWorldTransforms()
			lower, _ := skel.WorldBone("lower")
			hand, _ := skel.WorldBone("hand")
			if errDist := dist2D(hand.X, hand.Y, tc.tx, tc.ty); !(errDist <= 1e-4) {
				t.Fatalf("%s: hand=(%v,%v), want (%v,%v), dist=%v", tc.name, hand.X, hand.Y, tc.tx, tc.ty, errDist)
			}
			if !near(lower.X, tc.wantMidX, 1e-4) || !near(lower.Y, tc.wantMidY, 1e-4) {
				t.Fatalf("%s: mirrored mid=(%v,%v), want (%v,%v)", tc.name, lower.X, lower.Y, tc.wantMidX, tc.wantMidY)
			}
		})
	}
}

func TestTwoBoneIKOutOfReachCollapsedStretchSoftnessAndMix(t *testing.T) {
	// Out of reach (l1=30, l2=20, max=50, target at (100, 0)).
	_, skel := newTwoBoneArmRig(t, skeletal.Clockwise, false, 0, 0)
	_ = skel.SetConstraintTarget("arm_ik", 100, 0)
	skel.UpdateWorldTransforms()
	hand, _ := skel.WorldBone("hand")
	if !near(hand.X, 50, 1e-4) || !near(hand.Y, 0, 1e-4) {
		t.Fatalf("out-of-reach hand=(%v,%v), want (50,0)", hand.X, hand.Y)
	}

	// Too close (minDist = |30 - 20| = 10, target at (2, 0)).
	_ = skel.SetConstraintTarget("arm_ik", 2, 0)
	skel.UpdateWorldTransforms()
	hand, _ = skel.WorldBone("hand")
	if !near(hand.X, 10, 1e-4) || !near(hand.Y, 0, 1e-4) {
		t.Fatalf("too-close hand=(%v,%v), want (10,0)", hand.X, hand.Y)
	}

	// Coincident with root (0, 0) -> finite and clamped to minDist=10.
	_ = skel.SetConstraintTarget("arm_ik", 0, 0)
	skel.UpdateWorldTransforms()
	hand, _ = skel.WorldBone("hand")
	if math.IsNaN(float64(hand.X)) || math.IsNaN(float64(hand.Y)) {
		t.Fatalf("coincident target produced NaN: %+v", hand)
	}
	if d := dist2D(hand.X, hand.Y, 0, 0); !near(d, 10, 1e-4) {
		t.Fatalf("coincident target hand dist=%v, want 10", d)
	}

	// Equal-length bones with target coincident with root (0, 0).
	sdEq := &skeletal.SkeletonData{
		Version: skeletal.FormatVersion,
		Bones: []skeletal.BoneData{
			{Name: "u", ScaleX: 1, ScaleY: 1, Length: 20},
			{Name: "l", Parent: "u", X: 20, ScaleX: 1, ScaleY: 1, Length: 20},
			{Name: "t", Parent: "l", X: 20, ScaleX: 1, ScaleY: 1},
		},
		Constraints: []skeletal.ConstraintData{
			{TwoBoneIK: &skeletal.TwoBoneIK{Name: "eq", Root: "u", Mid: "l", Tip: "t", Mix: 1}},
		},
	}
	eqSkel := skeletal.NewSkeleton(sdEq, nil)
	_ = eqSkel.SetConstraintTarget("eq", 0, 0)
	eqSkel.UpdateWorldTransforms()
	tipEq, _ := eqSkel.WorldBone("t")
	if math.IsNaN(float64(tipEq.X)) || math.IsNaN(float64(tipEq.Y)) || !(dist2D(tipEq.X, tipEq.Y, 0, 0) <= 1e-4) {
		t.Fatalf("equal-length coincident target tip=%+v, want (0,0)", tipEq)
	}

	// Softness keeps reach smoothly below maxDist=50 even when target is beyond 50.
	_, soft := newTwoBoneArmRig(t, skeletal.Clockwise, false, 0, 10)
	_ = soft.SetConstraintTarget("arm_ik", 50, 0)
	soft.UpdateWorldTransforms()
	softHand, _ := soft.WorldBone("hand")
	softDist := dist2D(softHand.X, softHand.Y, 0, 0)
	if !(softDist > 45 && softDist < 50) {
		t.Fatalf("softness hand dist=%v, want strictly between 45 and 50", softDist)
	}

	// Stretch reaches (75, 0) within 1e-4 when uncapped, and caps at 60 when MaxStretch=1.2.
	_, stretch := newTwoBoneArmRig(t, skeletal.Clockwise, true, 0, 0)
	_ = stretch.SetConstraintTarget("arm_ik", 75, 0)
	stretch.UpdateWorldTransforms()
	sh, _ := stretch.WorldBone("hand")
	if errDist := dist2D(sh.X, sh.Y, 75, 0); !(errDist <= 1e-4) {
		t.Fatalf("stretch hand=(%v,%v), want (75,0)", sh.X, sh.Y)
	}
	_, capped := newTwoBoneArmRig(t, skeletal.Clockwise, true, 1.2, 0)
	_ = capped.SetConstraintTarget("arm_ik", 100, 0)
	capped.UpdateWorldTransforms()
	ch, _ := capped.WorldBone("hand")
	if !near(ch.X, 60, 1e-4) || !near(ch.Y, 0, 1e-4) {
		t.Fatalf("capped stretch hand=(%v,%v), want (60,0)", ch.X, ch.Y)
	}

	// Mix = 0 restores exact bind pose without mutating localBones.
	_ = skel.SetConstraintTarget("arm_ik", 20, 20)
	_ = skel.SetConstraintMix("arm_ik", 1)
	skel.UpdateWorldTransforms()
	handFull, _ := skel.WorldBone("hand")
	_ = skel.SetConstraintMix("arm_ik", 0)
	skel.UpdateWorldTransforms()
	handZero, _ := skel.WorldBone("hand")
	if !near(handZero.X, 50, 1e-4) || !near(handZero.Y, 0, 1e-4) {
		t.Fatalf("mix=0 hand=(%v,%v), want bind pose (50,0)", handZero.X, handZero.Y)
	}
	_ = skel.SetConstraintMix("arm_ik", 0.5)
	skel.UpdateWorldTransforms()
	handHalf, _ := skel.WorldBone("hand")
	if near(handHalf.X, handZero.X, 1e-2) || near(handHalf.X, handFull.X, 1e-2) {
		t.Fatalf("mix=0.5 hand=(%v,%v) not between zero=(%v,%v) and full=(%v,%v)", handHalf.X, handHalf.Y, handZero.X, handZero.Y, handFull.X, handFull.Y)
	}

	// Virtual tip (empty Tip using Mid.Length > 0).
	sdVirt := &skeletal.SkeletonData{
		Version: skeletal.FormatVersion,
		Bones: []skeletal.BoneData{
			{Name: "u", ScaleX: 1, ScaleY: 1, Length: 20},
			{Name: "l", Parent: "u", X: 20, ScaleX: 1, ScaleY: 1, Length: 20},
		},
		Constraints: []skeletal.ConstraintData{
			{TwoBoneIK: &skeletal.TwoBoneIK{Name: "virt", Root: "u", Mid: "l", Mix: 1}},
		},
	}
	virt := skeletal.NewSkeleton(sdVirt, nil)
	_ = virt.SetConstraintTarget("virt", 20, 20)
	virt.UpdateWorldTransforms()
	lw, _ := virt.WorldBone("l")
	// Virtual tip at local (20, 0) of lower bone.
	tipX := lw.X + float32(math.Cos(float64(lw.Rotation)))*20
	tipY := lw.Y + float32(math.Sin(float64(lw.Rotation)))*20
	if errDist := dist2D(tipX, tipY, 20, 20); !(errDist <= 1e-4) {
		t.Fatalf("virtual tip=(%v,%v), want (20,20)", tipX, tipY)
	}
}

func TestChainIKFABRIKAndCCDConvergenceAndLimits(t *testing.T) {
	for _, solver := range []skeletal.IKSolver{skeletal.FABRIK, skeletal.CCD} {
		t.Run(solver.String(), func(t *testing.T) {
			mkRig := func(limits []skeletal.BoneAngleLimit) *skeletal.Skeleton {
				sd := &skeletal.SkeletonData{
					Version: skeletal.FormatVersion,
					Bones: []skeletal.BoneData{
						{Name: "b0", ScaleX: 1, ScaleY: 1, Length: 20},
						{Name: "b1", Parent: "b0", X: 20, ScaleX: 1, ScaleY: 1, Length: 20},
						{Name: "b2", Parent: "b1", X: 20, ScaleX: 1, ScaleY: 1, Length: 20},
						{Name: "tip", Parent: "b2", X: 20, ScaleX: 1, ScaleY: 1},
					},
					Constraints: []skeletal.ConstraintData{
						{
							ChainIK: &skeletal.ChainIK{
								Name:       "tail",
								Root:       "b0",
								Tip:        "tip",
								Solver:     solver,
								Iterations: 40,
								Tolerance:  1e-4,
								Mix:        1,
								Limits:     limits,
							},
						},
					},
				}
				return skeletal.NewSkeleton(sd, nil)
			}

			// 1. Unconstrained convergence + determinism.
			s1 := mkRig(nil)
			s2 := mkRig(nil)
			_ = s1.SetConstraintTarget("tail", 30, 35)
			_ = s2.SetConstraintTarget("tail", 30, 35)
			s1.UpdateWorldTransforms()
			s2.UpdateWorldTransforms()

			tip1, _ := s1.WorldBone("tip")
			tip2, _ := s2.WorldBone("tip")
			if errDist := dist2D(tip1.X, tip1.Y, 30, 35); !(errDist <= 1e-3) {
				t.Fatalf("%s unconstrained tip=(%v,%v), dist=%v > 1e-3", solver, tip1.X, tip1.Y, errDist)
			}
			if tip1 != tip2 {
				t.Fatalf("%s non-deterministic: %+v vs %+v", solver, tip1, tip2)
			}

			// 2. Collinear interior target (30, 0) breaks singularity and reaches target.
			_ = s1.SetConstraintTarget("tail", 30, 0)
			s1.UpdateWorldTransforms()
			tipCol, _ := s1.WorldBone("tip")
			if errDist := dist2D(tipCol.X, tipCol.Y, 30, 0); !(errDist <= 1e-2) {
				t.Fatalf("%s collinear target tip=(%v,%v), dist=%v", solver, tipCol.X, tipCol.Y, errDist)
			}

			// 3. Per-bone local angle limits strictly respected (and FlipX safe).
			limits := []skeletal.BoneAngleLimit{
				{Bone: "b0", MinAngle: -0.35, MaxAngle: 0.35},
				{Bone: "b1", MinAngle: -0.45, MaxAngle: 0.45},
				{Bone: "b2", MinAngle: -0.45, MaxAngle: 0.45},
			}
			sLim := mkRig(limits)
			_ = sLim.SetConstraintTarget("tail", 10, 50) // steep downward pull would exceed 0.35 on b0 without limits
			sLim.UpdateWorldTransforms()

			b0, _ := sLim.WorldBone("b0")
			b1, _ := sLim.WorldBone("b1")
			b2, _ := sLim.WorldBone("b2")
			local0 := b0.Rotation
			local1 := b1.Rotation - b0.Rotation
			local2 := b2.Rotation - b1.Rotation
			if !(local0 >= -0.351) || !(local0 <= 0.351) {
				t.Fatalf("%s b0 local rot %v violated [-0.35, 0.35]", solver, local0)
			}
			if !(local1 >= -0.451) || !(local1 <= 0.451) {
				t.Fatalf("%s b1 local rot %v violated [-0.45, 0.45]", solver, local1)
			}
			if !(local2 >= -0.451) || !(local2 <= 0.451) {
				t.Fatalf("%s b2 local rot %v violated [-0.45, 0.45]", solver, local2)
			}

			// 4. FlipX convergence.
			sFlip := mkRig(nil)
			sFlip.FlipX = true
			_ = sFlip.SetConstraintTarget("tail", -30, 35)
			sFlip.UpdateWorldTransforms()
			tipF, _ := sFlip.WorldBone("tip")
			if errDist := dist2D(tipF.X, tipF.Y, -30, 35); !(errDist <= 1e-3) {
				t.Fatalf("%s FlipX tip=(%v,%v), dist=%v > 1e-3", solver, tipF.X, tipF.Y, errDist)
			}
		})
	}
}

func makeSkinnedChainRig(t *testing.T, constraints []skeletal.ConstraintData) *skeletal.Skeleton {
	t.Helper()
	sd := &skeletal.SkeletonData{
		Version: skeletal.FormatVersion,
		Name:    "ribbon",
		Bones: []skeletal.BoneData{
			{Name: "root", ScaleX: 1, ScaleY: 1},
			{Name: "b0", Parent: "root", ScaleX: 1, ScaleY: 1, Length: 20},
			{Name: "b1", Parent: "b0", X: 20, ScaleX: 1, ScaleY: 1, Length: 20},
			{Name: "b2", Parent: "b1", X: 20, ScaleX: 1, ScaleY: 1, Length: 20},
			{Name: "ctrl", Parent: "root", X: 30, Y: 25, Rotation: 0.5, ScaleX: 1.5, ScaleY: 0.75},
		},
		Slots: []skeletal.SlotData{
			{Name: "ribbon", Bone: "root", Alpha: 1},
		},
		Skins: map[string]skeletal.Skin{
			"default": {
				"ribbon": {
					ScaleX: 1,
					ScaleY: 1,
					Mesh: &skeletal.MeshAttachment{
						Frame:     "ribbon",
						UVs:       []float32{0, 0, 0.5, 0, 1, 0, 1, 1},
						Vertices:  []float32{0, 0, 20, 0, 40, 0, 60, 0},
						Triangles: []uint16{0, 1, 2, 1, 2, 3},
						Weights: [][]skeletal.MeshWeight{
							{{Bone: "b0", Weight: 1}},
							{{Bone: "b0", Weight: 0.5}, {Bone: "b1", Weight: 0.5}},
							{{Bone: "b1", Weight: 0.5}, {Bone: "b2", Weight: 0.5}},
							{{Bone: "b2", Weight: 1}},
						},
					},
				},
			},
		},
		Constraints: constraints,
	}
	if err := sd.Compile(); err != nil {
		t.Fatalf("Compile: %v", err)
	}
	atlas := &sprite.Atlas{
		Image: core.ImageSource{URI: "asset:ribbon.png"},
		Frames: map[string]sprite.Frame{
			"ribbon": {Name: "ribbon", X: 0, Y: 0, W: 64, H: 16, Width: 64, Height: 16},
		},
	}
	return skeletal.NewSkeleton(sd, atlas)
}

func TestAimConstraintClampsFlipAndDeformsMesh(t *testing.T) {
	skel := makeSkinnedChainRig(t, []skeletal.ConstraintData{
		{
			Aim: &skeletal.AimConstraint{
				Name:     "aim0",
				Bone:     "b0",
				AxisX:    1,
				AxisY:    0,
				MinAngle: -0.6,
				MaxAngle: 0.6,
				Mix:      1,
			},
		},
	})
	bindVerts, _, ok := skel.DeformedMesh("ribbon", nil)
	if !ok {
		t.Fatal("DeformedMesh failed")
	}
	bindCopy := append([]float32(nil), bindVerts...)

	// Aim within limits at +0.4 rad.
	tx := float32(math.Cos(0.4)) * 50
	ty := float32(math.Sin(0.4)) * 50
	if err := skel.SetConstraintTarget("aim0", tx, ty); err != nil {
		t.Fatal(err)
	}
	skel.UpdateWorldTransforms()
	b0, _ := skel.WorldBone("b0")
	if !near(b0.Rotation, 0.4, 1e-4) {
		t.Fatalf("aim b0.Rotation=%v, want 0.4", b0.Rotation)
	}
	// Weighted mesh vertex 3 (at bind (60, 0), weighted to b2 child of b0) rotates to (60*cos(0.4), 60*sin(0.4)).
	defVerts, _, ok := skel.DeformedMesh("ribbon", nil)
	if !ok {
		t.Fatal("DeformedMesh after aim failed")
	}
	wantX := float32(math.Cos(0.4)) * 60
	wantY := float32(math.Sin(0.4)) * 60
	if !near(defVerts[6], wantX, 1e-3) || !near(defVerts[7], wantY, 1e-3) {
		t.Fatalf("aim deformed vertex 3 = (%v,%v), want (%v,%v) (bind was (%v,%v))", defVerts[6], defVerts[7], wantX, wantY, bindCopy[6], bindCopy[7])
	}

	// Target past MaxAngle (straight down +pi/2) clamps to +0.6.
	_ = skel.SetConstraintTarget("aim0", 0, 50)
	skel.UpdateWorldTransforms()
	b0, _ = skel.WorldBone("b0")
	if !near(b0.Rotation, 0.6, 1e-4) {
		t.Fatalf("clamped aim b0.Rotation=%v, want 0.6", b0.Rotation)
	}

	// FlipX aims cleanly toward (-cos(0.3), sin(0.3)).
	skel.FlipX = true
	_ = skel.SetConstraintTarget("aim0", -float32(math.Cos(0.3))*50, float32(math.Sin(0.3))*50)
	skel.UpdateWorldTransforms()
	b0, _ = skel.WorldBone("b0")
	// Under FlipX, local +X points at angle (pi + b0.Rotation). Target is at (pi - 0.3), so b0.Rotation = -0.3.
	if !near(b0.Rotation, -0.3, 1e-4) {
		t.Fatalf("FlipX aim b0.Rotation=%v, want -0.3", b0.Rotation)
	}
}

func TestTransformConstraintMixesAndDeformsMesh(t *testing.T) {
	skel := makeSkinnedChainRig(t, []skeletal.ConstraintData{
		{
			Transform: &skeletal.TransformConstraint{
				Name:         "follow",
				Bone:         "b0",
				TargetBone:   "ctrl",
				TranslateMix: 1,
				RotateMix:    1,
				ScaleMix:     1,
				Mix:          1,
			},
		},
	})
	skel.UpdateWorldTransforms()
	b0, _ := skel.WorldBone("b0")
	ctrl, _ := skel.WorldBone("ctrl")
	checkBone(t, "b0 follows ctrl", b0, ctrl)

	// Vertex 0 is at (0,0) weighted 100% to b0 -> must land at ctrl.(X, Y) = (30, 25).
	verts, _, ok := skel.DeformedMesh("ribbon", nil)
	if !ok {
		t.Fatal("DeformedMesh failed")
	}
	if !near(verts[0], 30, 1e-3) || !near(verts[1], 25, 1e-3) {
		t.Fatalf("transform deformed vertex 0 = (%v,%v), want (30,25)", verts[0], verts[1])
	}

	// Partial mix = 0.5 blends halfway back toward bind pose (0, 0).
	if err := skel.SetConstraintMix("follow", 0.5); err != nil {
		t.Fatal(err)
	}
	skel.UpdateWorldTransforms()
	b0Half, _ := skel.WorldBone("b0")
	if !near(b0Half.X, 15, 1e-4) || !near(b0Half.Y, 12.5, 1e-4) || !near(b0Half.Rotation, 0.25, 1e-4) {
		t.Fatalf("mix=0.5 b0 = %+v, want X=15 Y=12.5 Rot=0.25", b0Half)
	}
}

func TestPathConstraintCurveAndMeshDeformation(t *testing.T) {
	skel := makeSkinnedChainRig(t, []skeletal.ConstraintData{
		{
			Path: &skeletal.PathConstraint{
				Name:         "spine_path",
				Bones:        []string{"b0", "b1", "b2"},
				Points:       []float32{0, 0, 0, 20, 0, 40, 0, 60},
				TranslateMix: 1,
				RotateMix:    1,
				Mix:          1,
			},
		},
	})
	skel.UpdateWorldTransforms()

	// Straight vertical path down +Y: b0 at (0,0), b1 at (0,20), b2 at (0,40), all rotated +pi/2.
	for i, name := range []string{"b0", "b1", "b2"} {
		wb, _ := skel.WorldBone(name)
		wantY := float32(i * 20)
		if !near(wb.X, 0, 1e-3) || !near(wb.Y, wantY, 1e-3) || !near(wb.Rotation, math.Pi/2, 1e-3) {
			t.Fatalf("path %s = %+v, want X=0 Y=%v Rot=pi/2", name, wb, wantY)
		}
	}
	// Weighted mesh vertex 3 at bind (60, 0) weighted to b2 lands at (0, 60).
	verts, _, ok := skel.DeformedMesh("ribbon", nil)
	if !ok {
		t.Fatal("DeformedMesh failed")
	}
	if !near(verts[6], 0, 1e-2) || !near(verts[7], 60, 1e-2) {
		t.Fatalf("path deformed vertex 3 = (%v,%v), want (0,60)", verts[6], verts[7])
	}

	// Override with a runtime tween.Curve (cubic Bezier arching up in -Y).
	curve := tween.CubicBezier(
		core.Point{X: 10, Y: 0},
		core.Point{X: 30, Y: -30},
		core.Point{X: 50, Y: -30},
		core.Point{X: 70, Y: 0},
	)
	if err := skel.SetConstraintCurve("spine_path", curve); err != nil {
		t.Fatalf("SetConstraintCurve: %v", err)
	}
	skel.UpdateWorldTransforms()
	b0, _ := skel.WorldBone("b0")
	b1, _ := skel.WorldBone("b1")
	p0 := curve.PointAtDistance(0)
	p1 := curve.PointAtDistance(20)
	if !near(b0.X, float32(p0.X), 1e-3) || !near(b0.Y, float32(p0.Y), 1e-3) {
		t.Fatalf("curve b0=(%v,%v), want (%v,%v)", b0.X, b0.Y, p0.X, p0.Y)
	}
	if !near(b1.X, float32(p1.X), 1e-3) || !near(b1.Y, float32(p1.Y), 1e-3) {
		t.Fatalf("curve b1=(%v,%v), want (%v,%v)", b1.X, b1.Y, p1.X, p1.Y)
	}
}

func TestSpringBoneDeterminismGravityAccelClampsResetAndMesh(t *testing.T) {
	mkSpring := func() *skeletal.Skeleton {
		return makeSkinnedChainRig(t, []skeletal.ConstraintData{
			{
				Spring: &skeletal.SpringBone{
					Name:      "cape_spring",
					Bone:      "b1",
					AxisX:     1,
					AxisY:     0,
					Length:    20,
					Stiffness: 100,
					Damping:   8,
					GravityY:  500,
					Inertia:   1,
					MinAngle:  -0.7,
					MaxAngle:  0.7,
					Mix:       1,
				},
			},
		})
	}

	s1 := mkSpring()
	s2 := mkSpring()
	step := time.Second / 60

	// 1. Determinism under fixed dt with gravity + parent acceleration.
	for i := range 30 {
		if i < 10 {
			s1.X += 4
			s2.X += 4
		}
		s1.Update(step)
		s2.Update(step)
	}
	b1A, _ := s1.WorldBone("b1")
	b1B, _ := s2.WorldBone("b1")
	if b1A != b1B {
		t.Fatalf("SpringBone non-deterministic: %+v vs %+v", b1A, b1B)
	}
	// Positive GravityY pulls horizontal (+X) bone clockwise (+rotation) and stays within [MinAngle, MaxAngle].
	if !(b1A.Rotation > 0.05 && b1A.Rotation <= 0.7001) {
		t.Fatalf("SpringBone b1.Rotation=%v, want in (0.05, 0.7]", b1A.Rotation)
	}

	// 2. Repeated UpdateWorldTransforms() (dt == 0) must NOT advance simulation.
	s1.UpdateWorldTransforms()
	s1.UpdateWorldTransforms()
	b1Again, _ := s1.WorldBone("b1")
	if b1Again != b1A {
		t.Fatalf("UpdateWorldTransforms advanced SpringBone: %+v vs %+v", b1Again, b1A)
	}

	// 3. Weighted mesh deforms with SpringBone rotation (vertex 3 moves downward in +Y).
	verts, _, ok := s1.DeformedMesh("ribbon", nil)
	if !ok {
		t.Fatal("DeformedMesh failed")
	}
	if !(verts[7] > 2.0) {
		t.Fatalf("SpringBone did not deform mesh vertex 3 downward: (%v,%v)", verts[6], verts[7])
	}

	// 4. Stability under zero, negative, and huge dt (10 seconds).
	s1.Update(0)
	s1.Update(-step)
	s1.Update(10 * time.Second)
	b1Huge, _ := s1.WorldBone("b1")
	if math.IsNaN(float64(b1Huge.Rotation)) || math.IsInf(float64(b1Huge.Rotation), 0) || !(b1Huge.Rotation >= -0.7001) || !(b1Huge.Rotation <= 0.7001) {
		t.Fatalf("SpringBone unstable after huge dt: %+v", b1Huge)
	}

	// 5. ResetToBindPose() resets spring state cleanly and reproduces exact trajectory.
	s1.X = 0
	s1.ResetToBindPose()
	b1Reset, _ := s1.WorldBone("b1")
	if !near(b1Reset.Rotation, 0, 1e-6) {
		t.Fatalf("after ResetToBindPose b1.Rotation=%v, want 0", b1Reset.Rotation)
	}
	for i := range 30 {
		if i < 10 {
			s1.X += 4
		}
		s1.Update(step)
	}
	b1Replay, _ := s1.WorldBone("b1")
	if b1Replay != b1A {
		t.Fatalf("after ResetToBindPose replay differed: %+v vs %+v", b1Replay, b1A)
	}
}

func TestSharedSkeletonDataIsolatesSpringAndTargetState(t *testing.T) {
	sd := &skeletal.SkeletonData{
		Version: skeletal.FormatVersion,
		Bones: []skeletal.BoneData{
			{Name: "root", ScaleX: 1, ScaleY: 1},
			{Name: "hair", Parent: "root", X: 10, ScaleX: 1, ScaleY: 1, Length: 20},
		},
		Constraints: []skeletal.ConstraintData{
			{
				Spring: &skeletal.SpringBone{
					Name:      "hair_s",
					Bone:      "hair",
					Stiffness: 80,
					Damping:   6,
					GravityY:  400,
					Inertia:   1,
					Mix:       1,
				},
			},
		},
	}
	a := skeletal.NewSkeleton(sd, nil)
	b := skeletal.NewSkeleton(sd, nil)
	for range 15 {
		a.Update(time.Second / 60)
	}
	ha, _ := a.WorldBone("hair")
	hb, _ := b.WorldBone("hair")
	if ha.Rotation == 0 {
		t.Fatal("expected skeleton a hair to swing under gravity")
	}
	if hb.Rotation != 0 {
		t.Fatalf("skeleton b leaked spring state from a: %v", hb.Rotation)
	}
}

func TestRuntimeValidationAndSetLocalBone(t *testing.T) {
	_, skel := newTwoBoneArmRig(t, skeletal.Clockwise, false, 0, 0)
	nan := float32(math.NaN())
	inf := float32(math.Inf(1))

	if err := skel.SetConstraintTarget("missing", 1, 2); err == nil {
		t.Fatal("expected error for unknown constraint target")
	}
	if err := skel.SetConstraintTarget("arm_ik", nan, 0); err == nil {
		t.Fatal("expected error for NaN target X")
	}
	if err := skel.SetConstraintTarget("arm_ik", 0, inf); err == nil {
		t.Fatal("expected error for Inf target Y")
	}
	if err := skel.SetConstraintMix("missing", 0.5); err == nil {
		t.Fatal("expected error for unknown constraint mix")
	}
	if err := skel.SetConstraintMix("arm_ik", -0.1); err == nil {
		t.Fatal("expected error for negative mix")
	}
	if err := skel.SetConstraintMix("arm_ik", 1.1); err == nil {
		t.Fatal("expected error for mix > 1")
	}
	if err := skel.SetConstraintMix("arm_ik", nan); err == nil {
		t.Fatal("expected error for NaN mix")
	}
	if err := skel.SetConstraintCurve("arm_ik", nil); err == nil {
		t.Fatal("expected error for SetConstraintCurve on non-path constraint")
	}
	if err := skel.SetLocalBone("missing", skeletal.BoneTransform{ScaleX: 1, ScaleY: 1}); err == nil {
		t.Fatal("expected error for unknown bone in SetLocalBone")
	}
	if err := skel.SetLocalBone("root", skeletal.BoneTransform{X: nan, ScaleX: 1, ScaleY: 1}); err == nil {
		t.Fatal("expected error for NaN in SetLocalBone")
	}

	// SetLocalBone moves the bone and updates WorldBone via UpdateWorldTransforms.
	_ = skel.SetConstraintMix("arm_ik", 0)
	wantLocal := skeletal.BoneTransform{X: 12, Y: -8, Rotation: 0.25, ScaleX: 1, ScaleY: 1}
	if err := skel.SetLocalBone("root", wantLocal); err != nil {
		t.Fatalf("SetLocalBone: %v", err)
	}
	gotLocal, ok := skel.LocalBone("root")
	if !ok || gotLocal != wantLocal {
		t.Fatalf("LocalBone = %+v, ok=%v, want %+v", gotLocal, ok, wantLocal)
	}
	skel.UpdateWorldTransforms()
	gotWorld, _ := skel.WorldBone("root")
	checkBone(t, "root", gotWorld, wantLocal)

	// Custom ModifierFunc via ModifierStack.
	called := false
	skel.Modifiers().Add(skeletal.ModifierFunc(func(ctx *skeletal.ModifierContext) {
		called = true
		if b, ok := ctx.LocalBone("root"); ok {
			b.X += 5
			ctx.SetLocalBone("root", b)
		}
	}))
	skel.UpdateWorldTransforms()
	if !called {
		t.Fatal("custom ModifierFunc was not invoked")
	}
	gotWorld, _ = skel.WorldBone("root")
	if !near(gotWorld.X, 17, 1e-4) {
		t.Fatalf("custom modifier root.X = %v, want 17", gotWorld.X)
	}
}

func TestConstraintsYAMLRoundTripAndValidation(t *testing.T) {
	doc := skeletal.SchemaComment + `
version: 1
name: full_constraints
bones:
  - {name: root}
  - {name: upper, parent: root, length: 30}
  - {name: lower, parent: upper, x: 30, length: 20}
  - {name: hand, parent: lower, x: 20}
  - {name: head, parent: root, y: -20, length: 12}
  - {name: target, parent: root, x: 35, y: 10}
  - {name: tail0, parent: root, length: 15}
  - {name: tail1, parent: tail0, x: 15, length: 15}
  - {name: tail2, parent: tail1, x: 15, length: 15}
constraints:
  - name: arm_ik
    kind: two_bone_ik
    mix: 0.9
    twoBoneIK: {root: upper, mid: lower, tip: hand, targetBone: target, bend: counterclockwise, stretch: true, maxStretch: 1.5, softness: 4}
  - name: tail_ccd
    kind: chain_ik
    chainIK:
      root: tail0
      tip: tail2
      targetBone: target
      solver: ccd
      iterations: 20
      tolerance: 0.001
      limits:
        - {bone: tail0, minAngle: -0.5, maxAngle: 0.5}
        - {bone: tail1, minAngle: -0.7, maxAngle: 0.7}
  - name: head_aim
    kind: aim
    aim: {bone: head, targetBone: target, axisY: -1, minAngle: -0.6, maxAngle: 0.6}
  - name: follow_target
    kind: transform
    transform: {bone: hand, targetBone: target, offsetX: 2, offsetY: -3, offsetRotation: 0.1, rotateMix: 0.5, scaleMix: 0}
  - name: tail_path
    kind: path
    path:
      bones: [tail0, tail1, tail2]
      points: [0, 0, 20, 10, 40, 0]
      smooth: true
      position: 2
      spacing: 12
      offsetRotation: 0.2
      rotateMix: 0.8
  - name: tail_spring
    kind: spring
    spring: {bone: tail2, axisX: 1, length: 15, stiffness: 150, damping: 12, gravityY: 400, inertia: 0.8, minAngle: -0.9, maxAngle: 0.9}
`
	sd, err := skeletal.Load([]byte(doc))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if len(sd.Constraints) != 6 {
		t.Fatalf("len(Constraints) = %d, want 6", len(sd.Constraints))
	}
	enc, err := skeletal.Encode(sd)
	if err != nil {
		t.Fatalf("Encode: %v", err)
	}
	sd2, err := skeletal.Load(enc)
	if err != nil {
		t.Fatalf("Load(Encode): %v\n%s", err, enc)
	}
	enc2, err := skeletal.Encode(sd2)
	if err != nil {
		t.Fatalf("Encode(Load(Encode)): %v", err)
	}
	if !bytes.Equal(enc, enc2) {
		t.Fatalf("round-trip encode not idempotent:\n--- first ---\n%s\n--- second ---\n%s", enc, enc2)
	}
	if !reflect.DeepEqual(sd.Constraints, sd2.Constraints) {
		t.Fatalf("constraints differ after round-trip:\n got %+v\nwant %+v", sd2.Constraints, sd.Constraints)
	}
}

func TestConstraintsValidationErrors(t *testing.T) {
	base := "version: 1\nbones:\n  - {name: root}\n  - {name: a, parent: root, length: 10}\n  - {name: b, parent: a, x: 10}\n  - {name: c, parent: b, x: 10}\n  - {name: other, parent: root}\nconstraints:\n"
	cases := []struct {
		name string
		yml  string
		want string
	}{
		{"unknown field on constraint", "  - {name: x, kind: aim, extra: 1, aim: {bone: a}}\n", `unknown field "extra"`},
		{"unknown field inside twoBoneIK", "  - {name: x, kind: two_bone_ik, twoBoneIK: {root: a, mid: b, tip: c, gravityY: 1}}\n", `unknown field "gravityY"`},
		{"empty name", "  - {name: '', kind: aim, aim: {bone: a}}\n", "has no name"},
		{"duplicate name", "  - {name: x, kind: aim, aim: {bone: a}}\n  - {name: x, kind: aim, aim: {bone: b}}\n", `duplicate constraint "x"`},
		{"unknown kind", "  - {name: x, kind: bogus, aim: {bone: a}}\n", `unknown kind "bogus"`},
		{"mismatched kind and payload", "  - {name: x, kind: spring, aim: {bone: a}}\n", "requires a spring block"},
		{"multiple payloads", "  - {name: x, kind: aim, aim: {bone: a}, spring: {bone: a}}\n", "exactly one constraint payload"},
		{"mix out of range", "  - {name: x, kind: aim, mix: 1.5, aim: {bone: a}}\n", "out of range"},
		{"mix NaN", "  - {name: x, kind: aim, mix: .nan, aim: {bone: a}}\n", "out of range"},
		{"two_bone_ik unknown root", "  - {name: x, kind: two_bone_ik, twoBoneIK: {root: nope, mid: b, tip: c}}\n", `unknown root bone "nope"`},
		{"two_bone_ik mid not descendant", "  - {name: x, kind: two_bone_ik, twoBoneIK: {root: a, mid: other, tip: c}}\n", "not a descendant"},
		{"two_bone_ik missing tip with zero length", "  - {name: x, kind: two_bone_ik, twoBoneIK: {root: a, mid: b}}\n", "non-positive length"},
		{"two_bone_ik bad bend", "  - {name: x, kind: two_bone_ik, twoBoneIK: {root: a, mid: b, tip: c, bend: sideways}}\n", "unknown bend direction"},
		{"two_bone_ik negative softness", "  - {name: x, kind: two_bone_ik, twoBoneIK: {root: a, mid: b, tip: c, softness: -1}}\n", "softness"},
		{"two_bone_ik bad maxStretch", "  - {name: x, kind: two_bone_ik, twoBoneIK: {root: a, mid: b, tip: c, maxStretch: 0.5}}\n", "maxStretch"},
		{"chain_ik non-descendant tip", "  - {name: x, kind: chain_ik, chainIK: {root: b, tip: a}}\n", "not a descendant"},
		{"chain_ik bad solver", "  - {name: x, kind: chain_ik, chainIK: {root: a, tip: c, solver: magic}}\n", "unknown IK solver"},
		{"chain_ik negative iterations", "  - {name: x, kind: chain_ik, chainIK: {root: a, tip: c, iterations: -1}}\n", "iterations"},
		{"chain_ik negative tolerance", "  - {name: x, kind: chain_ik, chainIK: {root: a, tip: c, tolerance: -0.1}}\n", "tolerance"},
		{"chain_ik limit bone outside chain", "  - {name: x, kind: chain_ik, chainIK: {root: a, tip: c, limits: [{bone: other, minAngle: -1, maxAngle: 1}]}}\n", "not in chain"},
		{"chain_ik limit on tip bone", "  - {name: x, kind: chain_ik, chainIK: {root: a, tip: c, limits: [{bone: c, minAngle: -1, maxAngle: 1}]}}\n", "cannot target tip bone"},
		{"chain_ik limit min > max", "  - {name: x, kind: chain_ik, chainIK: {root: a, tip: c, limits: [{bone: a, minAngle: 1, maxAngle: -1}]}}\n", "invalid angle range"},
		{"chain_ik duplicate limit bone", "  - {name: x, kind: chain_ik, chainIK: {root: a, tip: c, limits: [{bone: a, minAngle: -1, maxAngle: 1}, {bone: a, minAngle: -0.5, maxAngle: 0.5}]}}\n", "duplicate limit"},
		{"aim min > max", "  - {name: x, kind: aim, aim: {bone: a, minAngle: 0.5, maxAngle: -0.5}}\n", "angle range"},
		{"aim NaN axis", "  - {name: x, kind: aim, aim: {bone: a, axisX: .nan}}\n", "not finite"},
		{"transform bad mix", "  - {name: x, kind: transform, transform: {bone: a, translateMix: 2}}\n", "translateMix"},
		{"path empty bones", "  - {name: x, kind: path, path: {bones: []}}\n", "no bones"},
		{"path duplicate bone", "  - {name: x, kind: path, path: {bones: [a, a]}}\n", "duplicate bone"},
		{"path odd points", "  - {name: x, kind: path, path: {bones: [a], points: [0, 0, 1]}}\n", "invalid points length"},
		{"path negative spacing", "  - {name: x, kind: path, path: {bones: [a], spacing: -2}}\n", "spacing"},
		{"spring negative stiffness", "  - {name: x, kind: spring, spring: {bone: a, stiffness: -5}}\n", "stiffness"},
		{"spring negative damping", "  - {name: x, kind: spring, spring: {bone: a, damping: -1}}\n", "damping"},
		{"spring invalid angle limits", "  - {name: x, kind: spring, spring: {bone: a, minAngle: 1, maxAngle: 0.2}}\n", "angle range"},
		{"spring NaN gravity", "  - {name: x, kind: spring, spring: {bone: a, gravityY: .inf}}\n", "not finite"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := skeletal.Load([]byte(base + tc.yml))
			if err == nil {
				t.Fatalf("expected error containing %q, got nil", tc.want)
			}
			if !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("error %q does not contain %q", err.Error(), tc.want)
			}
		})
	}

	// Encode refuses a PathConstraint with a runtime-only Curve.
	sdCurve := &skeletal.SkeletonData{
		Version: skeletal.FormatVersion,
		Bones:   []skeletal.BoneData{{Name: "root", ScaleX: 1, ScaleY: 1}},
		Constraints: []skeletal.ConstraintData{
			{
				Path: &skeletal.PathConstraint{
					Name:         "p",
					Bones:        []string{"root"},
					Curve:        tween.Polyline([]core.Point{{X: 0, Y: 0}, {X: 10, Y: 0}}, false),
					TranslateMix: 1,
					RotateMix:    1,
					Mix:          1,
				},
			},
		},
	}
	if _, err := skeletal.Encode(sdCurve); err == nil {
		t.Fatal("Encode should refuse PathConstraint with non-nil runtime Curve")
	}
}

func TestPostAnimationModifierOrderAndSpringParentAcceleration(t *testing.T) {
	// Hanging bone along +Y (axis=(0, 1)), zero gravity: accelerating root in +X must lag bone left (+clockwise rot).
	sd := &skeletal.SkeletonData{
		Version: skeletal.FormatVersion,
		Bones: []skeletal.BoneData{
			{Name: "root", ScaleX: 1, ScaleY: 1},
			{Name: "cape", Parent: "root", ScaleX: 1, ScaleY: 1, Length: 20},
		},
		Animations: map[string]*skeletal.Animation{
			"sway": {
				Name:     "sway",
				Duration: time.Second,
				Bones: map[string]skeletal.BoneTimeline{
					"root": {
						Rotate: []skeletal.FloatKeyframe{
							{Time: 0, Value: 0},
							{Time: time.Second, Value: 0.6},
						},
					},
				},
			},
		},
		Constraints: []skeletal.ConstraintData{
			{
				Spring: &skeletal.SpringBone{
					Name:      "cape_s",
					Bone:      "cape",
					AxisX:     0,
					AxisY:     1,
					Length:    20,
					Stiffness: 60,
					Damping:   6,
					Inertia:   1,
					Mix:       1,
				},
			},
		},
	}
	skel := skeletal.NewSkeleton(sd, nil)
	step := time.Second / 60
	// Accelerate right (+X): velocity increases from 0 -> 10 -> 20 pts/step.
	skel.X = 0
	skel.Update(step)
	skel.X = 10
	skel.Update(step)
	skel.X = 30
	skel.Update(step)
	cape, _ := skel.WorldBone("cape")
	if !(cape.Rotation > 0.05) {
		t.Fatalf("rightward acceleration should lag hanging cape clockwise (+rot), got %v", cape.Rotation)
	}

	// Reset and verify spring also reacts after animation playback rotates parent.
	skel.X = 0
	skel.ResetToBindPose()
	if err := skel.Play("sway", false); err != nil {
		t.Fatal(err)
	}
	for range 10 {
		skel.Update(step)
	}
	rootW, _ := skel.WorldBone("root")
	capeW, _ := skel.WorldBone("cape")
	// Root rotated clockwise (+rot), so cape should trail behind (capeW.Rotation < rootW.Rotation).
	if !(capeW.Rotation < rootW.Rotation-1e-3) {
		t.Fatalf("cape should lag behind rotating root: root=%v cape=%v", rootW.Rotation, capeW.Rotation)
	}
}

func TestPathConstraintClosedLoopAndWorldSpace(t *testing.T) {
	skel := makeSkinnedChainRig(t, []skeletal.ConstraintData{
		{
			Path: &skeletal.PathConstraint{
				Name:         "loop_path",
				Bones:        []string{"b0", "b1", "b2"},
				Points:       []float32{0, 0, 20, 0, 20, 20, 0, 20},
				Closed:       true,
				WorldSpace:   false,
				Position:     10,
				Spacing:      20,
				TranslateMix: 1,
				RotateMix:    1,
				Mix:          1,
			},
		},
	})
	// Local-space path follows skeleton root translation.
	skel.X, skel.Y = 50, 100
	skel.UpdateWorldTransforms()
	b0, _ := skel.WorldBone("b0")
	if !near(b0.X, 60, 1e-3) || !near(b0.Y, 100, 1e-3) {
		t.Fatalf("local-space closed path b0=(%v,%v), want (60,100)", b0.X, b0.Y)
	}

	// World-space path stays pinned to world coordinates regardless of skel.X/Y.
	skelW := makeSkinnedChainRig(t, []skeletal.ConstraintData{
		{
			Path: &skeletal.PathConstraint{
				Name:         "world_path",
				Bones:        []string{"b0", "b1"},
				Points:       []float32{0, 0, 40, 0},
				WorldSpace:   true,
				TranslateMix: 1,
				RotateMix:    1,
				Mix:          1,
			},
		},
	})
	skelW.X, skelW.Y = 50, 100
	skelW.UpdateWorldTransforms()
	wb0, _ := skelW.WorldBone("b0")
	wb1, _ := skelW.WorldBone("b1")
	if !near(wb0.X, 0, 1e-3) || !near(wb0.Y, 0, 1e-3) || !near(wb1.X, 20, 1e-3) || !near(wb1.Y, 0, 1e-3) {
		t.Fatalf("world-space path bones = (%+v, %+v), want (0,0) and (20,0)", wb0, wb1)
	}
}

func TestConstraintsZeroAllocsPerStep(t *testing.T) {
	sd := &skeletal.SkeletonData{
		Version: skeletal.FormatVersion,
		Name:    "all_zero_alloc",
		Bones: []skeletal.BoneData{
			{Name: "root", ScaleX: 1, ScaleY: 1},
			{Name: "u", Parent: "root", ScaleX: 1, ScaleY: 1, Length: 20},
			{Name: "m", Parent: "u", X: 20, ScaleX: 1, ScaleY: 1, Length: 20},
			{Name: "t", Parent: "m", X: 20, ScaleX: 1, ScaleY: 1},
			{Name: "f0", Parent: "root", ScaleX: 1, ScaleY: 1, Length: 15},
			{Name: "f1", Parent: "f0", X: 15, ScaleX: 1, ScaleY: 1, Length: 15},
			{Name: "f2", Parent: "f1", X: 15, ScaleX: 1, ScaleY: 1},
			{Name: "c0", Parent: "root", ScaleX: 1, ScaleY: 1, Length: 15},
			{Name: "c1", Parent: "c0", X: 15, ScaleX: 1, ScaleY: 1, Length: 15},
			{Name: "c2", Parent: "c1", X: 15, ScaleX: 1, ScaleY: 1},
			{Name: "aim", Parent: "root", ScaleX: 1, ScaleY: 1, Length: 10},
			{Name: "tr", Parent: "root", ScaleX: 1, ScaleY: 1},
			{Name: "p0", Parent: "root", ScaleX: 1, ScaleY: 1, Length: 15},
			{Name: "p1", Parent: "p0", X: 15, ScaleX: 1, ScaleY: 1, Length: 15},
			{Name: "spr", Parent: "root", ScaleX: 1, ScaleY: 1, Length: 20},
			{Name: "ctrl", Parent: "root", X: 25, Y: 15, Rotation: 0.3, ScaleX: 1.2, ScaleY: 0.9},
		},
		Constraints: []skeletal.ConstraintData{
			{TwoBoneIK: &skeletal.TwoBoneIK{Name: "ik", Root: "u", Mid: "m", Tip: "t", TargetBone: "ctrl", Softness: 4, Stretch: true, Mix: 1}},
			{ChainIK: &skeletal.ChainIK{Name: "fab", Root: "f0", Tip: "f2", TargetBone: "ctrl", Solver: skeletal.FABRIK, Iterations: 10, Mix: 1}},
			{ChainIK: &skeletal.ChainIK{Name: "ccd", Root: "c0", Tip: "c2", TargetBone: "ctrl", Solver: skeletal.CCD, Iterations: 10, Mix: 1}},
			{Aim: &skeletal.AimConstraint{Name: "aim", Bone: "aim", TargetBone: "ctrl", MinAngle: -1, MaxAngle: 1, Mix: 1}},
			{Transform: &skeletal.TransformConstraint{Name: "tr", Bone: "tr", TargetBone: "ctrl", TranslateMix: 1, RotateMix: 1, ScaleMix: 1, Mix: 1}},
			{Path: &skeletal.PathConstraint{Name: "path", Bones: []string{"p0", "p1"}, Points: []float32{0, 0, 20, 10, 40, 0}, Smooth: true, TranslateMix: 1, RotateMix: 1, Mix: 1}},
			{Spring: &skeletal.SpringBone{Name: "spr", Bone: "spr", Stiffness: 100, Damping: 10, GravityY: 200, Inertia: 1, MinAngle: -0.5, MaxAngle: 0.5, Mix: 1}},
		},
	}
	skel := skeletal.NewSkeleton(sd, nil)
	step := time.Second / 60
	skel.Update(step)
	allocs := testing.AllocsPerRun(50, func() {
		skel.Update(step)
	})
	if allocs != 0 {
		t.Fatalf("Skeleton.Update with all constraint kinds allocated %.1f allocs/run, want 0", allocs)
	}
}

func TestTwoBoneIKSoftnessStretchContinuityDiagonalAndNegativeParent(t *testing.T) {
	// 1. Softness > 0 + Stretch: verify C0/C1 continuity across softStart (40) and maxDist (50).
	_, skel := newTwoBoneArmRig(t, skeletal.Clockwise, true, 0, 10)
	prevDist := float32(-1)
	prevMidX := float32(0)
	for i := 0; i <= 40; i++ {
		tx := float32(38.0 + float64(i)*0.5) // 38 .. 58, spanning softStart=40 and maxDist=50
		if err := skel.SetConstraintTarget("arm_ik", tx, 0); err != nil {
			t.Fatal(err)
		}
		skel.UpdateWorldTransforms()
		hand, _ := skel.WorldBone("hand")
		mid, _ := skel.WorldBone("lower")
		if errDist := dist2D(hand.X, hand.Y, tx, 0); !(errDist <= 1e-4) {
			t.Fatalf("tx=%v: hand=(%v,%v), want (%v,0), err=%v", tx, hand.X, hand.Y, tx, errDist)
		}
		if prevDist >= 0 {
			// Adjacent 0.5pt target steps must not cause a discontinuous jump in mid joint.
			jump := float32(math.Abs(float64(mid.X - prevMidX)))
			if !(jump <= 1.5) {
				t.Fatalf("discontinuous jump in mid.X at tx=%v: prev=%v cur=%v jump=%v", tx, prevMidX, mid.X, jump)
			}
		}
		prevDist = tx
		prevMidX = mid.X
	}

	// 2. Non-zero child.Y offsets (diagonal/Y-axis bones) and negative non-root parent scale.
	sd := &skeletal.SkeletonData{
		Version: skeletal.FormatVersion,
		Bones: []skeletal.BoneData{
			{Name: "root", ScaleX: 1, ScaleY: 1},
			{Name: "torso", Parent: "root", X: 10, Y: 5, ScaleX: -1, ScaleY: 1},
			{Name: "upper", Parent: "torso", ScaleX: 1, ScaleY: 1},
			{Name: "lower", Parent: "upper", X: 6, Y: 24, ScaleX: 1, ScaleY: 1},
			{Name: "hand", Parent: "lower", X: -4, Y: 18, ScaleX: 1, ScaleY: 1},
		},
		Constraints: []skeletal.ConstraintData{
			{TwoBoneIK: &skeletal.TwoBoneIK{Name: "arm", Root: "upper", Mid: "lower", Tip: "hand", Bend: skeletal.Clockwise, Mix: 1}},
		},
	}
	sDiag := skeletal.NewSkeleton(sd, nil)
	if err := sDiag.SetConstraintTarget("arm", -5, 30); err != nil {
		t.Fatal(err)
	}
	sDiag.UpdateWorldTransforms()
	h, _ := sDiag.WorldBone("hand")
	if errDist := dist2D(h.X, h.Y, -5, 30); !(errDist <= 1e-4) {
		t.Fatalf("diagonal/reflected-parent TwoBoneIK hand=(%v,%v), want (-5,30), dist=%v", h.X, h.Y, errDist)
	}
}

func TestPathConstraintRootScaleAndFlipOrientation(t *testing.T) {
	// 1. Root scale (2, 2) with local-space path and natural spacing must not double-scale bone spacings.
	skel := makeSkinnedChainRig(t, []skeletal.ConstraintData{
		{
			Path: &skeletal.PathConstraint{
				Name:         "p",
				Bones:        []string{"b0", "b1", "b2"},
				Points:       []float32{0, 0, 60, 0},
				WorldSpace:   false,
				TranslateMix: 1,
				RotateMix:    1,
				Mix:          1,
			},
		},
	})
	skel.ScaleX, skel.ScaleY = 2, 2
	skel.UpdateWorldTransforms()
	b0, _ := skel.WorldBone("b0")
	b1, _ := skel.WorldBone("b1")
	b2, _ := skel.WorldBone("b2")
	// Local bones are length 20 each, scaled by 2 => world spacing 40 (NOT 80!).
	if !near(b0.X, 0, 1e-3) || !near(b1.X, 40, 1e-3) || !near(b2.X, 80, 1e-3) {
		t.Fatalf("scaled path X = (%v, %v, %v), want (0, 40, 80)", b0.X, b1.X, b2.X)
	}

	// 2. FlipX/FlipY/FlipXY orientation & OffsetRotation handedness.
	// Path goes along local +X -> under FlipX it goes along world -X; local +X of each bone must point along world -X (not +X!).
	mkOffset := func(offsetRot float32) *skeletal.Skeleton {
		return makeSkinnedChainRig(t, []skeletal.ConstraintData{
			{
				Path: &skeletal.PathConstraint{
					Name:           "p",
					Bones:          []string{"b0", "b1", "b2"},
					Points:         []float32{0, 0, 60, 0},
					OffsetRotation: offsetRot,
					TranslateMix:   1,
					RotateMix:      1,
					Mix:            1,
				},
			},
		})
	}
	sFlipX := mkOffset(0)
	sFlipX.FlipX = true
	sFlipX.UpdateWorldTransforms()
	fb0, _ := sFlipX.WorldBone("b0")
	// Under FlipX, worldRot=0 points local +X in world (-1, 0), matching the mirrored curve (0,0)->(-60,0).
	if !near(float32(math.Cos(float64(fb0.Rotation))), 1, 1e-3) || !near(float32(math.Sin(float64(fb0.Rotation))), 0, 1e-3) {
		t.Fatalf("FlipX path b0.Rotation = %v, want 0 (not pi)", fb0.Rotation)
	}
	// Mesh vertex 3 at bind (60, 0) weighted to b2 must land at (-60, 0), not (+60, 0) or (+20, 0).
	verts, _, ok := sFlipX.DeformedMesh("ribbon", nil)
	if !ok {
		t.Fatal("DeformedMesh failed")
	}
	if !near(verts[6], -60, 1e-2) || !near(verts[7], 0, 1e-2) {
		t.Fatalf("FlipX path deformed vertex 3 = (%v,%v), want (-60,0)", verts[6], verts[7])
	}

	// With OffsetRotation = +0.4: unflipped gives worldRot=+0.4; FlipX mirrors it to worldRot=-0.4.
	sBase := mkOffset(0.4)
	sBase.UpdateWorldTransforms()
	baseB0, _ := sBase.WorldBone("b0")
	sMirr := mkOffset(0.4)
	sMirr.FlipX = true
	sMirr.UpdateWorldTransforms()
	mirrB0, _ := sMirr.WorldBone("b0")
	if !near(baseB0.Rotation, 0.4, 1e-3) || !near(mirrB0.Rotation, -0.4, 1e-3) {
		t.Fatalf("OffsetRotation reflection: base=%v (want 0.4), FlipX=%v (want -0.4)", baseB0.Rotation, mirrB0.Rotation)
	}
}

func TestTransformConstraintOffsetsUnderFlip(t *testing.T) {
	mk := func() *skeletal.Skeleton {
		return makeSkinnedChainRig(t, []skeletal.ConstraintData{
			{
				Transform: &skeletal.TransformConstraint{
					Name:           "follow",
					Bone:           "b0",
					TargetBone:     "ctrl",
					OffsetRotation: 0.3,
					OffsetScaleX:   1.0,
					OffsetScaleY:   0.5,
					TranslateMix:   1,
					RotateMix:      1,
					ScaleMix:       1,
					Mix:            1,
				},
			},
		})
	}
	base := mk()
	base.UpdateWorldTransforms()
	baseB0, _ := base.WorldBone("b0")

	flipX := mk()
	flipX.FlipX = true
	flipX.UpdateWorldTransforms()
	fxB0, _ := flipX.WorldBone("b0")
	// Under FlipX, ctrl has ScaleX=-1.5, Rotation=-0.5.
	// OffsetRotation=+0.3 mirrors to -0.3 => wantRot = -0.8 (exact negation of base +0.8).
	// OffsetScaleX=+1.0 preserves negative sign => wantSX = -1.5 - 1.0 = -2.5 (exact negation of base +2.5).
	if !near(fxB0.Rotation, -baseB0.Rotation, 1e-4) {
		t.Fatalf("FlipX TransformConstraint Rotation=%v, want %v", fxB0.Rotation, -baseB0.Rotation)
	}
	if !near(fxB0.ScaleX, -baseB0.ScaleX, 1e-4) || !near(fxB0.ScaleY, baseB0.ScaleY, 1e-4) {
		t.Fatalf("FlipX TransformConstraint Scale=(%v,%v), want (%v,%v)", fxB0.ScaleX, fxB0.ScaleY, -baseB0.ScaleX, baseB0.ScaleY)
	}

	flipY := mk()
	flipY.FlipY = true
	flipY.UpdateWorldTransforms()
	fyB0, _ := flipY.WorldBone("b0")
	if !near(fyB0.Rotation, -baseB0.Rotation, 1e-4) || !near(fyB0.ScaleX, baseB0.ScaleX, 1e-4) || !near(fyB0.ScaleY, -baseB0.ScaleY, 1e-4) {
		t.Fatalf("FlipY TransformConstraint = %+v, want Rot=%v Scale=(%v,%v)", fyB0, -baseB0.Rotation, baseB0.ScaleX, -baseB0.ScaleY)
	}
}

func TestSpringBoneSpawnLagSpikeMixZeroToOneAndLimits(t *testing.T) {
	step := time.Second / 60

	// 1. Spawn at (200, 300) before first Update(dt) must NOT inject a velocity/acceleration spike.
	sdNoGrav := &skeletal.SkeletonData{
		Version: skeletal.FormatVersion,
		Bones: []skeletal.BoneData{
			{Name: "root", ScaleX: 1, ScaleY: 1},
			{Name: "cape", Parent: "root", ScaleX: 1, ScaleY: 1, Length: 20},
		},
		Constraints: []skeletal.ConstraintData{
			{Spring: &skeletal.SpringBone{Name: "spr", Bone: "cape", AxisY: 1, Length: 20, Stiffness: 80, Damping: 6, Inertia: 1, Mix: 1}},
		},
	}
	spawn := skeletal.NewSkeleton(sdNoGrav, nil)
	spawn.X, spawn.Y = 200, 300
	spawn.Update(step)
	capeSpawn, _ := spawn.WorldBone("cape")
	if !near(capeSpawn.Rotation, 0, 1e-6) {
		t.Fatalf("spawn at (200,300) spiked SpringBone rotation to %v, want 0", capeSpawn.Rotation)
	}

	// 2. Lag spike (dt = 1s) while moving at constant speed (60 pts/s) must use unclamped rawDtSec for vx
	// (constant velocity => acc == 0 => no artificial kick!).
	lag := skeletal.NewSkeleton(sdNoGrav, nil)
	lag.Update(step) // init at X=0
	lag.X = 1        // 1 pt in 1/60s = 60 pts/s
	lag.Update(step)
	lag.X = 61 // 60 pts in 1s = still 60 pts/s!
	lag.Update(time.Second)
	capeLag, _ := lag.WorldBone("cape")
	if !(math.Abs(float64(capeLag.Rotation)) <= 0.3) {
		t.Fatalf("constant-velocity 1s lag spike over-amplified acceleration: rot=%v", capeLag.Rotation)
	}

	// 3. Fading mix 0 -> 1 after teleporting must NOT inject a velocity spike.
	mSkel := skeletal.NewSkeleton(sdNoGrav, nil)
	mSkel.Update(step)
	_ = mSkel.SetConstraintMix("spr", 0)
	mSkel.X = 500
	mSkel.Update(step)
	_ = mSkel.SetConstraintMix("spr", 1)
	mSkel.Update(step)
	capeMix, _ := mSkel.WorldBone("cape")
	if !near(capeMix.Rotation, 0, 1e-6) {
		t.Fatalf("mix 0->1 after teleport injected spike: rot=%v, want 0", capeMix.Rotation)
	}

	// 4. Equal non-zero angle limits lock both SpringBone and AimConstraint cleanly.
	sdLock := &skeletal.SkeletonData{
		Version: skeletal.FormatVersion,
		Bones: []skeletal.BoneData{
			{Name: "root", ScaleX: 1, ScaleY: 1},
			{Name: "s", Parent: "root", ScaleX: 1, ScaleY: 1, Length: 20},
			{Name: "a", Parent: "root", ScaleX: 1, ScaleY: 1, Length: 20},
		},
		Constraints: []skeletal.ConstraintData{
			{Spring: &skeletal.SpringBone{Name: "spr_lock", Bone: "s", Stiffness: 100, Damping: 10, GravityY: 400, MinAngle: 0.3, MaxAngle: 0.3, Mix: 1}},
			{Aim: &skeletal.AimConstraint{Name: "aim_lock", Bone: "a", MinAngle: 0.4, MaxAngle: 0.4, Mix: 1}},
		},
	}
	locked := skeletal.NewSkeleton(sdLock, nil)
	_ = locked.SetConstraintTarget("aim_lock", 0, -50)
	locked.Update(step)
	sb, _ := locked.WorldBone("s")
	ab, _ := locked.WorldBone("a")
	if !near(sb.Rotation, 0.3, 1e-4) {
		t.Fatalf("SpringBone equal non-zero limit [0.3,0.3] gave rot=%v, want 0.3", sb.Rotation)
	}
	if !near(ab.Rotation, 0.4, 1e-4) {
		t.Fatalf("AimConstraint equal non-zero limit [0.4,0.4] gave rot=%v, want 0.4", ab.Rotation)
	}

	// 5. Asymmetric [MinAngle, MaxAngle] under FlipX: local displacement hand*sb.angle stays in [-0.2, 0.8].
	sdAsym := &skeletal.SkeletonData{
		Version: skeletal.FormatVersion,
		Bones: []skeletal.BoneData{
			{Name: "root", ScaleX: 1, ScaleY: 1},
			{Name: "hair", Parent: "root", ScaleX: 1, ScaleY: 1, Length: 20},
		},
		Constraints: []skeletal.ConstraintData{
			{Spring: &skeletal.SpringBone{Name: "asym", Bone: "hair", AxisX: 1, Length: 20, Stiffness: 10, Damping: 1, GravityY: 2000, Inertia: 1, MinAngle: -0.2, MaxAngle: 0.8, Mix: 1}},
		},
	}
	asym := skeletal.NewSkeleton(sdAsym, nil)
	asym.FlipX = true
	for range 40 {
		asym.Update(step)
	}
	// Under FlipX, world gravity +Y pulls local +X (which points left) counter-clockwise (world angle < 0),
	// which corresponds to positive local rotation (+0.8 in [MinAngle=-0.2, MaxAngle=0.8]).
	// worldRot = 0 - localRot => worldRot must clamp at -0.8 (localRot == +0.8), NOT -0.2!
	hw, _ := asym.WorldBone("hair")
	localRot := -hw.Rotation
	if !(localRot >= -0.2001) || !(localRot <= 0.8001) || !(localRot >= 0.5) {
		t.Fatalf("FlipX asymmetric SpringBone localRot=%v (worldRot=%v), want clamped near +0.8 within [-0.2, 0.8]", localRot, hw.Rotation)
	}
}

func TestChainIKCollinearWithLockedAndOneSidedLimits(t *testing.T) {
	for _, solver := range []skeletal.IKSolver{skeletal.FABRIK, skeletal.CCD} {
		t.Run(solver.String(), func(t *testing.T) {
			sd := &skeletal.SkeletonData{
				Version: skeletal.FormatVersion,
				Bones: []skeletal.BoneData{
					{Name: "b0", ScaleX: 1, ScaleY: 1, Length: 20},
					{Name: "b1", Parent: "b0", X: 20, ScaleX: 1, ScaleY: 1, Length: 20},
					{Name: "b2", Parent: "b1", X: 20, ScaleX: 1, ScaleY: 1, Length: 20},
					{Name: "tip", Parent: "b2", X: 20, ScaleX: 1, ScaleY: 1},
				},
				Constraints: []skeletal.ConstraintData{
					{
						ChainIK: &skeletal.ChainIK{
							Name:       "tail",
							Root:       "b0",
							Tip:        "tip",
							Solver:     solver,
							Iterations: 300,
							Tolerance:  1e-3,
							Mix:        1,
							Limits: []skeletal.BoneAngleLimit{
								// Joint 1 is completely locked at 0; joint 2 only bends in [-2.5, 0] (one-sided).
								{Bone: "b1", MinAngle: 0, MaxAngle: 0},
								{Bone: "b2", MinAngle: -2.5, MaxAngle: 0},
							},
						},
					},
				},
			}
			skel := skeletal.NewSkeleton(sd, nil)
			// Collinear target strictly inside reach: (30, 0) along initial straight chain (0,0)->(60,0).
			if err := skel.SetConstraintTarget("tail", 30, 0); err != nil {
				t.Fatal(err)
			}
			skel.UpdateWorldTransforms()
			tip, _ := skel.WorldBone("tip")
			if errDist := dist2D(tip.X, tip.Y, 30, 0); !(errDist <= 1e-1) {
				t.Fatalf("%s failed to break collinearity with locked b1 & one-sided b2: tip=(%v,%v) dist=%v", solver, tip.X, tip.Y, errDist)
			}
			b0, _ := skel.WorldBone("b0")
			b1, _ := skel.WorldBone("b1")
			b2, _ := skel.WorldBone("b2")
			if !near(b1.Rotation-b0.Rotation, 0, 1e-4) {
				t.Fatalf("%s violated locked b1 limit [0,0]: delta=%v", solver, b1.Rotation-b0.Rotation)
			}
			d2 := b2.Rotation - b1.Rotation
			if !(d2 >= -2.501) || !(d2 <= 0.001) {
				t.Fatalf("%s violated one-sided b2 limit [-2.5,0]: delta=%v", solver, d2)
			}
		})
	}
}

func TestModifiersDirectMutationInvalidatesEnsureWorldTransforms(t *testing.T) {
	skel := makeSkinnedChainRig(t, nil)
	bindVerts, _, ok := skel.DeformedMesh("ribbon", nil)
	if !ok {
		t.Fatal("DeformedMesh bind failed")
	}
	bindTipY := bindVerts[7]

	// Add a modifier directly via skel.Modifiers().Add(...) and immediately call DeformedMesh/Bounds/Draw
	// without manually calling UpdateWorldTransforms().
	skel.Modifiers().Add(&skeletal.AimConstraint{
		Name:  "aim_direct",
		Bone:  "b0",
		AxisX: 1,
		Mix:   1,
	})
	if err := skel.Modifiers().SetTarget("aim_direct", 0, 60); err != nil {
		t.Fatal(err)
	}
	afterVerts, _, ok := skel.DeformedMesh("ribbon", nil)
	if !ok {
		t.Fatal("DeformedMesh after Modifiers().Add failed")
	}
	if near(afterVerts[7], bindTipY, 1.0) {
		t.Fatalf("DeformedMesh did not invalidate after direct Modifiers().Add/SetTarget: tipY=%v bindTipY=%v", afterVerts[7], bindTipY)
	}
	bounds := skel.Bounds()
	if !(bounds.H >= 30) {
		t.Fatalf("Bounds did not reflect direct Modifiers() mutation: %+v", bounds)
	}
	d := core.NewDrawing(nil)
	skel.Draw(d)
	if len(d.Ops) == 0 {
		t.Fatal("Draw produced no ops")
	}
}

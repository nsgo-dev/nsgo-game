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

func makeVRMHumanoidDoc(t *testing.T, prefix string) *gltf.Document {
	t.Helper()
	// Minimal 17-bone humanoid hierarchy with arbitrary node names (to verify VRMC_vrm mapping
	// drives retargeting without relying on name heuristics).
	names := []string{
		"Pelvis", "Back", "Torso", "Cervical", "Cranium",
		"ArmL_U", "ArmL_L", "WristL",
		"ArmR_U", "ArmR_L", "WristR",
		"LegL_U", "LegL_L", "AnkleL",
		"LegR_U", "LegR_L", "AnkleR",
	}
	nodes := []map[string]any{
		{"name": prefix + names[0], "translation": []float32{0, 1.0, 0}, "children": []int{1, 11, 14}},
		{"name": prefix + names[1], "translation": []float32{0, 0.2, 0}, "children": []int{2}},
		{"name": prefix + names[2], "translation": []float32{0, 0.25, 0}, "children": []int{3, 5, 8}},
		{"name": prefix + names[3], "translation": []float32{0, 0.15, 0}, "children": []int{4}},
		{"name": prefix + names[4], "translation": []float32{0, 0.15, 0}},
		{"name": prefix + names[5], "translation": []float32{0.2, 0, 0}, "children": []int{6}},
		{"name": prefix + names[6], "translation": []float32{0.3, 0, 0}, "children": []int{7}},
		{"name": prefix + names[7], "translation": []float32{0.25, 0, 0}},
		{"name": prefix + names[8], "translation": []float32{-0.2, 0, 0}, "children": []int{9}},
		{"name": prefix + names[9], "translation": []float32{-0.3, 0, 0}, "children": []int{10}},
		{"name": prefix + names[10], "translation": []float32{-0.25, 0, 0}},
		{"name": prefix + names[11], "translation": []float32{0.1, -0.1, 0}, "children": []int{12}},
		{"name": prefix + names[12], "translation": []float32{0, -0.45, 0}, "children": []int{13}},
		{"name": prefix + names[13], "translation": []float32{0, -0.45, 0}},
		{"name": prefix + names[14], "translation": []float32{-0.1, -0.1, 0}, "children": []int{15}},
		{"name": prefix + names[15], "translation": []float32{0, -0.45, 0}, "children": []int{16}},
		{"name": prefix + names[16], "translation": []float32{0, -0.45, 0}},
	}
	humanBones := map[string]any{
		"hips":          map[string]any{"node": 0},
		"spine":         map[string]any{"node": 1},
		"chest":         map[string]any{"node": 2},
		"neck":          map[string]any{"node": 3},
		"head":          map[string]any{"node": 4},
		"leftUpperArm":  map[string]any{"node": 5},
		"leftLowerArm":  map[string]any{"node": 6},
		"leftHand":      map[string]any{"node": 7},
		"rightUpperArm": map[string]any{"node": 8},
		"rightLowerArm": map[string]any{"node": 9},
		"rightHand":     map[string]any{"node": 10},
		"leftUpperLeg":  map[string]any{"node": 11},
		"leftLowerLeg":  map[string]any{"node": 12},
		"leftFoot":      map[string]any{"node": 13},
		"rightUpperLeg": map[string]any{"node": 14},
		"rightLowerLeg": map[string]any{"node": 15},
		"rightFoot":     map[string]any{"node": 16},
	}
	raw, err := json.Marshal(map[string]any{
		"asset":  map[string]any{"version": "2.0"},
		"nodes":  nodes,
		"scenes": []map[string]any{{"nodes": []int{0}}},
		"scene":  0,
		"extensions": map[string]any{
			gltf.ExtVRMCVRM: map[string]any{
				"specVersion": "1.0",
				"meta": map[string]any{
					"name":       "Humanoid_" + prefix,
					"authors":    []string{"Test"},
					"licenseUrl": "https://vrm.dev/licenses/1.0/",
				},
				"humanoid": map[string]any{"humanBones": humanBones},
			},
		},
	})
	if err != nil {
		t.Fatalf("json.Marshal: %v", err)
	}
	doc, err := gltf.Load(raw, nil)
	if err != nil {
		t.Fatalf("gltf.Load: %v", err)
	}
	return doc
}

func TestBoneMapFromVRMAndRetarget(t *testing.T) {
	srcDoc := makeVRMHumanoidDoc(t, "src_")
	dstDoc := makeVRMHumanoidDoc(t, "dst_")

	srcMap, err := anim3d.BoneMapFromVRM(srcDoc)
	if err != nil {
		t.Fatalf("BoneMapFromVRM(src): %v", err)
	}
	dstMap, err := anim3d.BoneMapFromVRM(dstDoc)
	if err != nil {
		t.Fatalf("BoneMapFromVRM(dst): %v", err)
	}
	if srcMap.Profile != anim3d.ProfileHumanoid || len(srcMap.Bones) != 17 {
		t.Fatalf("srcMap = (profile %q, bones %d), want humanoid with 17 bones", srcMap.Profile, len(srcMap.Bones))
	}

	srcRig, err := anim3d.NewRig(srcDoc, 0)
	if err != nil {
		t.Fatalf("NewRig(src): %v", err)
	}
	dstRig, err := anim3d.NewRig(dstDoc, 0)
	if err != nil {
		t.Fatalf("NewRig(dst): %v", err)
	}

	// Build a clip rotating src LeftUpperArm (node 5) by 90 degrees around Z.
	q90 := math3d.QuatFromAxisAngle(math3d.Vec3{Z: 1}, math.Pi/2)
	srcClip := &anim3d.Clip{
		Name:       "Wave",
		Duration:   time.Second,
		JointCount: srcRig.JointCount(),
		Tracks: []anim3d.JointTrack{
			{
				JointIndex: 5,
				Rotations: []anim3d.QuatKeyframe{
					{Time: 0, Value: math3d.QuatIdentity()},
					{Time: time.Second, Value: q90},
				},
			},
		},
	}

	outClip, report, err := anim3d.RetargetWithReport(srcClip, srcRig, dstRig, &srcMap, &dstMap, anim3d.RetargetOptions{})
	if err != nil {
		t.Fatalf("RetargetWithReport: %v", err)
	}
	if len(report.Roles) != 17 || !report.RootMotion {
		t.Fatalf("unexpected retarget report: %+v", report)
	}
	// Verify destination LeftUpperArm (joint 5) received the 90-degree rotation at t = 1s.
	var found bool
	for _, tr := range outClip.Tracks {
		if tr.JointIndex == 5 {
			found = true
			got := tr.Rotations[len(tr.Rotations)-1].Value
			if !(math.Abs(float64(got.Dot(q90))) >= 0.999) {
				t.Errorf("retargeted LeftUpperArm rot = %v, want ~%v", got, q90)
			}
		}
	}
	if !found {
		t.Fatal("retargeted clip missing LeftUpperArm track")
	}

	if idx, ok := anim3d.VRMHumanBoneNode(srcDoc, "head"); !ok || idx != 4 {
		t.Errorf("VRMHumanBoneNode(head) = (%d, %v), want (4, true)", idx, ok)
	}
}

func TestVRMExpressionStateOverridesAndBinary(t *testing.T) {
	vrm := &gltf.VRM1{
		SpecVersion: gltf.VRMCVRMSpecVersion,
		Expressions: gltf.VRMExpressions{
			Preset: map[string]*gltf.VRMExpression{
				"happy": {
					OverrideBlink:  gltf.VRMExpressionOverrideBlock,
					OverrideLookAt: gltf.VRMExpressionOverrideBlend,
					OverrideMouth:  gltf.VRMExpressionOverrideBlend,
					MorphTargetBinds: []gltf.VRMMorphTargetBind{
						{Node: 2, Index: 0, Weight: 0.8},
					},
					MaterialColorBinds: []gltf.VRMMaterialColorBind{
						{Material: 0, Type: gltf.VRMMaterialColorBase, TargetValue: [4]float32{1, 0.5, 0.5, 1}},
					},
					TextureTransformBinds: []gltf.VRMTextureTransformBind{
						{Material: 0, Scale: [2]float32{0.5, 1}, Offset: [2]float32{0.25, 0}},
					},
				},
				"blink": {
					IsBinary: true,
					MorphTargetBinds: []gltf.VRMMorphTargetBind{
						{Node: 2, Index: 1, Weight: 1.0},
					},
				},
				"aa": {
					MorphTargetBinds: []gltf.VRMMorphTargetBind{
						{Node: 2, Index: 2, Weight: 1.0},
					},
				},
				"lookLeft": {
					MorphTargetBinds: []gltf.VRMMorphTargetBind{
						{Node: 2, Index: 3, Weight: 1.0},
					},
				},
			},
		},
	}

	st := anim3d.NewVRMExpressionState(vrm)

	// Binary threshold check: blink < 0.5 snaps to 0; >= 0.5 snaps to 1.
	st.SetWeight("blink", 0.49)
	res := st.Evaluate(nil)
	if res.Weights["blink"] != 0 {
		t.Errorf("blink(0.49) = %v, want 0 (isBinary)", res.Weights["blink"])
	}
	st.SetWeight("blink", 0.5)
	res = st.Evaluate(nil)
	if res.Weights["blink"] != 1 {
		t.Errorf("blink(0.5) = %v, want 1 (isBinary)", res.Weights["blink"])
	}

	// Activate happy at 0.4:
	// - overrideBlink: block -> blink drops to 0
	// - overrideMouth: blend -> aa (1.0) scaled by (1 - 0.4) = 0.6
	// - overrideLookAt: blend -> lookLeft (1.0) scaled by (1 - 0.4) = 0.6, LookAtOverrideScale = 0.6
	st.SetWeight("happy", 0.4)
	st.SetWeight("aa", 1.0)
	res = st.Evaluate(map[string]float32{"lookLeft": 1.0})

	if res.Weights["blink"] != 0 {
		t.Errorf("blink under happy block = %v, want 0", res.Weights["blink"])
	}
	if !math3d.ApproxEqual(res.Weights["aa"], 0.6, 1e-5) {
		t.Errorf("aa under happy blend = %v, want 0.6", res.Weights["aa"])
	}
	if !math3d.ApproxEqual(res.Weights["lookLeft"], 0.6, 1e-5) {
		t.Errorf("lookLeft under happy blend = %v, want 0.6", res.Weights["lookLeft"])
	}
	if !math3d.ApproxEqual(res.LookAtOverrideScale, 0.6, 1e-5) {
		t.Errorf("LookAtOverrideScale = %v, want 0.6", res.LookAtOverrideScale)
	}
	// Morph weights: node 2 index 0 = 0.8*0.4 = 0.32, index 2 = 0.6, index 3 = 0.6 (index 1 omitted since blink=0).
	if len(res.MorphWeights) != 3 {
		t.Fatalf("len(MorphWeights) = %d, want 3: %+v", len(res.MorphWeights), res.MorphWeights)
	}
	if !math3d.ApproxEqual(res.MorphWeights[0].Weight, 0.32, 1e-5) ||
		!math3d.ApproxEqual(res.MorphWeights[1].Weight, 0.6, 1e-5) ||
		!math3d.ApproxEqual(res.MorphWeights[2].Weight, 0.6, 1e-5) {
		t.Errorf("unexpected MorphWeights: %+v", res.MorphWeights)
	}
	if len(res.MaterialColorBinds) != 1 || !math3d.ApproxEqual(res.MaterialColorBinds[0].Weight, 0.4, 1e-5) {
		t.Errorf("unexpected MaterialColorBinds: %+v", res.MaterialColorBinds)
	}
	if len(res.TextureTransformBinds) != 1 || !math3d.ApproxEqual(res.TextureTransformBinds[0].Weight, 0.4, 1e-5) {
		t.Errorf("unexpected TextureTransformBinds: %+v", res.TextureTransformBinds)
	}

	st.Reset()
	res = st.Evaluate(nil)
	if len(res.MorphWeights) != 0 || res.LookAtOverrideScale != 1 {
		t.Errorf("after Reset: %+v", res)
	}
}

func TestVRMLookAtEvaluatorBoneAndExpressionModes(t *testing.T) {
	headWorld := math3d.Translate(math3d.Vec3{X: 0, Y: 1.5, Z: 0})

	// Bone mode with asymmetric inner/outer/up/down range curves.
	boneCfg := &gltf.VRMLookAt{
		OffsetFromHeadBone:      [3]float32{0, 0.1, 0},
		Type:                    gltf.VRMLookAtBone,
		RangeMapHorizontalInner: gltf.VRMLookAtRangeMap{InputMaxValue: 90, OutputScale: 8},
		RangeMapHorizontalOuter: gltf.VRMLookAtRangeMap{InputMaxValue: 90, OutputScale: 16},
		RangeMapVerticalDown:    gltf.VRMLookAtRangeMap{InputMaxValue: 90, OutputScale: 10},
		RangeMapVerticalUp:      gltf.VRMLookAtRangeMap{InputMaxValue: 90, OutputScale: 20},
	}
	boneEval := anim3d.NewVRMLookAtEvaluator(boneCfg)

	// Target 45 degrees to avatar's left (+X, +Z) and level with eyes (Y = 1.6):
	// Left eye moves outward -> 45/90 * 16 = +8 deg.
	// Right eye moves inward -> 45/90 * 8  = +4 deg.
	res := boneEval.Evaluate(headWorld, math3d.Vec3{X: 1, Y: 1.6, Z: 1}, 1.0)
	if !math3d.ApproxEqual(res.YawDeg, 45, 1e-3) || !math3d.ApproxEqual(res.PitchDeg, 0, 1e-3) {
		t.Fatalf("raw angles = (yaw %v, pitch %v), want (45, 0)", res.YawDeg, res.PitchDeg)
	}
	if !math3d.ApproxEqual(res.LeftEyeYawDeg, 8, 1e-3) || !math3d.ApproxEqual(res.RightEyeYawDeg, 4, 1e-3) {
		t.Errorf("eye yaws = (L %v, R %v), want (8, 4)", res.LeftEyeYawDeg, res.RightEyeYawDeg)
	}
	// Verify LeftEyeRot rotates +Z toward +X (left).
	fwdL := res.LeftEyeRot.RotateVec3(math3d.Vec3{Z: 1})
	if !(fwdL.X > 0.1 && fwdL.Z > 0.9) {
		t.Errorf("LeftEyeRot(+Z) = %v, want positive X and Z", fwdL)
	}

	// Target 45 degrees UP (+Y, +Z) with overrideScale 0.5:
	// Pitch = 45/90 * 20 * 0.5 = +5 deg, rotating +Z toward +Y.
	resUp := boneEval.Evaluate(headWorld, math3d.Vec3{X: 0, Y: 2.6, Z: 1}, 0.5)
	if !math3d.ApproxEqual(resUp.LeftEyePitchDeg, 5, 1e-3) || !math3d.ApproxEqual(resUp.RightEyePitchDeg, 5, 1e-3) {
		t.Errorf("up pitch = (L %v, R %v), want 5", resUp.LeftEyePitchDeg, resUp.RightEyePitchDeg)
	}
	fwdUp := resUp.LeftEyeRot.RotateVec3(math3d.Vec3{Z: 1})
	if !(fwdUp.Y > 0.05 && fwdUp.Z > 0.9) {
		t.Errorf("LeftEyeRot up(+Z) = %v, want positive Y and Z", fwdUp)
	}

	// Expression mode: target right (-X) and down (-Y).
	exprCfg := &gltf.VRMLookAt{
		OffsetFromHeadBone:      [3]float32{0, 0.1, 0},
		Type:                    gltf.VRMLookAtExpression,
		RangeMapHorizontalInner: gltf.VRMLookAtRangeMap{InputMaxValue: 90, OutputScale: 1},
		RangeMapHorizontalOuter: gltf.VRMLookAtRangeMap{InputMaxValue: 90, OutputScale: 1},
		RangeMapVerticalDown:    gltf.VRMLookAtRangeMap{InputMaxValue: 90, OutputScale: 1},
		RangeMapVerticalUp:      gltf.VRMLookAtRangeMap{InputMaxValue: 90, OutputScale: 1},
	}
	exprEval := anim3d.NewVRMLookAtEvaluator(exprCfg)
	resExpr := exprEval.Evaluate(headWorld, math3d.Vec3{X: -1, Y: 1.6 - float32(math.Sqrt2), Z: 1}, 1.0)
	if !math3d.ApproxEqual(resExpr.ExpressionWeights["lookRight"], 0.5, 1e-3) ||
		resExpr.ExpressionWeights["lookLeft"] != 0 ||
		!math3d.ApproxEqual(resExpr.ExpressionWeights["lookDown"], 0.5, 1e-3) ||
		resExpr.ExpressionWeights["lookUp"] != 0 {
		t.Errorf("expression lookAt weights = %+v, want lookRight=0.5, lookDown=0.5", resExpr.ExpressionWeights)
	}
}

func TestVRMExpressionBinaryBlendProceduralAndMorphClamp(t *testing.T) {
	vrm := &gltf.VRM1{
		SpecVersion: gltf.VRMCVRMSpecVersion,
		Expressions: gltf.VRMExpressions{
			Preset: map[string]*gltf.VRMExpression{
				"happy": {
					OverrideBlink: gltf.VRMExpressionOverrideBlend,
					MorphTargetBinds: []gltf.VRMMorphTargetBind{
						{Node: 0, Index: 0, Weight: 0.8},
					},
				},
				"surprised": {
					MorphTargetBinds: []gltf.VRMMorphTargetBind{
						{Node: 0, Index: 0, Weight: 0.7},
					},
				},
				"blink": {
					IsBinary:      true,
					OverrideMouth: gltf.VRMExpressionOverrideBlock, // procedural expressions must NOT override mouth!
					MorphTargetBinds: []gltf.VRMMorphTargetBind{
						{Node: 0, Index: 1, Weight: 1.0},
					},
					MaterialColorBinds: []gltf.VRMMaterialColorBind{
						{Material: 0, Type: gltf.VRMMaterialColorBase, TargetValue: [4]float32{0.5, 0.5, 0.5, 1}},
					},
				},
				"aa": {
					OverrideBlink: gltf.VRMExpressionOverrideBlock, // procedural expressions must NOT override blink!
					MorphTargetBinds: []gltf.VRMMorphTargetBind{
						{Node: 0, Index: 2, Weight: 1.0},
					},
				},
			},
		},
	}

	state := anim3d.NewVRMExpressionState(vrm)

	// 1. Binary blink under blend override: happy=0.6 -> blinkMul=0.4 -> 1.0*0.4=0.4 < 0.5 -> re-quantized to 0!
	state.SetWeight("happy", 0.6)
	state.SetWeight("blink", 1.0)
	state.SetWeight("aa", 0.7)
	resLow := state.Evaluate(nil)
	if resLow.Weights["blink"] != 0 {
		t.Errorf("binary blink under 0.6 blend = %v, want 0", resLow.Weights["blink"])
	}
	if len(resLow.MaterialColorBinds) != 0 {
		t.Errorf("binary blink at 0 emitted materialColorBinds = %+v, want empty", resLow.MaterialColorBinds)
	}
	// Procedural blink must not block mouth (aa).
	if !math3d.ApproxEqual(resLow.Weights["aa"], 0.7, 1e-5) {
		t.Errorf("aa weight = %v, want 0.7 (procedural blink must not override mouth)", resLow.Weights["aa"])
	}

	// 2. Binary blink under blend override: happy=0.4 -> blinkMul=0.6 -> 1.0*0.6=0.6 >= 0.5 -> re-quantized to 1!
	// Also procedural aa (with OverrideBlink: block) must NOT block blink!
	state.SetWeight("happy", 0.4)
	state.SetWeight("surprised", 1.0)
	resHigh := state.Evaluate(nil)
	if resHigh.Weights["blink"] != 1 {
		t.Errorf("binary blink under 0.4 blend = %v, want 1", resHigh.Weights["blink"])
	}
	if len(resHigh.MaterialColorBinds) != 1 || resHigh.MaterialColorBinds[0].Weight != 1 {
		t.Errorf("binary blink materialColorBind = %+v, want weight 1", resHigh.MaterialColorBinds)
	}
	// Morph index 0: happy(0.4*0.8=0.32) + surprised(1.0*0.7=0.7) = 1.02 -> clamped to 1.0!
	var m0, m1 float32
	for _, mw := range resHigh.MorphWeights {
		if mw.Index == 0 {
			m0 = mw.Weight
		}
		if mw.Index == 1 {
			m1 = mw.Weight
		}
	}
	if m0 != 1.0 {
		t.Errorf("clamped morph[0] = %v, want 1.0", m0)
	}
	if m1 != 1.0 {
		t.Errorf("binary morph[1] = %v, want 1.0", m1)
	}
}

func TestVRMLookAtEdgeCases(t *testing.T) {
	headWorld := math3d.Translate(math3d.Vec3{Y: 1.5})
	nan := float32(math.NaN())

	// 1. InputMaxValue == 0 or negative or NaN must return 0 (no step to OutputScale, no NaN).
	zeroCfg := &gltf.VRMLookAt{
		Type:                    gltf.VRMLookAtBone,
		RangeMapHorizontalInner: gltf.VRMLookAtRangeMap{InputMaxValue: 0, OutputScale: 15},
		RangeMapHorizontalOuter: gltf.VRMLookAtRangeMap{InputMaxValue: -10, OutputScale: 15},
		RangeMapVerticalUp:      gltf.VRMLookAtRangeMap{InputMaxValue: nan, OutputScale: 15},
		RangeMapVerticalDown:    gltf.VRMLookAtRangeMap{InputMaxValue: 90, OutputScale: nan},
	}
	evZero := anim3d.NewVRMLookAtEvaluator(zeroCfg)
	resZero := evZero.Evaluate(headWorld, math3d.Vec3{X: 1, Y: 2.5, Z: 1}, 1.0)
	if resZero.LeftEyeYawDeg != 0 || resZero.RightEyeYawDeg != 0 || resZero.LeftEyePitchDeg != 0 || resZero.RightEyePitchDeg != 0 {
		t.Errorf("degenerate range maps produced non-zero angles: %+v", resZero)
	}
	resZeroDown := evZero.Evaluate(headWorld, math3d.Vec3{X: -1, Y: 0.5, Z: 1}, 1.0)
	if resZeroDown.LeftEyePitchDeg != 0 || math.IsNaN(float64(resZeroDown.LeftEyePitchDeg)) {
		t.Errorf("NaN OutputScale produced pitch=%v, want 0", resZeroDown.LeftEyePitchDeg)
	}

	// 2. Zero-distance target & NaN target return identity.
	validCfg := &gltf.VRMLookAt{
		OffsetFromHeadBone:      [3]float32{0, 0.1, 0},
		Type:                    gltf.VRMLookAtBone,
		RangeMapHorizontalInner: gltf.VRMLookAtRangeMap{InputMaxValue: 90, OutputScale: 8},
		RangeMapHorizontalOuter: gltf.VRMLookAtRangeMap{InputMaxValue: 90, OutputScale: 16},
		RangeMapVerticalDown:    gltf.VRMLookAtRangeMap{InputMaxValue: 90, OutputScale: 10},
		RangeMapVerticalUp:      gltf.VRMLookAtRangeMap{InputMaxValue: 90, OutputScale: 20},
	}
	ev := anim3d.NewVRMLookAtEvaluator(validCfg)
	resDist0 := ev.Evaluate(headWorld, math3d.Vec3{X: 0, Y: 1.6, Z: 0}, 1.0)
	if resDist0.LeftEyeRot != math3d.QuatIdentity() || resDist0.RightEyeRot != math3d.QuatIdentity() {
		t.Errorf("zero-distance target gave non-identity rot: %+v", resDist0)
	}
	resNaN := ev.Evaluate(headWorld, math3d.Vec3{X: nan, Y: 1.6, Z: 1}, 1.0)
	if resNaN.LeftEyeRot != math3d.QuatIdentity() {
		t.Errorf("NaN target gave non-identity rot: %+v", resNaN.LeftEyeRot)
	}

	// 3. Behind-head (-Z) target clamps cleanly to full horizontal OutputScale.
	resBehind := ev.Evaluate(headWorld, math3d.Vec3{X: 0.1, Y: 1.6, Z: -5}, 1.0)
	if !math3d.ApproxEqual(resBehind.LeftEyeYawDeg, 16, 1e-3) || !math3d.ApproxEqual(resBehind.RightEyeYawDeg, 8, 1e-3) {
		t.Errorf("behind-head target eye yaws = (L %v, R %v), want clamped (16, 8)", resBehind.LeftEyeYawDeg, resBehind.RightEyeYawDeg)
	}
}

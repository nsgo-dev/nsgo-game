package anim3d

import (
	"errors"
	"fmt"
	"maps"
	"math"
	"slices"

	"github.com/nsgo-dev/nsgo-game/pkg/gltf"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
)

// vrmHumanoidToRole maps VRM 1.0 camelCase humanoid bone names onto anim3d's
// built-in ProfileHumanoid role names.
var vrmHumanoidToRole = []struct {
	vrmName string
	role    string
}{
	{"hips", "Hips"},
	{"spine", "Spine"},
	{"chest", "Chest"},
	{"neck", "Neck"},
	{"head", "Head"},
	{"leftUpperArm", "LeftUpperArm"},
	{"leftLowerArm", "LeftLowerArm"},
	{"leftHand", "LeftHand"},
	{"rightUpperArm", "RightUpperArm"},
	{"rightLowerArm", "RightLowerArm"},
	{"rightHand", "RightHand"},
	{"leftUpperLeg", "LeftUpperLeg"},
	{"leftLowerLeg", "LeftLowerLeg"},
	{"leftFoot", "LeftFoot"},
	{"rightUpperLeg", "RightUpperLeg"},
	{"rightLowerLeg", "RightLowerLeg"},
	{"rightFoot", "RightFoot"},
}

// BoneMapFromVRM constructs a validated ProfileHumanoid BoneMap directly from
// doc's VRMC_vrm humanoid bone table so VRM 1.0 avatars plug directly into
// Retarget and RetargetWithReport.
//
// If the VRM omits "chest" but defines "upperChest", "upperChest" is mapped to
// the "Chest" role. It returns an error when doc is nil, has no VRMC_vrm
// extension, defines no humanoid bones, or maps a required role to an unnamed
// or out-of-range node.
func BoneMapFromVRM(doc *gltf.Document) (BoneMap, error) {
	if doc == nil {
		return BoneMap{}, ErrNilDocument
	}
	if doc.VRM == nil {
		return BoneMap{}, errors.New("anim3d: document has no VRMC_vrm extension")
	}
	hb := doc.VRM.Humanoid.HumanBones
	if len(hb) == 0 {
		return BoneMap{}, errors.New("anim3d: VRMC_vrm humanoid defines no humanBones")
	}

	bones := make(map[string]string, len(vrmHumanoidToRole))
	for _, entry := range vrmHumanoidToRole {
		b, ok := hb[entry.vrmName]
		if !ok && entry.vrmName == "chest" {
			b, ok = hb["upperChest"]
		}
		if !ok {
			continue
		}
		if b.Node < 0 || b.Node >= len(doc.Nodes) {
			return BoneMap{}, fmt.Errorf("anim3d: VRM bone %q references out-of-range node %d", entry.vrmName, b.Node)
		}
		name := doc.Nodes[b.Node].Name
		if name == "" {
			return BoneMap{}, fmt.Errorf("anim3d: VRM bone %q references unnamed node %d", entry.vrmName, b.Node)
		}
		bones[entry.role] = name
	}
	if len(bones) == 0 {
		return BoneMap{}, errors.New("anim3d: VRMC_vrm humanoid defines no standard humanoid roles")
	}

	m := BoneMap{
		Type:    "boneMap",
		Version: 1,
		Profile: ProfileHumanoid,
		Bones:   bones,
	}
	if err := m.Validate(); err != nil {
		return BoneMap{}, err
	}
	return m, nil
}

// VRMHumanBoneNode returns the glTF node index assigned to the VRM 1.0
// humanoid boneName (such as "head", "leftEye", "rightEye", or "leftIndexProximal"),
// or (-1, false) when doc has no VRMC_vrm extension or does not map boneName.
func VRMHumanBoneNode(doc *gltf.Document, boneName string) (int, bool) {
	if doc == nil || doc.VRM == nil {
		return -1, false
	}
	b, ok := doc.VRM.Humanoid.HumanBones[boneName]
	if !ok || b.Node < 0 || b.Node >= len(doc.Nodes) {
		return -1, false
	}
	return b.Node, true
}

// VRMEvaluatedMorphWeight is the accumulated effective morph target weight for
// a single (Node, Index) target after expression evaluation.
type VRMEvaluatedMorphWeight struct {
	Node   int
	Index  int
	Weight float32
}

// VRMEvaluatedMaterialColorBind is an active material color bind paired with
// its final evaluated expression weight in [0, 1].
type VRMEvaluatedMaterialColorBind struct {
	Material    int
	Type        gltf.VRMMaterialColorType
	TargetValue [4]float32
	Weight      float32
}

// VRMEvaluatedTextureTransformBind is an active texture transform bind paired
// with its final evaluated expression weight in [0, 1].
type VRMEvaluatedTextureTransformBind struct {
	Material int
	Scale    [2]float32
	Offset   [2]float32
	Weight   float32
}

// VRMExpressionResult holds the output of evaluating VRM 1.0 expressions,
// including binary quantization and blink/lookAt/mouth override rules.
type VRMExpressionResult struct {
	// Weights holds the final effective weight in [0, 1] for each defined expression.
	Weights map[string]float32
	// LookAtOverrideScale is the multiplier in [0, 1] resulting from overrideLookAt
	// ("block" -> 0, "blend" -> max(0, 1 - sum)), applicable to both bone and expression lookAt.
	LookAtOverrideScale float32
	// MorphWeights holds the deterministic, sorted list of accumulated morph target weights.
	MorphWeights []VRMEvaluatedMorphWeight
	// MaterialColorBinds holds all active material color binds with positive effective weights.
	MaterialColorBinds []VRMEvaluatedMaterialColorBind
	// TextureTransformBinds holds all active texture transform binds with positive effective weights.
	TextureTransformBinds []VRMEvaluatedTextureTransformBind
}

// VRMExpressionState tracks requested VRM 1.0 expression weights and evaluates
// binary quantization, overrideBlink/overrideLookAt/overrideMouth rules, and
// morph/material/UV binds in pure headless Go.
type VRMExpressionState struct {
	vrm     *gltf.VRM1
	weights map[string]float32
}

// NewVRMExpressionState constructs a VRMExpressionState for vrm. A nil vrm is
// accepted and evaluates to an empty result with LookAtOverrideScale 1.
func NewVRMExpressionState(vrm *gltf.VRM1) *VRMExpressionState {
	return &VRMExpressionState{
		vrm:     vrm,
		weights: make(map[string]float32),
	}
}

// SetWeight sets the requested weight for preset or custom expression name,
// clamped to [0, 1]. Non-finite values are ignored.
func (s *VRMExpressionState) SetWeight(name string, weight float32) {
	if s == nil || name == "" || !isFiniteFloat32(weight) {
		return
	}
	s.weights[name] = clamp01F32(weight)
}

// Weight returns the raw requested weight for name (before IsBinary and overrides).
func (s *VRMExpressionState) Weight(name string) float32 {
	if s == nil {
		return 0
	}
	return s.weights[name]
}

// Reset clears all requested expression weights to zero.
func (s *VRMExpressionState) Reset() {
	if s == nil {
		return
	}
	clear(s.weights)
}

func isVRMBlinkExpression(name string) bool {
	return name == "blink" || name == "blinkLeft" || name == "blinkRight"
}

func isVRMLookAtExpression(name string) bool {
	return name == "lookUp" || name == "lookDown" || name == "lookLeft" || name == "lookRight"
}

func isVRMMouthExpression(name string) bool {
	return name == "aa" || name == "ih" || name == "ou" || name == "ee" || name == "oh"
}

func isVRMProceduralExpression(name string) bool {
	return isVRMBlinkExpression(name) || isVRMLookAtExpression(name) || isVRMMouthExpression(name)
}

// Evaluate computes final expression weights, override multipliers, and
// morph/material/UV binds. Optional lookAtWeights (for lookUp/lookDown/lookLeft/lookRight
// in expression lookAt mode) are added to any manually set weights before binary
// quantization and clamping to [0, 1].
func (s *VRMExpressionState) Evaluate(lookAtWeights map[string]float32) VRMExpressionResult {
	res := VRMExpressionResult{
		Weights:             make(map[string]float32),
		LookAtOverrideScale: 1,
	}
	if s == nil || s.vrm == nil {
		return res
	}

	type namedExpr struct {
		name string
		expr *gltf.VRMExpression
	}
	all := make([]namedExpr, 0, len(s.vrm.Expressions.Preset)+len(s.vrm.Expressions.Custom))
	seen := make(map[string]bool, len(s.vrm.Expressions.Preset)+len(s.vrm.Expressions.Custom))
	for _, name := range slices.Sorted(maps.Keys(s.vrm.Expressions.Preset)) {
		if e := s.vrm.Expressions.Preset[name]; e != nil {
			all = append(all, namedExpr{name: name, expr: e})
			seen[name] = true
		}
	}
	for _, name := range slices.Sorted(maps.Keys(s.vrm.Expressions.Custom)) {
		if seen[name] {
			continue
		}
		if e := s.vrm.Expressions.Custom[name]; e != nil {
			all = append(all, namedExpr{name: name, expr: e})
			seen[name] = true
		}
	}

	// Pass 1: Clamp requested weights, apply IsBinary, and accumulate override rules.
	rawWeights := make([]float32, len(all))
	var (
		blinkBlocked, lookAtBlocked, mouthBlocked    bool
		blinkBlendSum, lookAtBlendSum, mouthBlendSum float32
	)
	for i, item := range all {
		w := s.weights[item.name]
		if lookAtWeights != nil {
			if lw, ok := lookAtWeights[item.name]; ok && isFiniteFloat32(lw) {
				w += lw
			}
		}
		w = clamp01F32(w)
		if item.expr.IsBinary {
			if w >= 0.5 {
				w = 1
			} else {
				w = 0
			}
		}
		rawWeights[i] = w
		if w <= 0 || isVRMProceduralExpression(item.name) {
			continue
		}
		switch item.expr.OverrideBlink {
		case gltf.VRMExpressionOverrideBlock:
			blinkBlocked = true
		case gltf.VRMExpressionOverrideBlend:
			blinkBlendSum += w
		}
		switch item.expr.OverrideLookAt {
		case gltf.VRMExpressionOverrideBlock:
			lookAtBlocked = true
		case gltf.VRMExpressionOverrideBlend:
			lookAtBlendSum += w
		}
		switch item.expr.OverrideMouth {
		case gltf.VRMExpressionOverrideBlock:
			mouthBlocked = true
		case gltf.VRMExpressionOverrideBlend:
			mouthBlendSum += w
		}
	}

	overrideMul := func(blocked bool, blendSum float32) float32 {
		if blocked {
			return 0
		}
		return max(0, 1-blendSum)
	}
	blinkMul := overrideMul(blinkBlocked, blinkBlendSum)
	lookAtMul := overrideMul(lookAtBlocked, lookAtBlendSum)
	mouthMul := overrideMul(mouthBlocked, mouthBlendSum)
	res.LookAtOverrideScale = lookAtMul

	// Pass 2: Apply category override multipliers and accumulate binds.
	type morphKey struct{ node, index int }
	morphAccum := make(map[morphKey]float32)

	for i, item := range all {
		w := rawWeights[i]
		if isVRMBlinkExpression(item.name) {
			w *= blinkMul
		}
		if isVRMLookAtExpression(item.name) {
			w *= lookAtMul
		}
		if isVRMMouthExpression(item.name) {
			w *= mouthMul
		}
		if item.expr.IsBinary {
			if w >= 0.5 {
				w = 1
			} else {
				w = 0
			}
		}
		res.Weights[item.name] = w
		if w <= 0 {
			continue
		}
		for _, mb := range item.expr.MorphTargetBinds {
			k := morphKey{node: mb.Node, index: mb.Index}
			morphAccum[k] += mb.Weight * w
		}
		for _, cb := range item.expr.MaterialColorBinds {
			res.MaterialColorBinds = append(res.MaterialColorBinds, VRMEvaluatedMaterialColorBind{
				Material:    cb.Material,
				Type:        cb.Type,
				TargetValue: cb.TargetValue,
				Weight:      w,
			})
		}
		for _, tb := range item.expr.TextureTransformBinds {
			res.TextureTransformBinds = append(res.TextureTransformBinds, VRMEvaluatedTextureTransformBind{
				Material: tb.Material,
				Scale:    tb.Scale,
				Offset:   tb.Offset,
				Weight:   w,
			})
		}
	}

	if len(morphAccum) > 0 {
		res.MorphWeights = make([]VRMEvaluatedMorphWeight, 0, len(morphAccum))
		for k, w := range morphAccum {
			res.MorphWeights = append(res.MorphWeights, VRMEvaluatedMorphWeight{
				Node:   k.node,
				Index:  k.index,
				Weight: clamp01F32(w),
			})
		}
		slices.SortFunc(res.MorphWeights, func(a, b VRMEvaluatedMorphWeight) int {
			if a.Node != b.Node {
				if a.Node < b.Node {
					return -1
				}
				return 1
			}
			if a.Index < b.Index {
				return -1
			}
			if a.Index > b.Index {
				return 1
			}
			return 0
		})
	}

	return res
}

// VRMLookAtResult holds the evaluated gaze angles, eye bone delta rotations
// (for bone lookAt mode), and look expression weights (for expression lookAt mode).
type VRMLookAtResult struct {
	YawDeg            float32
	PitchDeg          float32
	LeftEyeYawDeg     float32
	LeftEyePitchDeg   float32
	RightEyeYawDeg    float32
	RightEyePitchDeg  float32
	LeftEyeRot        math3d.Quat
	RightEyeRot       math3d.Quat
	ExpressionWeights map[string]float32
}

// VRMLookAtEvaluator evaluates VRM 1.0 eye gaze tracking from a head world
// transform and a 3D world-space target position using asymmetric horizontal
// inner/outer and vertical up/down range curves.
type VRMLookAtEvaluator struct {
	cfg *gltf.VRMLookAt
}

// NewVRMLookAtEvaluator creates an evaluator for cfg. A nil cfg evaluates to
// neutral gaze with identity eye rotations.
func NewVRMLookAtEvaluator(cfg *gltf.VRMLookAt) *VRMLookAtEvaluator {
	return &VRMLookAtEvaluator{cfg: cfg}
}

// Evaluate computes eye gaze relative to headWorld (plus OffsetFromHeadBone)
// looking toward targetWorld, scaled by overrideScale in [0, 1] (typically
// VRMExpressionResult.LookAtOverrideScale).
//
// In VRM 1.0 coordinates (+Z forward, +Y up, +X avatar left), positive yaw turns
// left and positive pitch tilts up. In bone mode, LeftEyeRot and RightEyeRot
// are head-space delta quaternions to left-multiply onto each eye's rest local
// rotation (delta.Mul(rest).Norm()). In expression mode, ExpressionWeights maps
// "lookLeft", "lookRight", "lookUp", and "lookDown" to weights in [0, 1].
func (e *VRMLookAtEvaluator) Evaluate(headWorld math3d.Mat4, targetWorld math3d.Vec3, overrideScale float32) VRMLookAtResult {
	res := VRMLookAtResult{
		LeftEyeRot:  math3d.QuatIdentity(),
		RightEyeRot: math3d.QuatIdentity(),
	}
	if e == nil || e.cfg == nil || !targetWorld.IsFinite() || !isMat4Finite(headWorld) {
		return res
	}
	scale := clamp01F32(overrideScale)
	if headWorld == (math3d.Mat4{}) {
		headWorld = math3d.Mat4Identity()
	}

	offset := math3d.Vec3{
		X: e.cfg.OffsetFromHeadBone[0],
		Y: e.cfg.OffsetFromHeadBone[1],
		Z: e.cfg.OffsetFromHeadBone[2],
	}
	origin := headWorld.TransformPoint(offset)
	worldDir := targetWorld.Sub(origin)
	if !worldDir.IsFinite() || worldDir.LenSq() < 1e-12 {
		return res
	}

	_, headRot, _, ok := headWorld.Decompose()
	if !ok || !isQuatFinite(headRot) || headRot.LenSq() < 1e-12 {
		headRot = math3d.QuatIdentity()
	} else {
		headRot = headRot.Norm()
	}
	localDir := headRot.Inverse().RotateVec3(worldDir)
	if !localDir.IsFinite() || localDir.LenSq() < 1e-12 {
		return res
	}

	// VRM 1.0 forward is +Z, up is +Y, avatar left is +X.
	yawDeg := float32(math.Atan2(float64(localDir.X), float64(localDir.Z)) * 180.0 / math.Pi)
	xz := math.Hypot(float64(localDir.X), float64(localDir.Z))
	pitchDeg := float32(math.Atan2(float64(localDir.Y), xz) * 180.0 / math.Pi)
	res.YawDeg = yawDeg
	res.PitchDeg = pitchDeg

	if e.cfg.Type == gltf.VRMLookAtExpression {
		var lookLeft, lookRight, lookUp, lookDown float32
		if yawDeg > 0 {
			lookLeft = clamp01F32(evalLookAtRange(yawDeg, e.cfg.RangeMapHorizontalOuter))
		} else if yawDeg < 0 {
			lookRight = clamp01F32(evalLookAtRange(-yawDeg, e.cfg.RangeMapHorizontalOuter))
		}
		if pitchDeg > 0 {
			lookUp = clamp01F32(evalLookAtRange(pitchDeg, e.cfg.RangeMapVerticalUp))
		} else if pitchDeg < 0 {
			lookDown = clamp01F32(evalLookAtRange(-pitchDeg, e.cfg.RangeMapVerticalDown))
		}
		res.ExpressionWeights = map[string]float32{
			"lookLeft":  lookLeft * scale,
			"lookRight": lookRight * scale,
			"lookUp":    lookUp * scale,
			"lookDown":  lookDown * scale,
		}
		return res
	}

	// Bone mode: asymmetric inner/outer horizontal range maps per eye.
	var leftYaw, rightYaw, pitchOut float32
	if yawDeg > 0 {
		// Looking left (+X): left eye moves outward, right eye moves inward.
		leftYaw = evalLookAtRange(yawDeg, e.cfg.RangeMapHorizontalOuter)
		rightYaw = evalLookAtRange(yawDeg, e.cfg.RangeMapHorizontalInner)
	} else if yawDeg < 0 {
		// Looking right (-X): left eye moves inward, right eye moves outward.
		leftYaw = -evalLookAtRange(-yawDeg, e.cfg.RangeMapHorizontalInner)
		rightYaw = -evalLookAtRange(-yawDeg, e.cfg.RangeMapHorizontalOuter)
	}
	if pitchDeg > 0 {
		pitchOut = evalLookAtRange(pitchDeg, e.cfg.RangeMapVerticalUp)
	} else if pitchDeg < 0 {
		pitchOut = -evalLookAtRange(-pitchDeg, e.cfg.RangeMapVerticalDown)
	}

	res.LeftEyeYawDeg = leftYaw * scale
	res.LeftEyePitchDeg = pitchOut * scale
	res.RightEyeYawDeg = rightYaw * scale
	res.RightEyePitchDeg = pitchOut * scale
	res.LeftEyeRot = lookAtEulerQuat(res.LeftEyeYawDeg, res.LeftEyePitchDeg)
	res.RightEyeRot = lookAtEulerQuat(res.RightEyeYawDeg, res.RightEyePitchDeg)
	return res
}

func evalLookAtRange(inputDeg float32, rm gltf.VRMLookAtRangeMap) float32 {
	if inputDeg <= 0 || !isFiniteFloat32(inputDeg) || !isFiniteFloat32(rm.InputMaxValue) || !isFiniteFloat32(rm.OutputScale) || rm.InputMaxValue <= 0 {
		return 0
	}
	t := min(inputDeg, rm.InputMaxValue) / rm.InputMaxValue
	return t * rm.OutputScale
}

func lookAtEulerQuat(yawDeg, pitchDeg float32) math3d.Quat {
	yawRad := math3d.DegToRad(yawDeg)
	pitchRad := math3d.DegToRad(pitchDeg)
	qYaw := math3d.QuatFromAxisAngle(math3d.Vec3{Y: 1}, yawRad)
	qPitch := math3d.QuatFromAxisAngle(math3d.Vec3{X: 1}, -pitchRad)
	return qYaw.Mul(qPitch).Norm()
}

func clamp01F32(v float32) float32 {
	if !isFiniteFloat32(v) || v <= 0 {
		return 0
	}
	if v >= 1 {
		return 1
	}
	return v
}

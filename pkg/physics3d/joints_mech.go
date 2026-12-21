package physics3d

import (
	"errors"
	"fmt"
	"math"
	"slices"

	"github.com/nsgo-dev/nsgo-game/internal/detmath"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
)

func isDynamicJointBody(b *Body) bool {
	return b != nil && !b.Static && !b.Kinematic
}

func validateFiniteVec3(name string, v Vec3) error {
	if !isFiniteVec(v) {
		return fmt.Errorf("physics3d: %s must be finite", name)
	}
	return nil
}

func validateNonZeroAxis(name string, v Vec3) error {
	if !isFiniteVec(v) {
		return fmt.Errorf("physics3d: %s must be finite", name)
	}
	if v.LenSq() <= 1e-12 {
		return fmt.Errorf("physics3d: %s must be non-zero", name)
	}
	return nil
}

func validateBreakThresholds(breakForce, breakTorque float32) error {
	if !isFinite32(breakForce) || breakForce < 0 {
		return fmt.Errorf("physics3d: BreakForce must be finite and non-negative, got %v", breakForce)
	}
	if !isFinite32(breakTorque) || breakTorque < 0 {
		return fmt.Errorf("physics3d: BreakTorque must be finite and non-negative, got %v", breakTorque)
	}
	return nil
}

func validateLimitSettings(restitution, stiffness, damping float32) error {
	if !isFinite32(restitution) || restitution < 0 || restitution > 1 {
		return fmt.Errorf("physics3d: LimitRestitution must be in [0, 1], got %v", restitution)
	}
	if !isFinite32(stiffness) || stiffness < 0 {
		return fmt.Errorf("physics3d: LimitStiffness must be finite and non-negative, got %v", stiffness)
	}
	if !isFinite32(damping) || damping < 0 {
		return fmt.Errorf("physics3d: LimitDamping must be finite and non-negative, got %v", damping)
	}
	return nil
}

func rawAxisAngleWorld(rot Quat, localAxis, localPerp, refWorldPerp Vec3) float32 {
	worldAxis := rot.RotateVec(localAxis).Norm()
	if worldAxis.LenSq() == 0 {
		return 0
	}
	refProj := refWorldPerp.Sub(worldAxis.Scale(refWorldPerp.Dot(worldAxis)))
	if refProj.LenSq() <= 1e-10 {
		return 0
	}
	refProj = refProj.Norm()
	curProj := rot.RotateVec(localPerp)
	curProj = curProj.Sub(worldAxis.Scale(curProj.Dot(worldAxis)))
	if curProj.LenSq() <= 1e-10 {
		return 0
	}
	curProj = curProj.Norm()
	sinA := worldAxis.Dot(refProj.Cross(curProj))
	cosA := refProj.Dot(curProj)
	return float32(detmath.Atan2(float64(sinA), float64(cosA)))
}

// GearJoint couples the angular rotation of BodyA around LocalAxisA with BodyB
// around LocalAxisB by Ratio: angleA + Ratio * angleB = 0 (and correspondingly
// omegaA + Ratio * omegaB = 0). A positive Ratio models externally meshing gears
// turning in opposite directions; a negative Ratio models an internal gear or
// belt drive turning in the same direction.
type GearJoint struct {
	BodyA, BodyB     *Body
	LocalAxisA       Vec3    // shaft rotation axis in A's local space
	LocalAxisB       Vec3    // shaft rotation axis in B's local space
	Ratio            float32 // coupling ratio (non-zero; angleA + Ratio*angleB = 0)
	BreakForce       float32 // max reaction force in N before breaking (<= 0 disables)
	BreakTorque      float32 // max reaction torque in N*m before breaking (<= 0 disables)
	CollideConnected bool

	jointReaction
	refInitialized bool
	refPerpA       Vec3
	refWorldPerpA  Vec3
	refPerpB       Vec3
	refWorldPerpB  Vec3
	angleA         float32
	angleB         float32
}

// NewGearJoint creates a validated GearJoint coupling BodyA around localAxisA
// and BodyB around localAxisB with the given non-zero coupling ratio.
func NewGearJoint(a, b *Body, localAxisA, localAxisB Vec3, ratio float32) (*GearJoint, error) {
	j := &GearJoint{
		BodyA:      a,
		BodyB:      b,
		LocalAxisA: localAxisA,
		LocalAxisB: localAxisB,
		Ratio:      ratio,
	}
	if err := j.Validate(); err != nil {
		return nil, err
	}
	j.LocalAxisA = j.LocalAxisA.Norm()
	j.LocalAxisB = j.LocalAxisB.Norm()
	j.initReference()
	return j, nil
}

// Validate checks that j connects two distinct bodies (at least one dynamic)
// with finite, non-zero axes, a finite non-zero Ratio, and valid thresholds.
func (j *GearJoint) Validate() error {
	if j == nil {
		return errors.New("physics3d: nil GearJoint")
	}
	if j.BodyA == nil || j.BodyB == nil {
		return errors.New("physics3d: GearJoint requires both BodyA and BodyB")
	}
	if j.BodyA == j.BodyB {
		return errors.New("physics3d: GearJoint BodyA and BodyB must be distinct")
	}
	if !isDynamicJointBody(j.BodyA) && !isDynamicJointBody(j.BodyB) {
		return errors.New("physics3d: GearJoint requires at least one dynamic body")
	}
	if err := validateNonZeroAxis("LocalAxisA", j.LocalAxisA); err != nil {
		return err
	}
	if err := validateNonZeroAxis("LocalAxisB", j.LocalAxisB); err != nil {
		return err
	}
	if !isFinite32(j.Ratio) || abs32(j.Ratio) <= 1e-8 {
		return fmt.Errorf("physics3d: GearJoint Ratio must be finite and non-zero, got %v", j.Ratio)
	}
	return validateBreakThresholds(j.BreakForce, j.BreakTorque)
}

func (j *GearJoint) collideConnected() bool { return j.CollideConnected }

func (j *GearJoint) checkBreak() (JointBreakEvent, bool) {
	return j.evalBreak(j, j.BreakForce, j.BreakTorque)
}

// Bodies returns the connected bodies.
func (j *GearJoint) Bodies() (*Body, *Body) { return j.BodyA, j.BodyB }

func (j *GearJoint) validRuntime() bool {
	return j != nil && j.BodyA != nil && j.BodyB != nil && j.BodyA != j.BodyB &&
		isFiniteVec(j.LocalAxisA) && j.LocalAxisA.LenSq() > 1e-12 &&
		isFiniteVec(j.LocalAxisB) && j.LocalAxisB.LenSq() > 1e-12 &&
		isFinite32(j.Ratio) && abs32(j.Ratio) > 1e-8
}

func (j *GearJoint) initReference() {
	if j.refInitialized || !j.validRuntime() {
		return
	}
	axA := j.LocalAxisA.Norm()
	axB := j.LocalAxisB.Norm()
	_, rotA, _, _, _, _ := bodyKinematics(j.BodyA)
	_, rotB, _, _, _, _ := bodyKinematics(j.BodyB)
	perpA, _ := orthonormalBasis(axA)
	perpB, _ := orthonormalBasis(axB)
	j.refPerpA = perpA
	j.refWorldPerpA = rotA.RotateVec(perpA).Norm()
	j.refPerpB = perpB
	j.refWorldPerpB = rotB.RotateVec(perpB).Norm()
	j.angleA = 0
	j.angleB = 0
	j.refInitialized = true
}

// AngleA returns the current unwrapped rotation angle of BodyA around LocalAxisA in radians.
func (j *GearJoint) AngleA() float32 {
	if !j.validRuntime() {
		return 0
	}
	j.initReference()
	_, rotA, _, _, _, _ := bodyKinematics(j.BodyA)
	raw := rawAxisAngleWorld(rotA, j.LocalAxisA.Norm(), j.refPerpA, j.refWorldPerpA)
	return j.angleA + wrapPi(raw-j.angleA)
}

// AngleB returns the current unwrapped rotation angle of BodyB around LocalAxisB in radians.
func (j *GearJoint) AngleB() float32 {
	if !j.validRuntime() {
		return 0
	}
	j.initReference()
	_, rotB, _, _, _, _ := bodyKinematics(j.BodyB)
	raw := rawAxisAngleWorld(rotB, j.LocalAxisB.Norm(), j.refPerpB, j.refWorldPerpB)
	return j.angleB + wrapPi(raw-j.angleB)
}

// PhaseError returns the kinematic phase error angleA + Ratio * angleB in radians.
func (j *GearJoint) PhaseError() float32 {
	if !j.validRuntime() {
		return 0
	}
	return float32(j.AngleA()) + float32(j.Ratio*j.AngleB())
}

// Prepare resets per-step reaction accumulators and updates unwrapped gear angles.
func (j *GearJoint) Prepare(dt float32) {
	j.resetStepReaction(dt)
	if !j.validRuntime() {
		return
	}
	j.initReference()
	j.angleA = j.AngleA()
	j.angleB = j.AngleB()
}

// SolveVelocity solves the gear angular velocity coupling omegaA + Ratio*omegaB = 0.
func (j *GearJoint) SolveVelocity(dt float32) {
	_ = dt
	if !j.validRuntime() {
		return
	}
	_, rotA, _, angA, _, invTA := bodyKinematics(j.BodyA)
	_, rotB, _, angB, _, invTB := bodyKinematics(j.BodyB)
	if invTA.IsZero() && invTB.IsZero() {
		return
	}
	a1 := rotA.RotateVec(j.LocalAxisA.Norm())
	a2 := rotB.RotateVec(j.LocalAxisB.Norm())
	r := j.Ratio
	invA := invTA.QuadForm(a1)
	invB := invTB.QuadForm(a2)
	rSq := float32(r * r)
	k := invA + float32(rSq*invB)
	if !isFinite32(k) || k <= 1e-12 {
		return
	}
	cDot := angA.Dot(a1) + float32(r*angB.Dot(a2))
	if !isFinite32(cDot) {
		return
	}
	dLambda := -cDot / k
	if !isFinite32(dLambda) || dLambda == 0 {
		return
	}
	impA := a1.Scale(dLambda)
	impB := a2.Scale(float32(r * dLambda))
	if !invTA.IsZero() {
		j.BodyA.AngVel = j.BodyA.AngVel.Add(invTA.MulVec(impA))
	}
	if !invTB.IsZero() {
		j.BodyB.AngVel = j.BodyB.AngVel.Add(invTB.MulVec(impB))
	}
	j.addAngularImpulse(impB)
}

// SolvePosition corrects angular phase drift angleA + Ratio*angleB = 0.
func (j *GearJoint) SolvePosition(dt float32) {
	_ = dt
	if !j.validRuntime() {
		return
	}
	j.initReference()
	_, rotA, _, _, _, invTA := bodyKinematics(j.BodyA)
	_, rotB, _, _, _, invTB := bodyKinematics(j.BodyB)
	if invTA.IsZero() && invTB.IsZero() {
		return
	}
	c := float32(j.AngleA()) + float32(j.Ratio*j.AngleB())
	if !isFinite32(c) || abs32(c) <= 1e-5 {
		return
	}
	a1 := rotA.RotateVec(j.LocalAxisA.Norm())
	a2 := rotB.RotateVec(j.LocalAxisB.Norm())
	r := j.Ratio
	invA := invTA.QuadForm(a1)
	invB := invTB.QuadForm(a2)
	rSq := float32(r * r)
	k := invA + float32(rSq*invB)
	if !isFinite32(k) || k <= 1e-12 {
		return
	}
	dLambda := -c * 0.8 / k
	if !isFinite32(dLambda) {
		return
	}
	if !invTA.IsZero() {
		applyBodyPositionCorrection(j.BodyA, Vec3{}, invTA.MulVec(a1.Scale(dLambda)))
	}
	if !invTB.IsZero() {
		applyBodyPositionCorrection(j.BodyB, Vec3{}, invTB.MulVec(a2.Scale(float32(r*dLambda))))
	}
}

// RackAndPinionJoint couples the rotation of pinion BodyA around LocalAxisA to
// the linear translation of rack BodyB along LocalAxisB by Ratio (meters per
// radian, i.e., effective pinion pitch radius): translationB = Ratio * angleA.
type RackAndPinionJoint struct {
	BodyA, BodyB     *Body   // BodyA = rotating pinion, BodyB = translating rack
	LocalAxisA       Vec3    // pinion rotation axis in A's local space
	LocalAxisB       Vec3    // rack slide axis in B's local space
	Ratio            float32 // meters of rack travel per radian of pinion rotation (non-zero)
	BreakForce       float32 // max reaction force in N before breaking (<= 0 disables)
	BreakTorque      float32 // max reaction torque in N*m before breaking (<= 0 disables)
	CollideConnected bool

	jointReaction
	refInitialized bool
	refPerpA       Vec3
	refWorldPerpA  Vec3
	refPosB        Vec3
	angleA         float32
}

// NewRackAndPinionJoint creates a validated RackAndPinionJoint coupling pinion
// rotation around pinionAxis to rack translation along rackAxis by ratio (m/rad).
func NewRackAndPinionJoint(pinion, rack *Body, pinionAxis, rackAxis Vec3, ratio float32) (*RackAndPinionJoint, error) {
	j := &RackAndPinionJoint{
		BodyA:      pinion,
		BodyB:      rack,
		LocalAxisA: pinionAxis,
		LocalAxisB: rackAxis,
		Ratio:      ratio,
	}
	if err := j.Validate(); err != nil {
		return nil, err
	}
	j.LocalAxisA = j.LocalAxisA.Norm()
	j.LocalAxisB = j.LocalAxisB.Norm()
	j.initReference()
	return j, nil
}

// Validate checks that j connects two distinct bodies (at least one dynamic)
// with finite, non-zero axes, a finite non-zero Ratio, and valid thresholds.
func (j *RackAndPinionJoint) Validate() error {
	if j == nil {
		return errors.New("physics3d: nil RackAndPinionJoint")
	}
	if j.BodyA == nil || j.BodyB == nil {
		return errors.New("physics3d: RackAndPinionJoint requires both BodyA (pinion) and BodyB (rack)")
	}
	if j.BodyA == j.BodyB {
		return errors.New("physics3d: RackAndPinionJoint BodyA and BodyB must be distinct")
	}
	if !isDynamicJointBody(j.BodyA) && !isDynamicJointBody(j.BodyB) {
		return errors.New("physics3d: RackAndPinionJoint requires at least one dynamic body")
	}
	if err := validateNonZeroAxis("LocalAxisA", j.LocalAxisA); err != nil {
		return err
	}
	if err := validateNonZeroAxis("LocalAxisB", j.LocalAxisB); err != nil {
		return err
	}
	if !isFinite32(j.Ratio) || abs32(j.Ratio) <= 1e-8 {
		return fmt.Errorf("physics3d: RackAndPinionJoint Ratio must be finite and non-zero, got %v", j.Ratio)
	}
	return validateBreakThresholds(j.BreakForce, j.BreakTorque)
}

func (j *RackAndPinionJoint) collideConnected() bool { return j.CollideConnected }

func (j *RackAndPinionJoint) checkBreak() (JointBreakEvent, bool) {
	return j.evalBreak(j, j.BreakForce, j.BreakTorque)
}

// Bodies returns the connected bodies (pinion, rack).
func (j *RackAndPinionJoint) Bodies() (*Body, *Body) { return j.BodyA, j.BodyB }

func (j *RackAndPinionJoint) validRuntime() bool {
	return j != nil && j.BodyA != nil && j.BodyB != nil && j.BodyA != j.BodyB &&
		isFiniteVec(j.LocalAxisA) && j.LocalAxisA.LenSq() > 1e-12 &&
		isFiniteVec(j.LocalAxisB) && j.LocalAxisB.LenSq() > 1e-12 &&
		isFinite32(j.Ratio) && abs32(j.Ratio) > 1e-8
}

func (j *RackAndPinionJoint) initReference() {
	if j.refInitialized || !j.validRuntime() {
		return
	}
	axA := j.LocalAxisA.Norm()
	_, rotA, _, _, _, _ := bodyKinematics(j.BodyA)
	posB, _, _, _, _, _ := bodyKinematics(j.BodyB)
	perpA, _ := orthonormalBasis(axA)
	j.refPerpA = perpA
	j.refWorldPerpA = rotA.RotateVec(perpA).Norm()
	j.refPosB = posB
	j.angleA = 0
	j.refInitialized = true
}

// PinionAngle returns the current unwrapped pinion angle in radians.
func (j *RackAndPinionJoint) PinionAngle() float32 {
	if !j.validRuntime() {
		return 0
	}
	j.initReference()
	_, rotA, _, _, _, _ := bodyKinematics(j.BodyA)
	raw := rawAxisAngleWorld(rotA, j.LocalAxisA.Norm(), j.refPerpA, j.refWorldPerpA)
	return j.angleA + wrapPi(raw-j.angleA)
}

// RackTranslation returns the current signed translation of the rack along LocalAxisB in meters.
func (j *RackAndPinionJoint) RackTranslation() float32 {
	if !j.validRuntime() {
		return 0
	}
	j.initReference()
	posB, rotB, _, _, _, _ := bodyKinematics(j.BodyB)
	slide := rotB.RotateVec(j.LocalAxisB.Norm())
	return posB.Sub(j.refPosB).Dot(slide)
}

// PhaseError returns the kinematic error RackTranslation() - Ratio * PinionAngle() in meters.
func (j *RackAndPinionJoint) PhaseError() float32 {
	if !j.validRuntime() {
		return 0
	}
	return j.RackTranslation() - float32(j.Ratio*j.PinionAngle())
}

// Prepare resets per-step reaction accumulators and updates unwrapped pinion angle.
func (j *RackAndPinionJoint) Prepare(dt float32) {
	j.resetStepReaction(dt)
	if !j.validRuntime() {
		return
	}
	j.initReference()
	j.angleA = j.PinionAngle()
}

// SolveVelocity solves the kinematic coupling vB.slide - Ratio*(omegaA.pinion) = 0.
func (j *RackAndPinionJoint) SolveVelocity(dt float32) {
	_ = dt
	if !j.validRuntime() {
		return
	}
	_, rotA, _, angA, _, invTA := bodyKinematics(j.BodyA)
	_, rotB, velB, _, invMB, _ := bodyKinematics(j.BodyB)
	if invMB == 0 && invTA.IsZero() {
		return
	}
	a := rotA.RotateVec(j.LocalAxisA.Norm())
	s := rotB.RotateVec(j.LocalAxisB.Norm())
	r := j.Ratio
	invA := invTA.QuadForm(a)
	invLinB := activeLinearInvMassAlong(j.BodyB, s)
	rSq := float32(r * r)
	k := invLinB + float32(rSq*invA)
	if !isFinite32(k) || k <= 1e-12 {
		return
	}
	cDot := velB.Dot(s) - float32(r*angA.Dot(a))
	if !isFinite32(cDot) {
		return
	}
	dLambda := -cDot / k
	if !isFinite32(dLambda) || dLambda == 0 {
		return
	}
	impLinB := s.Scale(dLambda)
	impAngA := a.Scale(-float32(r * dLambda))
	if invMB > 0 {
		j.BodyB.Vel = j.BodyB.Vel.Add(maskLinearVec(impLinB, j.BodyB.AllowedDOFs).Scale(invMB))
	}
	if !invTA.IsZero() {
		j.BodyA.AngVel = j.BodyA.AngVel.Add(invTA.MulVec(impAngA))
	}
	j.addLinearImpulse(impLinB)
	j.addAngularImpulse(impAngA.Neg())
}

// SolvePosition corrects kinematic drift RackTranslation - Ratio*PinionAngle = 0.
func (j *RackAndPinionJoint) SolvePosition(dt float32) {
	_ = dt
	if !j.validRuntime() {
		return
	}
	j.initReference()
	_, rotA, _, _, _, invTA := bodyKinematics(j.BodyA)
	_, rotB, _, _, invMB, _ := bodyKinematics(j.BodyB)
	if invMB == 0 && invTA.IsZero() {
		return
	}
	c := j.RackTranslation() - float32(j.Ratio*j.PinionAngle())
	if !isFinite32(c) || abs32(c) <= 1e-5 {
		return
	}
	a := rotA.RotateVec(j.LocalAxisA.Norm())
	s := rotB.RotateVec(j.LocalAxisB.Norm())
	r := j.Ratio
	invA := invTA.QuadForm(a)
	invLinB := activeLinearInvMassAlong(j.BodyB, s)
	rSq := float32(r * r)
	k := invLinB + float32(rSq*invA)
	if !isFinite32(k) || k <= 1e-12 {
		return
	}
	dLambda := -c * 0.8 / k
	if !isFinite32(dLambda) {
		return
	}
	if invMB > 0 {
		applyBodyPositionCorrection(j.BodyB, s.Scale(float32(dLambda*invMB)), Vec3{})
	}
	if !invTA.IsZero() {
		applyBodyPositionCorrection(j.BodyA, Vec3{}, invTA.MulVec(a.Scale(-float32(r*dLambda))))
	}
}

// PulleyJoint connects BodyA and BodyB by a rope passing over two fixed world
// pulley anchors WorldAnchorA and WorldAnchorB, constraining the weighted rope
// length lengthA + Ratio * lengthB within [MinLength, MaxLength] with optional
// soft or bouncy limits.
type PulleyJoint struct {
	BodyA, BodyB     *Body
	LocalAnchorA     Vec3    // rope attachment point in A's local space
	LocalAnchorB     Vec3    // rope attachment point in B's local space
	WorldAnchorA     Vec3    // fixed world-space position of pulley sheave A
	WorldAnchorB     Vec3    // fixed world-space position of pulley sheave B
	Ratio            float32 // mechanical advantage ratio (> 0; lengthA + Ratio*lengthB)
	MinLength        float32 // minimum weighted rope length (>= 0)
	MaxLength        float32 // maximum weighted rope length (>= MinLength, > 0)
	LimitRestitution float32 // limit bounce in [0, 1] (used when LimitStiffness <= 0)
	LimitStiffness   float32 // soft limit spring stiffness in N/m (> 0 enables soft limits)
	LimitDamping     float32 // soft limit damping in N*s/m (>= 0)
	BreakForce       float32 // max reaction force in N before breaking (<= 0 disables)
	BreakTorque      float32 // max reaction torque in N*m before breaking (<= 0 disables)
	CollideConnected bool

	jointReaction
	limitImpulse float32
	limitGamma   float32
	limitBias    float32
	limitState   int // 0 = slack, -1 = min limit, +1 = max limit, 2 = locked
}

// NewPulleyJoint creates a validated PulleyJoint between a and b over two fixed
// world pulley anchors with positive coupling ratio and weighted length bounds
// [minLength, maxLength].
func NewPulleyJoint(a, b *Body, localAnchorA, localAnchorB, worldAnchorA, worldAnchorB Vec3, ratio, minLength, maxLength float32) (*PulleyJoint, error) {
	j := &PulleyJoint{
		BodyA:        a,
		BodyB:        b,
		LocalAnchorA: localAnchorA,
		LocalAnchorB: localAnchorB,
		WorldAnchorA: worldAnchorA,
		WorldAnchorB: worldAnchorB,
		Ratio:        ratio,
		MinLength:    minLength,
		MaxLength:    maxLength,
	}
	if err := j.Validate(); err != nil {
		return nil, err
	}
	return j, nil
}

// Validate checks that j connects two distinct bodies (at least one dynamic)
// with finite anchors, a positive Ratio, valid length bounds, and valid limit/break fields.
func (j *PulleyJoint) Validate() error {
	if j == nil {
		return errors.New("physics3d: nil PulleyJoint")
	}
	if j.BodyA == nil || j.BodyB == nil {
		return errors.New("physics3d: PulleyJoint requires both BodyA and BodyB")
	}
	if j.BodyA == j.BodyB {
		return errors.New("physics3d: PulleyJoint BodyA and BodyB must be distinct")
	}
	if !isDynamicJointBody(j.BodyA) && !isDynamicJointBody(j.BodyB) {
		return errors.New("physics3d: PulleyJoint requires at least one dynamic body")
	}
	for _, vf := range []struct {
		name string
		v    Vec3
	}{
		{"LocalAnchorA", j.LocalAnchorA},
		{"LocalAnchorB", j.LocalAnchorB},
		{"WorldAnchorA", j.WorldAnchorA},
		{"WorldAnchorB", j.WorldAnchorB},
	} {
		if err := validateFiniteVec3(vf.name, vf.v); err != nil {
			return err
		}
	}
	if !isFinite32(j.Ratio) || j.Ratio <= 1e-8 {
		return fmt.Errorf("physics3d: PulleyJoint Ratio must be finite and positive, got %v", j.Ratio)
	}
	if !isFinite32(j.MinLength) || j.MinLength < 0 {
		return fmt.Errorf("physics3d: PulleyJoint MinLength must be finite and non-negative, got %v", j.MinLength)
	}
	if !isFinite32(j.MaxLength) || j.MaxLength <= 0 || j.MaxLength < j.MinLength {
		return fmt.Errorf("physics3d: PulleyJoint MaxLength (%v) must be finite, > 0, and >= MinLength (%v)", j.MaxLength, j.MinLength)
	}
	if err := validateLimitSettings(j.LimitRestitution, j.LimitStiffness, j.LimitDamping); err != nil {
		return err
	}
	return validateBreakThresholds(j.BreakForce, j.BreakTorque)
}

func (j *PulleyJoint) collideConnected() bool { return j.CollideConnected }

func (j *PulleyJoint) checkBreak() (JointBreakEvent, bool) {
	return j.evalBreak(j, j.BreakForce, j.BreakTorque)
}

// Bodies returns the connected bodies.
func (j *PulleyJoint) Bodies() (*Body, *Body) { return j.BodyA, j.BodyB }

func (j *PulleyJoint) validRuntime() bool {
	return j != nil && j.BodyA != nil && j.BodyB != nil && j.BodyA != j.BodyB &&
		isFiniteVec(j.LocalAnchorA) && isFiniteVec(j.LocalAnchorB) &&
		isFiniteVec(j.WorldAnchorA) && isFiniteVec(j.WorldAnchorB) &&
		isFinite32(j.Ratio) && j.Ratio > 1e-8 &&
		isFinite32(j.MinLength) && j.MinLength >= 0 &&
		isFinite32(j.MaxLength) && j.MaxLength > 0 && j.MaxLength >= j.MinLength
}

func (j *PulleyJoint) ropeGeometry() (uA, uB, rA, rB Vec3, lenA, lenB float32) {
	posA, rotA, _, _, _, _ := bodyKinematics(j.BodyA)
	posB, rotB, _, _, _, _ := bodyKinematics(j.BodyB)
	pA := posA.Add(rotA.RotateVec(j.LocalAnchorA))
	pB := posB.Add(rotB.RotateVec(j.LocalAnchorB))
	rA = jointAnchorOffset(j.BodyA, rotA, j.LocalAnchorA)
	rB = jointAnchorOffset(j.BodyB, rotB, j.LocalAnchorB)
	dA := pA.Sub(j.WorldAnchorA)
	dB := pB.Sub(j.WorldAnchorB)
	lenA = dA.Len()
	lenB = dB.Len()
	if lenA > 1e-6 {
		uA = dA.Scale(1 / lenA)
	} else {
		uA = Vec3{Y: -1}
	}
	if lenB > 1e-6 {
		uB = dB.Scale(1 / lenB)
	} else {
		uB = Vec3{Y: -1}
	}
	return uA, uB, rA, rB, lenA, lenB
}

// LengthA returns the current distance between WorldAnchorA and BodyA's world anchor.
func (j *PulleyJoint) LengthA() float32 {
	if !j.validRuntime() {
		return 0
	}
	_, _, _, _, lenA, _ := j.ropeGeometry()
	return lenA
}

// LengthB returns the current distance between WorldAnchorB and BodyB's world anchor.
func (j *PulleyJoint) LengthB() float32 {
	if !j.validRuntime() {
		return 0
	}
	_, _, _, _, _, lenB := j.ropeGeometry()
	return lenB
}

// CurrentLength returns the current weighted rope length LengthA() + Ratio * LengthB().
func (j *PulleyJoint) CurrentLength() float32 {
	if !j.validRuntime() {
		return 0
	}
	_, _, _, _, lenA, lenB := j.ropeGeometry()
	return lenA + float32(j.Ratio*lenB)
}

// Prepare evaluates active pulley length limits and computes soft/bouncy limit parameters.
func (j *PulleyJoint) Prepare(dt float32) {
	j.resetStepReaction(dt)
	j.limitImpulse = 0
	j.limitGamma = 0
	j.limitBias = 0
	j.limitState = 0
	if !j.validRuntime() {
		return
	}
	uA, uB, rA, rB, lenA, lenB := j.ropeGeometry()
	curLen := lenA + float32(j.Ratio*lenB)

	var err float32
	if j.MaxLength <= j.MinLength+1e-6 {
		j.limitState = 2
		err = curLen - j.MinLength
	} else if curLen <= j.MinLength+1e-4 {
		j.limitState = -1
		err = curLen - j.MinLength
	} else if curLen >= j.MaxLength-1e-4 {
		j.limitState = 1
		err = curLen - j.MaxLength
	} else {
		return
	}

	if (hasSoftLimit(j.LimitStiffness) || (isFinite32(j.LimitRestitution) && j.LimitRestitution > 0)) && dt > 0 {
		_, _, velA, angA, _, _ := bodyKinematics(j.BodyA)
		_, _, velB, angB, _, _ := bodyKinematics(j.BodyB)
		vA := velA.Add(angA.Cross(rA)).Dot(uA)
		vB := velB.Add(angB.Cross(rB)).Dot(uB)
		vDot := vA + float32(j.Ratio*vB)
		gamma, bias, wake := prepareLimitDynamics(j.limitState, err, vDot, j.LimitRestitution, j.LimitStiffness, j.LimitDamping, dt)
		j.limitGamma = gamma
		j.limitBias = bias
		if wake {
			wakeIfDynamic(j.BodyA)
			wakeIfDynamic(j.BodyB)
		}
	}
}

// SolveVelocity applies one sequential-impulse velocity iteration along the pulley rope lines.
func (j *PulleyJoint) SolveVelocity(dt float32) {
	_ = dt
	if j.limitState == 0 || !j.validRuntime() {
		return
	}
	_, _, velA, angA, invMA, invTA := bodyKinematics(j.BodyA)
	_, _, velB, angB, invMB, invTB := bodyKinematics(j.BodyB)
	if invMA+invMB == 0 && invTA.IsZero() && invTB.IsZero() {
		return
	}
	uA, uB, rA, rB, _, _ := j.ropeGeometry()
	r := j.Ratio
	rSq := float32(r * r)
	kA := activeLinearInvMassAlong(j.BodyA, uA) + invTA.QuadForm(rA.Cross(uA))
	kB := activeLinearInvMassAlong(j.BodyB, uB) + invTB.QuadForm(rB.Cross(uB))
	k := kA + float32(rSq*kB)
	if !isFinite32(k) || k <= 1e-12 {
		return
	}
	vA := velA.Add(angA.Cross(rA)).Dot(uA)
	vB := velB.Add(angB.Cross(rB)).Dot(uB)
	vDot := vA + float32(r*vB)
	if !isFinite32(vDot) {
		return
	}
	dLambda := solveLimitDelta(vDot, k, j.limitImpulse, j.limitGamma, j.limitBias)
	if !isFinite32(dLambda) {
		return
	}
	newAcc := j.limitImpulse + dLambda
	switch j.limitState {
	case -1:
		if newAcc < 0 {
			newAcc = 0
		}
	case 1:
		if newAcc > 0 {
			newAcc = 0
		}
	}
	applied := newAcc - j.limitImpulse
	j.limitImpulse = newAcc
	if applied != 0 {
		impA := uA.Scale(applied)
		impB := uB.Scale(float32(applied * r))
		applySingleBodyAnchorImpulse(j.BodyA, rA, impA)
		applySingleBodyAnchorImpulse(j.BodyB, rB, impB)
		j.addLinearImpulse(impB)
	}
}

// SolvePosition corrects rope length drift when the pulley limit is rigid (LimitStiffness <= 0).
func (j *PulleyJoint) SolvePosition(dt float32) {
	_ = dt
	if hasSoftLimit(j.LimitStiffness) || !j.validRuntime() {
		return
	}
	_, _, _, _, invMA, invTA := bodyKinematics(j.BodyA)
	_, _, _, _, invMB, invTB := bodyKinematics(j.BodyB)
	if invMA+invMB == 0 && invTA.IsZero() && invTB.IsZero() {
		return
	}
	uA, uB, rA, rB, lenA, lenB := j.ropeGeometry()
	curLen := lenA + float32(j.Ratio*lenB)

	var err float32
	if j.MaxLength <= j.MinLength+1e-6 {
		err = curLen - j.MinLength
	} else if curLen < j.MinLength-1e-5 {
		err = curLen - j.MinLength
	} else if curLen > j.MaxLength+1e-5 {
		err = curLen - j.MaxLength
	} else {
		return
	}
	if abs32(err) <= 1e-5 {
		return
	}
	r := j.Ratio
	rSq := float32(r * r)
	kA := activeLinearInvMassAlong(j.BodyA, uA) + invTA.QuadForm(rA.Cross(uA))
	kB := activeLinearInvMassAlong(j.BodyB, uB) + invTB.QuadForm(rB.Cross(uB))
	k := kA + float32(rSq*kB)
	if !isFinite32(k) || k <= 1e-12 {
		return
	}
	dLambda := -err * 0.8 / k
	if !isFinite32(dLambda) {
		return
	}
	applySingleBodyAnchorPositionCorrection(j.BodyA, rA, uA.Scale(dLambda))
	applySingleBodyAnchorPositionCorrection(j.BodyB, rB, uB.Scale(float32(dLambda*r)))
}

// PathRotationMode selects how PathJoint constrains BodyB's orientation along the path.
type PathRotationMode int

const (
	// PathRotationFree leaves BodyB's rotation unconstrained while its anchor slides on the path.
	PathRotationFree PathRotationMode = iota
	// PathRotationTangent aligns BodyB's LocalForwardB axis with the path's forward tangent
	// while leaving roll around the tangent free.
	PathRotationTangent
	// PathRotationFull locks BodyB's full 3D orientation to the path's continuous
	// Rotation-Minimizing Frame (LocalForwardB -> tangent, LocalUpB -> frame up).
	PathRotationFull
)

// PathJoint constrains BodyB's LocalAnchorB to move along a 3D piecewise-linear
// path (expressed in BodyA's local space, or world space when BodyA is nil),
// with optional tangent or full-RMF orientation locking, tangential velocity
// motor, position spring drive, soft/bouncy arc-length limits, reaction readouts,
// and break thresholds.
type PathJoint struct {
	BodyA, BodyB     *Body // BodyA is the path owner (may be nil for world space); BodyB rides the path
	LocalAnchorA     Vec3  // path origin offset in A's local space
	LocalAnchorB     Vec3  // rider attachment point in B's local space
	Points           []Vec3
	Closed           bool
	RotationMode     PathRotationMode
	LocalForwardB    Vec3 // forward axis in B's local space (defaults to -Z)
	LocalUpB         Vec3 // up axis in B's local space for PathRotationFull (defaults to +Y)
	EnableLimits     bool
	MinDistance      float32 // lower arc-length limit in meters
	MaxDistance      float32 // upper arc-length limit in meters
	LimitRestitution float32 // limit bounce in [0, 1] (used when LimitStiffness <= 0)
	LimitStiffness   float32 // soft limit spring stiffness in N/m (> 0 enables soft limits)
	LimitDamping     float32 // soft limit damping in N*s/m (>= 0)
	MotorTargetVel   float32 // desired tangential speed along the path (m/s)
	MotorMaxForce    float32 // max tangential motor force in N; active when > 0
	DriveTargetPos   float32 // target arc-length distance for spring/position drive (m)
	DriveStiffness   float32 // tangential spring stiffness in N/m (> 0 enables position spring)
	DriveDamping     float32 // tangential damping in N*s/m (>= 0)
	DriveMaxForce    float32 // max drive force in N (<= 0 means unlimited)
	BreakForce       float32 // max reaction force in N before breaking (<= 0 disables)
	BreakTorque      float32 // max reaction torque in N*m before breaking (<= 0 disables)
	CollideConnected bool

	jointReaction
	pathInitialized bool
	segCumLen       []float32
	segTans         []Vec3
	segUps          []Vec3
	totalLen        float32
	twistCorr       float32
	pathParam       float32 // current wrapped arc-length coordinate in [0, totalLen]
	pathDistance    float32 // unwrapped arc-length distance
	motorImpulse    float32
	driveImpulse    float32
	driveGamma      float32
	driveBias       float32
	driveActive     bool
	limitImpulse    float32
	limitGamma      float32
	limitBias       float32
	limitState      int // 0 = none, -1 = below min, +1 = above max, 2 = locked
}

// NewPathJoint creates a validated PathJoint constraining BodyB's localAnchorB
// along the polyline defined by points in BodyA's local space (or world space
// when a is nil).
func NewPathJoint(a, b *Body, localAnchorB Vec3, points []Vec3, closed bool) (*PathJoint, error) {
	j := &PathJoint{
		BodyA:         a,
		BodyB:         b,
		LocalAnchorB:  localAnchorB,
		Points:        slices.Clone(points),
		Closed:        closed,
		LocalForwardB: Vec3{Z: -1},
		LocalUpB:      Vec3{Y: 1},
	}
	if err := j.Validate(); err != nil {
		return nil, err
	}
	j.initPath()
	return j, nil
}

// NewPathJointFromCurve samples curve (such as a *math3d.CurvePath3D,
// *math3d.CatmullRom3D, or *math3d.CubicBezier3D) uniformly by arc length into
// a validated PathJoint. When samples <= 0, 64 segments are used.
func NewPathJointFromCurve(a, b *Body, localAnchorB Vec3, curve math3d.Curve3D, samples int) (*PathJoint, error) {
	if curve == nil {
		return nil, errors.New("physics3d: PathJoint curve must not be nil")
	}
	totalLen := curve.Length()
	if !isFinite32(totalLen) || totalLen <= 1e-6 {
		return nil, fmt.Errorf("physics3d: PathJoint curve must have finite positive length, got %v", totalLen)
	}
	if samples <= 0 {
		samples = 64
	}
	if samples < 2 {
		samples = 2
	}
	closed := curve.Closed()
	nPts := samples + 1
	if closed {
		nPts = samples
	}
	pts := make([]Vec3, nPts)
	invSamples := float64(totalLen) / float64(samples)
	for i := range nPts {
		d := float32(float64(i) * invSamples)
		p := curve.PointAtDistance(d)
		pts[i] = Vec3{X: p.X, Y: p.Y, Z: p.Z}
	}
	return NewPathJoint(a, b, localAnchorB, pts, closed)
}

// Validate checks that j has valid bodies, a finite non-degenerate path, valid
// orientation axes, and finite non-negative limit/motor/drive/break parameters.
func (j *PathJoint) Validate() error {
	if j == nil {
		return errors.New("physics3d: nil PathJoint")
	}
	if j.BodyB == nil {
		return errors.New("physics3d: PathJoint requires non-nil BodyB")
	}
	if j.BodyA == j.BodyB {
		return errors.New("physics3d: PathJoint BodyA and BodyB must be distinct")
	}
	if !isDynamicJointBody(j.BodyA) && !isDynamicJointBody(j.BodyB) {
		return errors.New("physics3d: PathJoint requires at least one dynamic body")
	}
	if err := validateFiniteVec3("LocalAnchorA", j.LocalAnchorA); err != nil {
		return err
	}
	if err := validateFiniteVec3("LocalAnchorB", j.LocalAnchorB); err != nil {
		return err
	}
	if err := validateFiniteVec3("LocalForwardB", j.LocalForwardB); err != nil {
		return err
	}
	if err := validateFiniteVec3("LocalUpB", j.LocalUpB); err != nil {
		return err
	}
	if len(j.Points) < 2 {
		return fmt.Errorf("physics3d: PathJoint requires at least 2 path points, got %d", len(j.Points))
	}
	var total float64
	numSegs := len(j.Points) - 1
	if j.Closed {
		numSegs = len(j.Points)
	}
	for i, p := range j.Points {
		if !isFiniteVec(p) {
			return fmt.Errorf("physics3d: PathJoint Points[%d] must be finite", i)
		}
	}
	for i := range numSegs {
		p0 := j.Points[i]
		p1 := j.Points[(i+1)%len(j.Points)]
		total += float64(p1.Sub(p0).Len())
	}
	if !isFinite32(float32(total)) || total <= 1e-6 {
		return errors.New("physics3d: PathJoint total path length must be positive")
	}
	if j.RotationMode < PathRotationFree || j.RotationMode > PathRotationFull {
		return fmt.Errorf("physics3d: invalid PathRotationMode %d", j.RotationMode)
	}
	if j.RotationMode == PathRotationFull && j.LocalForwardB.LenSq() > 1e-12 && j.LocalUpB.LenSq() > 1e-12 {
		f := j.LocalForwardB.Norm()
		u := j.LocalUpB.Norm()
		if f.Cross(u).LenSq() <= 1e-10 {
			return errors.New("physics3d: PathJoint LocalForwardB and LocalUpB must not be parallel")
		}
	}
	if !isFinite32(j.MinDistance) || !isFinite32(j.MaxDistance) {
		return errors.New("physics3d: PathJoint MinDistance and MaxDistance must be finite")
	}
	if j.EnableLimits && j.MinDistance > j.MaxDistance {
		return fmt.Errorf("physics3d: PathJoint MinDistance (%v) must not exceed MaxDistance (%v)", j.MinDistance, j.MaxDistance)
	}
	if !isFinite32(j.MotorTargetVel) || !isFinite32(j.MotorMaxForce) || j.MotorMaxForce < 0 {
		return errors.New("physics3d: PathJoint motor parameters must be finite with MotorMaxForce >= 0")
	}
	if !isFinite32(j.DriveTargetPos) || !isFinite32(j.DriveStiffness) || j.DriveStiffness < 0 ||
		!isFinite32(j.DriveDamping) || j.DriveDamping < 0 || !isFinite32(j.DriveMaxForce) || j.DriveMaxForce < 0 {
		return errors.New("physics3d: PathJoint drive parameters must be finite and non-negative")
	}
	if err := validateLimitSettings(j.LimitRestitution, j.LimitStiffness, j.LimitDamping); err != nil {
		return err
	}
	return validateBreakThresholds(j.BreakForce, j.BreakTorque)
}

func (j *PathJoint) collideConnected() bool { return j.CollideConnected }

func (j *PathJoint) checkBreak() (JointBreakEvent, bool) {
	return j.evalBreak(j, j.BreakForce, j.BreakTorque)
}

// Bodies returns the connected bodies (path owner A, rider B).
func (j *PathJoint) Bodies() (*Body, *Body) { return j.BodyA, j.BodyB }

func (j *PathJoint) numSegments() int {
	if len(j.Points) < 2 {
		return 0
	}
	if j.Closed {
		return len(j.Points)
	}
	return len(j.Points) - 1
}

func (j *PathJoint) validRuntime() bool {
	return j != nil && j.BodyB != nil && j.BodyA != j.BodyB && len(j.Points) >= 2 &&
		isFiniteVec(j.LocalAnchorA) && isFiniteVec(j.LocalAnchorB)
}

func orthoUp3D(tan, hint Vec3) Vec3 {
	if hint.LenSq() > 1e-12 {
		proj := hint.Sub(tan.Scale(tan.Dot(hint)))
		if proj.LenSq() > 1e-10 {
			return proj.Norm()
		}
	}
	fallback := Vec3{Y: 1}
	if abs32(tan.Dot(fallback)) > 0.9 {
		fallback = Vec3{X: 1}
	}
	proj := fallback.Sub(tan.Scale(tan.Dot(fallback)))
	if proj.LenSq() > 1e-10 {
		return proj.Norm()
	}
	t1, _ := orthonormalBasis(tan)
	return t1
}

// transportUp3D parallel-transports up vector u0 from tangent t0 to tangent t1
// by the shortest rotation between tangents (FMA-free).
func transportUp3D(t0, t1, u0 Vec3) Vec3 {
	q := QuatFromTo(t0, t1)
	u1 := q.RotateVec(u0)
	u1 = u1.Sub(t1.Scale(t1.Dot(u1)))
	if u1.LenSq() <= 1e-10 {
		return orthoUp3D(t1, u0)
	}
	return u1.Norm()
}

func (j *PathJoint) rebuildPathCache() {
	numSegs := j.numSegments()
	if numSegs <= 0 {
		j.totalLen = 0
		j.segCumLen = nil
		j.segTans = nil
		j.segUps = nil
		return
	}
	cum := make([]float32, numSegs+1)
	tans := make([]Vec3, numSegs)
	var acc float64
	var firstTan Vec3
	for i := range numSegs {
		p0 := j.Points[i]
		p1 := j.Points[(i+1)%len(j.Points)]
		d := p1.Sub(p0)
		l := d.Len()
		acc += float64(l)
		cum[i+1] = float32(acc)
		if l > 1e-8 {
			tans[i] = d.Scale(1 / l)
			if firstTan.LenSq() == 0 {
				firstTan = tans[i]
			}
		}
	}
	j.totalLen = float32(acc)
	j.segCumLen = cum
	if j.totalLen <= 1e-6 || firstTan.LenSq() == 0 {
		j.segTans = nil
		j.segUps = nil
		return
	}
	for i := range numSegs {
		if tans[i].LenSq() == 0 {
			if i > 0 {
				tans[i] = tans[i-1]
			} else {
				tans[i] = firstTan
			}
		}
	}
	j.segTans = tans
	ups := make([]Vec3, numSegs+1)
	ups[0] = orthoUp3D(tans[0], Vec3{Y: 1})
	for i := 1; i < numSegs; i++ {
		ups[i] = transportUp3D(tans[i-1], tans[i], ups[i-1])
	}
	ups[numSegs] = ups[numSegs-1]
	j.twistCorr = 0
	if j.Closed {
		uEnd := transportUp3D(tans[numSegs-1], tans[0], ups[numSegs-1])
		r0 := tans[0].Cross(ups[0])
		cosPhi := clamp32(uEnd.Dot(ups[0]), -1, 1)
		sinPhi := uEnd.Dot(r0)
		j.twistCorr = -float32(detmath.Atan2(float64(sinPhi), float64(cosPhi)))
		ups[numSegs] = uEnd
	}
	j.segUps = ups
}

func (j *PathJoint) ensurePathCache() bool {
	if !j.validRuntime() {
		return false
	}
	numSegs := j.numSegments()
	wantLen := numSegs + 1
	if len(j.segCumLen) != wantLen || len(j.segUps) != wantLen || len(j.segTans) != numSegs {
		j.rebuildPathCache()
	}
	return j.totalLen > 1e-6 && len(j.segCumLen) == wantLen && len(j.segUps) == wantLen && len(j.segTans) == numSegs
}

func (j *PathJoint) initPath() {
	if !j.ensurePathCache() {
		return
	}
	if j.pathInitialized {
		return
	}
	closestLocal, tanLocal, s := j.projectAnchorLocal()
	j.pathParam = s
	if j.Closed {
		j.pathDistance = s
	} else {
		j.pathDistance = j.openPathCoord(s, closestLocal, tanLocal)
	}
	j.pathInitialized = true
}

func (j *PathJoint) wrapPathS(s float32) float32 {
	if j.totalLen <= 0 || math.IsNaN(float64(s)) {
		return 0
	}
	if math.IsInf(float64(s), 0) {
		if j.Closed || s < 0 {
			return 0
		}
		return j.totalLen
	}
	if j.Closed {
		w := math.Mod(float64(s), float64(j.totalLen))
		if w < 0 {
			w += float64(j.totalLen)
		}
		res := float32(w)
		if !isFinite32(res) || res >= j.totalLen {
			return 0
		}
		return res
	}
	return clamp32(s, 0, j.totalLen)
}

func wrapLoopDelta(delta, period float32) float32 {
	if period <= 0 {
		return delta
	}
	p := float64(period)
	half := float64(p * 0.5)
	w := math.Mod(float64(delta)+half, p)
	if w < 0 {
		w += p
	}
	return float32(w - half)
}

// evalLocalFrame returns the path position, unit tangent, and RMF up vector at
// arc-length s in A's local space (offset by LocalAnchorA).
func (j *PathJoint) evalLocalFrame(s float32) (pos, tan, up Vec3) {
	if !j.ensurePathCache() {
		return j.LocalAnchorA, Vec3{Z: -1}, Vec3{Y: 1}
	}
	s = j.wrapPathS(s)
	numSegs := j.numSegments()
	// Binary search segment containing s.
	lo, hi := 0, numSegs-1
	for lo < hi {
		mid := int(uint(lo+hi+1) >> 1)
		if j.segCumLen[mid] <= s {
			lo = mid
		} else {
			hi = mid - 1
		}
	}
	s0 := j.segCumLen[lo]
	s1 := j.segCumLen[lo+1]
	segLen := s1 - s0
	p0 := j.Points[lo]
	p1 := j.Points[(lo+1)%len(j.Points)]
	var frac float32
	if segLen > 1e-8 {
		frac = clamp32((s-s0)/segLen, 0, 1)
	}
	tan = j.segTans[lo]
	pos = j.LocalAnchorA.Add(lerpVec3(p0, p1, frac))
	up = j.segUps[lo]
	if j.Closed && j.twistCorr != 0 {
		angle := float32(j.twistCorr * (s / j.totalLen))
		sd, cd := detmath.Sincos(float64(angle))
		right := tan.Cross(up)
		up = up.Scale(float32(cd)).Add(right.Scale(float32(sd))).Norm()
	}
	up = up.Sub(tan.Scale(tan.Dot(up)))
	if up.LenSq() <= 1e-10 {
		up = orthoUp3D(tan, Vec3{Y: 1})
	} else {
		up = up.Norm()
	}
	return pos, tan, up
}

func (j *PathJoint) projectAnchorLocal() (closestLocal, tanLocal Vec3, s float32) {
	if !j.ensurePathCache() {
		return j.LocalAnchorA, Vec3{Z: -1}, 0
	}
	posA, rotA, _, _, _, _ := bodyKinematics(j.BodyA)
	posB, rotB, _, _, _, _ := bodyKinematics(j.BodyB)
	worldB := posB.Add(rotB.RotateVec(j.LocalAnchorB))
	pLocal := rotA.Conjugate().RotateVec(worldB.Sub(posA)).Sub(j.LocalAnchorA)

	numSegs := j.numSegments()
	bestDistSq := float32(math.Inf(1))
	bestSeg := 0
	bestFrac := float32(0)
	bestPt := j.Points[0]
	for i := range numSegs {
		p0 := j.Points[i]
		p1 := j.Points[(i+1)%len(j.Points)]
		ab := p1.Sub(p0)
		abLenSq := ab.LenSq()
		var frac float32
		var cand Vec3
		if abLenSq > 1e-12 {
			frac = clamp32(pLocal.Sub(p0).Dot(ab)/abLenSq, 0, 1)
			cand = lerpVec3(p0, p1, frac)
		} else {
			cand = p0
		}
		dSq := pLocal.Sub(cand).LenSq()
		if dSq < bestDistSq {
			bestDistSq = dSq
			bestSeg = i
			bestFrac = frac
			bestPt = cand
		}
	}
	segLen := j.segCumLen[bestSeg+1] - j.segCumLen[bestSeg]
	s = j.segCumLen[bestSeg] + float32(bestFrac*segLen)
	closestLocal = j.LocalAnchorA.Add(bestPt)
	tanLocal = j.segTans[bestSeg]
	// Blend adjacent segment tangents near a sharp interior vertex so a rider
	// sliding into a corner can transition smoothly onto the next segment.
	const cornerBlend = 1e-3
	if bestFrac >= 1-cornerBlend && (bestSeg+1 < numSegs || j.Closed) {
		nextSeg := (bestSeg + 1) % numSegs
		if nextTan := j.segTans[nextSeg]; nextTan.LenSq() > 0 {
			if blend := tanLocal.Add(nextTan); blend.LenSq() > 1e-10 {
				tanLocal = blend.Norm()
			}
		}
	} else if bestFrac <= cornerBlend && (bestSeg > 0 || j.Closed) {
		prevSeg := (bestSeg - 1 + numSegs) % numSegs
		if prevTan := j.segTans[prevSeg]; prevTan.LenSq() > 0 {
			if blend := tanLocal.Add(prevTan); blend.LenSq() > 1e-10 {
				tanLocal = blend.Norm()
			}
		}
	}
	if tanLocal.LenSq() == 0 {
		_, tanLocal, _ = j.evalLocalFrame(s)
	}
	return closestLocal, tanLocal, s
}

// openPathCoord extends the clamped open-path arc-length coordinate s with the
// signed tangential overshoot past s = 0 or s = totalLen so open-path limits
// (both rigid and soft) pull an overshot rider back onto the endpoints.
func (j *PathJoint) openPathCoord(s float32, closestLocal, tanLocal Vec3) float32 {
	if j.Closed {
		return s
	}
	posA, rotA, _, _, _, _ := bodyKinematics(j.BodyA)
	posB, rotB, _, _, _, _ := bodyKinematics(j.BodyB)
	worldC := posA.Add(rotA.RotateVec(closestLocal))
	worldB := posB.Add(rotB.RotateVec(j.LocalAnchorB))
	worldTan := rotA.RotateVec(tanLocal).Norm()
	if worldTan.LenSq() == 0 {
		return s
	}
	along := worldB.Sub(worldC).Dot(worldTan)
	if !isFinite32(along) {
		return s
	}
	if s <= 1e-6 && along < 0 {
		return along
	}
	if s >= j.totalLen-1e-6 && along > 0 {
		return j.totalLen + along
	}
	return s
}

func (j *PathJoint) localRiderAxes() (forward, up, right Vec3) {
	forward = j.LocalForwardB.Norm()
	if forward.LenSq() == 0 {
		forward = Vec3{Z: -1}
	}
	up = j.LocalUpB.Sub(forward.Scale(j.LocalUpB.Dot(forward))).Norm()
	if up.LenSq() == 0 {
		up = orthoUp3D(forward, Vec3{Y: 1})
	}
	right = forward.Cross(up).Norm()
	return forward, up, right
}

// PathLength returns the total arc length of the path in meters.
func (j *PathJoint) PathLength() float32 {
	if !j.ensurePathCache() {
		return 0
	}
	return j.totalLen
}

// PathPosition returns the current wrapped arc-length coordinate in [0, PathLength()].
func (j *PathJoint) PathPosition() float32 {
	if !j.ensurePathCache() {
		return 0
	}
	j.initPath()
	_, _, s := j.projectAnchorLocal()
	return s
}

// Distance returns the current arc-length distance along the path. For closed
// paths, Distance tracks unwrapped revolutions continuously across the seam.
// For open paths, tangential overshoot past s = 0 or s = PathLength() is
// reflected as values < 0 or > PathLength().
func (j *PathJoint) Distance() float32 {
	if !j.ensurePathCache() {
		return 0
	}
	j.initPath()
	closestLocal, tanLocal, s := j.projectAnchorLocal()
	if j.Closed {
		return j.pathDistance + wrapLoopDelta(s-j.pathParam, j.totalLen)
	}
	return j.openPathCoord(s, closestLocal, tanLocal)
}

// NormalizedPosition returns PathPosition() / PathLength() in [0, 1].
func (j *PathJoint) NormalizedPosition() float32 {
	l := j.PathLength()
	if l <= 0 {
		return 0
	}
	return clamp32(j.PathPosition()/l, 0, 1)
}

// PointAtDistance returns the world-space point on the path at arc-length distance s.
func (j *PathJoint) PointAtDistance(s float32) Vec3 {
	if !j.ensurePathCache() {
		return Vec3{}
	}
	posA, rotA, _, _, _, _ := bodyKinematics(j.BodyA)
	localPos, _, _ := j.evalLocalFrame(s)
	return posA.Add(rotA.RotateVec(localPos))
}

// TangentAtDistance returns the unit world-space forward tangent at arc-length distance s.
func (j *PathJoint) TangentAtDistance(s float32) Vec3 {
	if !j.ensurePathCache() {
		return Vec3{Z: -1}
	}
	_, rotA, _, _, _, _ := bodyKinematics(j.BodyA)
	_, localTan, _ := j.evalLocalFrame(s)
	return rotA.RotateVec(localTan).Norm()
}

func (j *PathJoint) effectiveLimits() (active bool, lo, hi float32) {
	if !j.Closed {
		lo, hi = 0, j.totalLen
		if j.EnableLimits && j.MinDistance <= j.MaxDistance {
			lo = clamp32(j.MinDistance, 0, j.totalLen)
			hi = clamp32(j.MaxDistance, lo, j.totalLen)
		}
		return true, lo, hi
	}
	if j.EnableLimits && j.MinDistance <= j.MaxDistance {
		return true, j.MinDistance, j.MaxDistance
	}
	return false, 0, 0
}

// Prepare projects BodyB onto the path, wakes driven bodies, and caches motor, drive, and limit parameters.
func (j *PathJoint) Prepare(dt float32) {
	j.resetStepReaction(dt)
	j.motorImpulse = 0
	j.driveImpulse = 0
	j.driveGamma = 0
	j.driveBias = 0
	j.driveActive = false
	j.limitImpulse = 0
	j.limitGamma = 0
	j.limitBias = 0
	j.limitState = 0

	if !j.ensurePathCache() {
		return
	}
	j.initPath()

	closestLocal, tanLocal, s := j.projectAnchorLocal()
	if j.Closed {
		j.pathDistance += wrapLoopDelta(s-j.pathParam, j.totalLen)
	} else {
		j.pathDistance = j.openPathCoord(s, closestLocal, tanLocal)
	}
	j.pathParam = s

	if isFinite32(j.MotorMaxForce) && j.MotorMaxForce > 0 && isFinite32(j.MotorTargetVel) && abs32(j.MotorTargetVel) > 1e-6 {
		wakeIfDynamic(j.BodyA)
		wakeIfDynamic(j.BodyB)
	}

	if ((isFinite32(j.DriveStiffness) && j.DriveStiffness > 0) || (isFinite32(j.DriveDamping) && j.DriveDamping > 0)) && isFinite32(j.DriveTargetPos) && dt > 0 {
		var err float32
		if j.Closed && !j.EnableLimits {
			err = wrapLoopDelta(j.pathParam-j.wrapPathS(j.DriveTargetPos), j.totalLen)
		} else {
			err = j.pathDistance - j.DriveTargetPos
		}
		if gamma, bias, ok := softSpringParams(j.DriveStiffness, j.DriveDamping, err, dt); ok {
			j.driveGamma = gamma
			j.driveBias = bias
			j.driveActive = true
			if j.DriveStiffness > 0 && abs32(err) > 1e-4 {
				wakeIfDynamic(j.BodyA)
				wakeIfDynamic(j.BodyB)
			}
		}
	}

	if hasLim, lo, hi := j.effectiveLimits(); hasLim {
		coord := j.pathDistance
		var err float32
		if hi <= lo+1e-6 {
			j.limitState = 2
			err = coord - lo
		} else if coord <= lo+1e-4 {
			j.limitState = -1
			err = coord - lo
		} else if coord >= hi-1e-4 {
			j.limitState = 1
			err = coord - hi
		}
		if j.limitState != 0 && (hasSoftLimit(j.LimitStiffness) || (isFinite32(j.LimitRestitution) && j.LimitRestitution > 0)) && dt > 0 {
			posA, rotA, velA, angA, _, _ := bodyKinematics(j.BodyA)
			_, rotB, velB, angB, _, _ := bodyKinematics(j.BodyB)
			worldTan := rotA.RotateVec(tanLocal).Norm()
			worldC := posA.Add(rotA.RotateVec(closestLocal))
			var rA Vec3
			if j.BodyA != nil {
				rA = worldC.Sub(j.BodyA.WorldCenterOfMass())
			}
			rB := jointAnchorOffset(j.BodyB, rotB, j.LocalAnchorB)
			vTan := velB.Add(angB.Cross(rB)).Sub(velA.Add(angA.Cross(rA))).Dot(worldTan)
			gamma, bias, wake := prepareLimitDynamics(j.limitState, err, vTan, j.LimitRestitution, j.LimitStiffness, j.LimitDamping, dt)
			j.limitGamma = gamma
			j.limitBias = bias
			if wake {
				wakeIfDynamic(j.BodyA)
				wakeIfDynamic(j.BodyB)
			}
		}
	}
}

func (j *PathJoint) pathWorldFrame(s float32, rotA Quat) (worldTan, worldUp Vec3, qPathWorld Quat) {
	_, tanL, upL := j.evalLocalFrame(s)
	worldTan = rotA.RotateVec(tanL).Norm()
	worldUp = rotA.RotateVec(upL).Norm()
	worldRight := worldTan.Cross(worldUp).Norm()
	worldUp = worldRight.Cross(worldTan).Norm()
	qPathWorld = quatFromBasis(worldRight, worldUp, worldTan.Neg())
	return worldTan, worldUp, qPathWorld
}

// SolveVelocity solves the 2 perpendicular path constraints, tangential motor,
// position drive, limits, and optional tangent/full orientation constraint.
func (j *PathJoint) SolveVelocity(dt float32) {
	if !j.ensurePathCache() {
		return
	}
	posA, rotA, _, _, invMA, invTA := bodyKinematics(j.BodyA)
	_, rotB, _, _, invMB, invTB := bodyKinematics(j.BodyB)
	invMSum := invMA + invMB
	if invMSum == 0 && invTA.IsZero() && invTB.IsZero() {
		return
	}

	closestLocal, tanLocal, curS := j.projectAnchorLocal()
	worldC := posA.Add(rotA.RotateVec(closestLocal))
	worldTan := rotA.RotateVec(tanLocal).Norm()
	if worldTan.LenSq() == 0 {
		return
	}
	n1, n2 := orthonormalBasis(worldTan)
	var rA Vec3
	if j.BodyA != nil {
		rA = worldC.Sub(j.BodyA.WorldCenterOfMass())
	}
	rB := jointAnchorOffset(j.BodyB, rotB, j.LocalAnchorB)

	solveLinearDir := func(dir Vec3) {
		_, _, velA, angA, _, _ := bodyKinematics(j.BodyA)
		_, _, velB, angB, _, _ := bodyKinematics(j.BodyB)
		rAxd := rA.Cross(dir)
		rBxd := rB.Cross(dir)
		invLin := activeLinearInvMassPairAlong(j.BodyA, j.BodyB, dir)
		w := float32(invLin+invTA.QuadForm(rAxd)) + invTB.QuadForm(rBxd)
		if w <= 1e-12 {
			return
		}
		vRel := velB.Add(angB.Cross(rB)).Sub(velA.Add(angA.Cross(rA))).Dot(dir)
		imp := dir.Scale(-vRel / w)
		applyAnchorImpulse(j.BodyA, j.BodyB, rA, rB, imp)
		j.addLinearImpulse(imp)
	}

	// 1. Lock the 2 translational DOFs perpendicular to the path tangent.
	solveLinearDir(n1)
	solveLinearDir(n2)

	rAxt := rA.Cross(worldTan)
	rBxt := rB.Cross(worldTan)
	invTanLin := activeLinearInvMassPairAlong(j.BodyA, j.BodyB, worldTan)
	wTan := float32(invTanLin+invTA.QuadForm(rAxt)) + invTB.QuadForm(rBxt)

	// 2. Tangential velocity motor.
	if isFinite32(j.MotorMaxForce) && j.MotorMaxForce > 0 && isFinite32(j.MotorTargetVel) && dt > 0 && wTan > 1e-12 {
		_, _, velA, angA, _, _ := bodyKinematics(j.BodyA)
		_, _, velB, angB, _, _ := bodyKinematics(j.BodyB)
		vTan := velB.Add(angB.Cross(rB)).Sub(velA.Add(angA.Cross(rA))).Dot(worldTan)
		dLambda := (j.MotorTargetVel - vTan) / wTan
		maxImp := j.MotorMaxForce * dt
		newAcc := clamp32(j.motorImpulse+dLambda, -maxImp, maxImp)
		applied := newAcc - j.motorImpulse
		if isFinite32(applied) && applied != 0 {
			j.motorImpulse = newAcc
			imp := worldTan.Scale(applied)
			applyAnchorImpulse(j.BodyA, j.BodyB, rA, rB, imp)
			j.addLinearImpulse(imp)
		}
	}

	// 3. Tangential position spring drive.
	if j.driveActive && dt > 0 && wTan > 1e-12 {
		_, _, velA, angA, _, _ := bodyKinematics(j.BodyA)
		_, _, velB, angB, _, _ := bodyKinematics(j.BodyB)
		vTan := velB.Add(angB.Cross(rB)).Sub(velA.Add(angA.Cross(rA))).Dot(worldTan)
		dLambda := -(float32(vTan+j.driveBias) + float32(j.driveGamma*j.driveImpulse)) / (wTan + j.driveGamma)
		newAcc := j.driveImpulse + dLambda
		if isFinite32(j.DriveMaxForce) && j.DriveMaxForce > 0 {
			maxImp := j.DriveMaxForce * dt
			newAcc = clamp32(newAcc, -maxImp, maxImp)
		}
		applied := newAcc - j.driveImpulse
		if isFinite32(applied) && applied != 0 {
			j.driveImpulse = newAcc
			imp := worldTan.Scale(applied)
			applyAnchorImpulse(j.BodyA, j.BodyB, rA, rB, imp)
			j.addLinearImpulse(imp)
		}
	}

	// 4. Tangential arc-length limits (solved after motor and drive so limits override them).
	if j.limitState != 0 && wTan > 1e-12 {
		_, _, velA, angA, _, _ := bodyKinematics(j.BodyA)
		_, _, velB, angB, _, _ := bodyKinematics(j.BodyB)
		vTan := velB.Add(angB.Cross(rB)).Sub(velA.Add(angA.Cross(rA))).Dot(worldTan)
		dLambda := solveLimitDelta(vTan, wTan, j.limitImpulse, j.limitGamma, j.limitBias)
		newAcc := j.limitImpulse + dLambda
		switch j.limitState {
		case -1:
			if newAcc < 0 {
				newAcc = 0
			}
		case 1:
			if newAcc > 0 {
				newAcc = 0
			}
		}
		applied := newAcc - j.limitImpulse
		j.limitImpulse = newAcc
		if applied != 0 {
			imp := worldTan.Scale(applied)
			applyAnchorImpulse(j.BodyA, j.BodyB, rA, rB, imp)
			j.addLinearImpulse(imp)
		}
	}

	// 5. Optional orientation constraint along the path tangent / RMF.
	if j.RotationMode == PathRotationFree || (invTA.IsZero() && invTB.IsZero()) {
		return
	}
	_, _, velA, angA, _, _ := bodyKinematics(j.BodyA)
	_, _, velB, angB, _, _ := bodyKinematics(j.BodyB)
	vTan := velB.Add(angB.Cross(rB)).Sub(velA.Add(angA.Cross(rA))).Dot(worldTan)

	// Step in the actual direction of travel over the step displacement so
	// curvature feedforward matches DeltaTheta / dt on smooth curves and never
	// spikes across sharp polyline corners or fires backward when vTan < 0.
	hasStep := false
	var sNext, actualDs float32
	if dt > 0 && isFinite32(vTan) && abs32(vTan) > 1e-6 {
		stepDs := float32(vTan * dt)
		if j.Closed {
			maxStep := float32(j.totalLen * 0.25)
			stepDs = clamp32(stepDs, -maxStep, maxStep)
			if abs32(stepDs) > 1e-7 {
				sNext = j.wrapPathS(curS + stepDs)
				actualDs = stepDs
				hasStep = true
			}
		} else {
			sNext = clamp32(curS+stepDs, 0, j.totalLen)
			actualDs = sNext - curS
			if abs32(actualDs) > 1e-7 {
				hasStep = true
			}
		}
	}
	// Cap sharp-corner feedforward angle per step by both a maximum smooth
	// curvature (10 rad/m) and a per-step ceiling (0.5 rad) so polyline corners
	// transition cleanly without injecting impulse spikes.
	const maxFeedforwardRadPerStep = 0.5
	const maxFeedforwardCurvature = 10.0

	switch j.RotationMode {
	case PathRotationTangent:
		t1, t2 := orthonormalBasis(worldTan)
		var omegaCurve Vec3
		if hasStep {
			_, tan0L, _ := j.evalLocalFrame(curS)
			_, tan1L, _ := j.evalLocalFrame(sNext)
			tan0 := rotA.RotateVec(tan0L).Norm()
			tan1 := rotA.RotateVec(tan1L).Norm()
			cross := tan0.Cross(tan1)
			sinA := cross.Len()
			if sinA > 1e-7 {
				cosA := clamp32(tan0.Dot(tan1), -1, 1)
				dTheta := float32(detmath.Atan2(float64(sinA), float64(cosA)))
				maxStepAngle := min(float32(maxFeedforwardRadPerStep), float32(maxFeedforwardCurvature*abs32(actualDs)))
				if dTheta > maxStepAngle {
					dTheta = maxStepAngle
				}
				omegaCurve = cross.Scale((dTheta / dt) / sinA)
			}
		}
		invT := invTA.Add(invTB)
		if invT.IsZero() {
			return
		}
		wRel := angB.Sub(angA).Sub(omegaCurve)
		k11 := invT.QuadForm(t1)
		k22 := invT.QuadForm(t2)
		k12 := t1.Dot(invT.MulVec(t2))
		det := float32(k11*k22) - float32(k12*k12)
		if abs32(det) <= 1e-12 {
			return
		}
		r1 := -wRel.Dot(t1)
		r2 := -wRel.Dot(t2)
		invDet := 1 / det
		l1 := (float32(k22*r1) - float32(k12*r2)) * invDet
		l2 := (float32(k11*r2) - float32(k12*r1)) * invDet
		imp := t1.Scale(l1).Add(t2.Scale(l2))
		if isFiniteVec(imp) {
			applyAngularImpulsePair(j.BodyA, j.BodyB, imp)
			j.addAngularImpulse(imp)
		}

	case PathRotationFull:
		var omegaCurve Vec3
		if hasStep {
			_, _, q0 := j.pathWorldFrame(curS, rotA)
			_, _, q1 := j.pathWorldFrame(sNext, rotA)
			dq := q1.Mul(q0.Conjugate()).Norm()
			if dq.W < 0 {
				dq = Quat{X: -dq.X, Y: -dq.Y, Z: -dq.Z, W: -dq.W}
			}
			axis, dTheta := dq.ToAxisAngle()
			if dTheta > 1e-7 && axis.LenSq() > 0 {
				maxStepAngle := min(float32(maxFeedforwardRadPerStep), float32(maxFeedforwardCurvature*abs32(actualDs)))
				if dTheta > maxStepAngle {
					dTheta = maxStepAngle
				}
				omegaCurve = axis.Scale(dTheta / dt)
			}
		}
		invT := invTA.Add(invTB)
		if invT.IsZero() {
			return
		}
		wRel := angB.Sub(angA).Sub(omegaCurve)
		imp := invT.Solve(wRel.Neg())
		if isFiniteVec(imp) {
			applyAngularImpulsePair(j.BodyA, j.BodyB, imp)
			j.addAngularImpulse(imp)
		}
	}
}

// SolvePosition corrects off-path drift, rigid arc-length limit violations, and orientation drift.
func (j *PathJoint) SolvePosition(dt float32) {
	_ = dt
	if !j.ensurePathCache() {
		return
	}
	j.initPath()

	posA, rotA, _, _, invMA, invTA := bodyKinematics(j.BodyA)
	posB, rotB, _, _, invMB, invTB := bodyKinematics(j.BodyB)
	invMSum := invMA + invMB
	if invMSum == 0 && invTA.IsZero() && invTB.IsZero() {
		return
	}

	closestLocal, tanLocal, curS := j.projectAnchorLocal()
	worldC := posA.Add(rotA.RotateVec(closestLocal))
	worldB := posB.Add(rotB.RotateVec(j.LocalAnchorB))
	worldTan := rotA.RotateVec(tanLocal).Norm()
	var rA Vec3
	if j.BodyA != nil {
		rA = worldC.Sub(j.BodyA.WorldCenterOfMass())
	}
	rB := jointAnchorOffset(j.BodyB, rotB, j.LocalAnchorB)

	diff := worldB.Sub(worldC)
	along := diff.Dot(worldTan)
	perp := diff.Sub(worldTan.Scale(along))
	if perp.LenSq() > 1e-10 {
		k := pointConstraintMassMatrixBodies(j.BodyA, invMA, invTA, rA, j.BodyB, invMB, invTB, rB)
		p := k.Solve(perp.Scale(-0.8))
		p = p.Sub(worldTan.Scale(p.Dot(worldTan)))
		applyAnchorPositionCorrection(j.BodyA, j.BodyB, rA, rB, p)
	}

	// Rigid arc-length limit correction (skipped when soft limits are enabled).
	if !hasSoftLimit(j.LimitStiffness) {
		if hasLim, lo, hi := j.effectiveLimits(); hasLim {
			dist := j.Distance()
			var targetS float32
			clamped := false
			if hi <= lo+1e-6 && abs32(dist-lo) > 1e-5 {
				targetS = lo
				clamped = true
			} else if dist < lo-1e-5 {
				targetS = lo
				clamped = true
			} else if dist > hi+1e-5 {
				targetS = hi
				clamped = true
			}
			if clamped {
				posA, rotA, _, _, invMA, invTA = bodyKinematics(j.BodyA)
				posB, rotB, _, _, invMB, invTB = bodyKinematics(j.BodyB)
				targetLocal, _, _ := j.evalLocalFrame(targetS)
				worldTarget := posA.Add(rotA.RotateVec(targetLocal))
				worldB = posB.Add(rotB.RotateVec(j.LocalAnchorB))
				errVec := worldB.Sub(worldTarget)
				if errVec.LenSq() > 1e-10 {
					if j.BodyA != nil {
						rA = worldTarget.Sub(j.BodyA.WorldCenterOfMass())
					}
					rB = jointAnchorOffset(j.BodyB, rotB, j.LocalAnchorB)
					k := pointConstraintMassMatrixBodies(j.BodyA, invMA, invTA, rA, j.BodyB, invMB, invTB, rB)
					p := k.Solve(errVec.Scale(-0.8))
					applyAnchorPositionCorrection(j.BodyA, j.BodyB, rA, rB, p)
				}
			}
		}
	}

	// Orientation correction.
	if j.RotationMode == PathRotationFree || (invTA.IsZero() && invTB.IsZero()) {
		return
	}
	_, rotA, _, _, _, invTA = bodyKinematics(j.BodyA)
	_, rotB, _, _, _, invTB = bodyKinematics(j.BodyB)
	fwdB, upB, rightB := j.localRiderAxes()

	switch j.RotationMode {
	case PathRotationTangent:
		worldTan, _, _ := j.pathWorldFrame(curS, rotA)
		curFwd := rotB.RotateVec(fwdB).Norm()
		cross := curFwd.Cross(worldTan)
		sinErr := cross.Len()
		cosErr := clamp32(curFwd.Dot(worldTan), -1, 1)
		if sinErr > 1e-6 {
			errAngle := float32(detmath.Atan2(float64(sinErr), float64(cosErr)))
			applyAngularPositionCorrection(j.BodyA, j.BodyB, cross.Scale(1/sinErr), errAngle*0.8)
		} else if cosErr < -0.999 {
			axis, _ := orthonormalBasis(worldTan)
			applyAngularPositionCorrection(j.BodyA, j.BodyB, axis, float32(math.Pi)*0.8)
		}

	case PathRotationFull:
		_, _, qPathWorld := j.pathWorldFrame(curS, rotA)
		qLocalB := quatFromBasis(rightB, upB, fwdB.Neg())
		targetRotB := qPathWorld.Mul(qLocalB.Conjugate()).Norm()
		qErr := targetRotB.Mul(rotB.Conjugate()).Norm()
		axis, angle := qErr.ToAxisAngle()
		if angle > 1e-6 {
			invT := invTA.Add(invTB)
			if !invT.IsZero() {
				p := invT.Solve(axis.Scale(angle * 0.8))
				if !invTA.IsZero() {
					applyBodyPositionCorrection(j.BodyA, Vec3{}, invTA.MulVec(p).Neg())
				}
				if !invTB.IsZero() {
					applyBodyPositionCorrection(j.BodyB, Vec3{}, invTB.MulVec(p))
				}
			}
		}
	}
}

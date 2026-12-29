package anim3d

import (
	"math"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
)

const defaultModifierDeltaTime float32 = 1.0 / 60.0

// Modifier applies a post-animation pose correction using the rig, world-space
// forward kinematics cache, targets, and step delta provided by ctx.
type Modifier interface {
	Apply(pose *Pose, ctx *ModifierContext)
}

type bindableModifier interface {
	bind(rig *Rig)
	reset()
}

// fkMaintainedModifier marks built-in modifiers that keep ModifierContext's
// cached world FK up to date (or explicitly call MarkDirty when needed),
// avoiding redundant full-skeleton FK recomputation between modifiers.
type fkMaintainedModifier interface {
	fkMaintained()
}

// PoseModifierFunc adapts a function into a Modifier.
type PoseModifierFunc func(pose *Pose, ctx *ModifierContext)

// Apply calls f with pose and ctx when f is non-nil.
func (f PoseModifierFunc) Apply(pose *Pose, ctx *ModifierContext) {
	if f != nil {
		f(pose, ctx)
	}
}

// ModifierContext provides read/write access to the rig, cached world-space
// joint transforms, targets, model transform, and step delta time during
// ModifierStack evaluation.
//
// ModifierContext is owned by ModifierStack and reused across Apply calls.
type ModifierContext struct {
	rig         *Rig
	modelWorld  math3d.Mat4
	modelRot    math3d.Quat
	modelAffine bool
	dt          float32

	targets   []math3d.Vec3
	hasTarget []bool
	poles     []math3d.Vec3
	hasPole   []bool

	worldMat   []math3d.Mat4
	worldRot   []math3d.Quat
	worldDirty bool
}

// Rig returns the skeleton Rig bound to the ModifierStack, or nil.
func (c *ModifierContext) Rig() *Rig {
	if c == nil {
		return nil
	}
	return c.rig
}

// ModelWorld returns the character's world-space root matrix passed to Apply.
func (c *ModifierContext) ModelWorld() math3d.Mat4 {
	if c == nil {
		return math3d.Mat4Identity()
	}
	return c.modelWorld
}

// DeltaTime returns the step duration in seconds for the current Apply call.
func (c *ModifierContext) DeltaTime() float32 {
	if c == nil {
		return 0
	}
	return c.dt
}

// Target returns the world-space target assigned to joint boneIndex, if any.
func (c *ModifierContext) Target(boneIndex int) (math3d.Vec3, bool) {
	if c == nil || boneIndex < 0 || boneIndex >= len(c.hasTarget) || !c.hasTarget[boneIndex] {
		return math3d.Vec3{}, false
	}
	return c.targets[boneIndex], true
}

// TargetByName returns the world-space target assigned to the named bone, if any.
func (c *ModifierContext) TargetByName(bone string) (math3d.Vec3, bool) {
	if c == nil || c.rig == nil {
		return math3d.Vec3{}, false
	}
	idx, ok := c.rig.BoneIndex(bone)
	if !ok {
		return math3d.Vec3{}, false
	}
	return c.Target(idx)
}

// PoleTarget returns the explicit world-space pole target assigned to joint
// boneIndex, if any.
func (c *ModifierContext) PoleTarget(boneIndex int) (math3d.Vec3, bool) {
	if c == nil || boneIndex < 0 || boneIndex >= len(c.hasPole) || !c.hasPole[boneIndex] {
		return math3d.Vec3{}, false
	}
	return c.poles[boneIndex], true
}

// WorldMatrix returns the cached world-space 4x4 matrix of boneIndex,
// recomputing forward kinematics first if marked dirty.
func (c *ModifierContext) WorldMatrix(pose *Pose, boneIndex int) math3d.Mat4 {
	if c == nil || c.rig == nil || boneIndex < 0 || boneIndex >= len(c.worldMat) {
		return math3d.Mat4Identity()
	}
	c.ensureWorld(pose)
	return c.worldMat[boneIndex]
}

// WorldPosition returns the cached world-space position of boneIndex.
func (c *ModifierContext) WorldPosition(pose *Pose, boneIndex int) math3d.Vec3 {
	m := c.WorldMatrix(pose, boneIndex)
	return math3d.Vec3{X: m[12], Y: m[13], Z: m[14]}
}

// WorldRotation returns the cached world-space rotation of boneIndex.
func (c *ModifierContext) WorldRotation(pose *Pose, boneIndex int) math3d.Quat {
	if c == nil || c.rig == nil || boneIndex < 0 || boneIndex >= len(c.worldRot) {
		return math3d.QuatIdentity()
	}
	c.ensureWorld(pose)
	return c.worldRot[boneIndex]
}

// MarkDirty invalidates the cached world-space forward kinematics so the next
// query or modifier recomputes world transforms from the updated Pose.
func (c *ModifierContext) MarkDirty() {
	if c != nil {
		c.worldDirty = true
	}
}

func (c *ModifierContext) ensureWorld(pose *Pose) {
	if c == nil || c.rig == nil || !c.worldDirty {
		return
	}
	c.computeWorld(pose)
}

func (c *ModifierContext) computeWorld(pose *Pose) {
	rig := c.rig
	if rig == nil {
		return
	}
	if c.modelAffine {
		parents := rig.parents
		worldMat := c.worldMat
		worldRot := c.worldRot
		modelWorld := &c.modelWorld
		modelRot := c.modelRot
		for _, idx := range rig.evalOrder {
			tr := poseTransform(pose, rig, idx)
			parent := parents[idx]
			if parent < 0 {
				mulAffineTRSInto(&worldMat[idx], modelWorld, &tr)
				worldRot[idx] = fastNormQuat(modelRot.Mul(tr.Rot))
			} else {
				mulAffineTRSInto(&worldMat[idx], &worldMat[parent], &tr)
				worldRot[idx] = fastNormQuat(worldRot[parent].Mul(tr.Rot))
			}
		}
		c.worldDirty = false
		return
	}
	for _, idx := range rig.evalOrder {
		c.updateJointFK(pose, idx)
	}
	c.worldDirty = false
}

func (c *ModifierContext) updateSubtreeFK(pose *Pose, rootIdx int) {
	rig := c.rig
	if rig == nil || c.worldDirty || rootIdx < 0 || rootIdx >= len(rig.evalPos) {
		return
	}
	sub := rig.evalOrder[rig.evalPos[rootIdx]:rig.subtreeEnd[rootIdx]]
	if c.modelAffine {
		parents := rig.parents
		worldMat := c.worldMat
		worldRot := c.worldRot
		modelWorld := &c.modelWorld
		modelRot := c.modelRot
		for _, idx := range sub {
			tr := poseTransform(pose, rig, idx)
			parent := parents[idx]
			if parent < 0 {
				mulAffineTRSInto(&worldMat[idx], modelWorld, &tr)
				worldRot[idx] = fastNormQuat(modelRot.Mul(tr.Rot))
			} else {
				mulAffineTRSInto(&worldMat[idx], &worldMat[parent], &tr)
				worldRot[idx] = fastNormQuat(worldRot[parent].Mul(tr.Rot))
			}
		}
		return
	}
	for _, idx := range sub {
		c.updateJointFK(pose, idx)
	}
}

func (c *ModifierContext) updateJointFK(pose *Pose, idx int) {
	rig := c.rig
	tr := poseTransform(pose, rig, idx)
	parent := rig.parents[idx]
	if c.modelAffine {
		if parent < 0 {
			mulAffineTRSInto(&c.worldMat[idx], &c.modelWorld, &tr)
			c.worldRot[idx] = fastNormQuat(c.modelRot.Mul(tr.Rot))
		} else {
			mulAffineTRSInto(&c.worldMat[idx], &c.worldMat[parent], &tr)
			c.worldRot[idx] = fastNormQuat(c.worldRot[parent].Mul(tr.Rot))
		}
		return
	}
	localMat := trsToMat4Fast(tr)
	if parent < 0 {
		c.worldMat[idx] = c.modelWorld.Mul(localMat)
		c.worldRot[idx] = fastNormQuat(c.modelRot.Mul(tr.Rot))
	} else {
		c.worldMat[idx] = c.worldMat[parent].Mul(localMat)
		c.worldRot[idx] = fastNormQuat(c.worldRot[parent].Mul(tr.Rot))
	}
}

func (c *ModifierContext) parentWorldRot(idx int) math3d.Quat {
	parent := c.rig.parents[idx]
	if parent < 0 {
		return c.modelRot
	}
	return c.worldRot[parent]
}

func (c *ModifierContext) parentWorldMat(idx int) math3d.Mat4 {
	parent := c.rig.parents[idx]
	if parent < 0 {
		return c.modelWorld
	}
	return c.worldMat[parent]
}

func poseTransform(pose *Pose, rig *Rig, idx int) math3d.Transform {
	if pose != nil && idx < len(pose.Joints) {
		return sanitizeTransform(pose.Joints[idx])
	}
	if rig != nil && idx < len(rig.restLocal) {
		return rig.restLocal[idx]
	}
	return math3d.TransformIdentity()
}

func extractModelRot(m math3d.Mat4) math3d.Quat {
	c0 := math3d.Vec3{X: m[0], Y: m[1], Z: m[2]}
	c1 := math3d.Vec3{X: m[4], Y: m[5], Z: m[6]}
	c2 := math3d.Vec3{X: m[8], Y: m[9], Z: m[10]}
	l0 := c0.Len()
	l1 := c1.Len()
	l2 := c2.Len()
	if l0 < 1e-7 || l1 < 1e-7 || l2 < 1e-7 {
		return math3d.QuatIdentity()
	}
	x := c0.Scale(1 / l0)
	y := c1.Scale(1 / l1)
	z := c2.Scale(1 / l2)
	// Handle reflected (negative determinant) matrices by flipping Z.
	if x.Cross(y).Dot(z) < 0 {
		z = z.Neg()
	}
	// Re-orthogonalize cleanly to handle sheared transforms.
	y = z.Cross(x)
	if y.LenSq() < 1e-12 {
		return math3d.QuatIdentity()
	}
	y = y.Norm()
	z = x.Cross(y).Norm()
	return math3d.QuatFromMat3(math3d.Mat3FromCols(x, y, z))
}

// ModifierStack applies skeleton pose modifiers in declaration order after
// animation sampling (StateMachine, LayerStack, or Graph).
//
// All scratch buffers (output pose, blend snapshot, forward kinematics tables,
// target tables, and per-modifier solver state) are preallocated at
// construction so Apply and ApplyStep perform zero heap allocations per step.
// The Pose returned by Apply and ApplyStep aliases an internal buffer owned by
// the stack and remains valid until the next Apply/ApplyStep call; call
// Pose.Clone to retain a snapshot across steps. One ModifierStack is not safe
// for concurrent use.
type ModifierStack struct {
	rig        *Rig
	modifiers  []Modifier
	influences []float32
	dt         float32

	ctx     ModifierContext
	outPose Pose
	before  []math3d.Transform
}

// NewModifierStack creates a deterministic, allocation-free post-animation
// modifier stack bound to rig. Each modifier starts with influence 1.
//
// Passing rig == nil is permitted when using custom PoseModifierFunc modifiers
// that do not query a Rig; bone-name modifiers safely no-op when rig is nil.
func NewModifierStack(rig *Rig, modifiers ...Modifier) *ModifierStack {
	n := 0
	if rig != nil {
		n = rig.JointCount()
	}
	s := &ModifierStack{
		rig:        rig,
		modifiers:  append([]Modifier(nil), modifiers...),
		influences: make([]float32, len(modifiers)),
		dt:         defaultModifierDeltaTime,
		outPose:    Pose{Joints: make([]math3d.Transform, 0, n)},
		before:     make([]math3d.Transform, 0, n),
		ctx: ModifierContext{
			rig:        rig,
			modelWorld: math3d.Mat4Identity(),
			modelRot:   math3d.QuatIdentity(),
			dt:         defaultModifierDeltaTime,
			targets:    make([]math3d.Vec3, n),
			hasTarget:  make([]bool, n),
			poles:      make([]math3d.Vec3, n),
			hasPole:    make([]bool, n),
			worldMat:   make([]math3d.Mat4, n),
			worldRot:   make([]math3d.Quat, n),
			worldDirty: true,
		},
	}
	for i, m := range s.modifiers {
		s.influences[i] = 1
		if bm, ok := m.(bindableModifier); ok && m != nil {
			bm.bind(rig)
		}
	}
	return s
}

// Rig returns the Rig bound to the stack, or nil.
func (s *ModifierStack) Rig() *Rig {
	if s == nil {
		return nil
	}
	return s.rig
}

// SetDeltaTime sets the fixed step duration (in seconds) used by Apply for
// stateful modifiers such as smoothed LookAt. Non-finite or negative values are
// clamped to 0.
func (s *ModifierStack) SetDeltaTime(dt float32) {
	if s == nil {
		return
	}
	if !isFiniteFloat32(dt) || dt < 0 {
		dt = 0
	}
	s.dt = dt
}

// SetStepDuration sets the fixed step duration used by Apply. Negative
// durations are clamped to 0.
func (s *ModifierStack) SetStepDuration(d time.Duration) {
	if s == nil {
		return
	}
	if d <= 0 {
		s.dt = 0
		return
	}
	s.dt = float32(d.Seconds())
}

// SetTarget assigns a world-space target position to the named bone (used by
// LookAt on Bone, TwoBoneIK on Tip, and ChainIK on Tip). Unknown bone names and
// non-finite coordinates are ignored.
func (s *ModifierStack) SetTarget(bone string, targetWorld math3d.Vec3) {
	if s == nil || s.rig == nil || !targetWorld.IsFinite() {
		return
	}
	idx, ok := s.rig.BoneIndex(bone)
	if !ok {
		return
	}
	s.ctx.targets[idx] = targetWorld
	s.ctx.hasTarget[idx] = true
}

// ClearTarget removes any world-space target assigned to the named bone.
func (s *ModifierStack) ClearTarget(bone string) {
	if s == nil || s.rig == nil {
		return
	}
	idx, ok := s.rig.BoneIndex(bone)
	if !ok {
		return
	}
	s.ctx.hasTarget[idx] = false
}

// SetPoleTarget assigns an explicit world-space pole position for the TwoBoneIK
// modifier targeting the named tip bone, overriding PoleBone. Unknown bone
// names and non-finite coordinates are ignored.
func (s *ModifierStack) SetPoleTarget(bone string, poleWorld math3d.Vec3) {
	if s == nil || s.rig == nil || !poleWorld.IsFinite() {
		return
	}
	idx, ok := s.rig.BoneIndex(bone)
	if !ok {
		return
	}
	s.ctx.poles[idx] = poleWorld
	s.ctx.hasPole[idx] = true
}

// ClearPoleTarget removes any explicit pole target assigned to the named bone.
func (s *ModifierStack) ClearPoleTarget(bone string) {
	if s == nil || s.rig == nil {
		return
	}
	idx, ok := s.rig.BoneIndex(bone)
	if !ok {
		return
	}
	s.ctx.hasPole[idx] = false
}

// SetInfluence sets modifier index's blend weight, clamped to [0, 1]. Influence
// 0 skips the modifier completely, 1 applies its full correction, and values in
// between blend each joint from the pre-modifier pose toward its result.
// NaN is treated as 0; out-of-range indices are ignored.
func (s *ModifierStack) SetInfluence(index int, weight float32) {
	if s == nil || index < 0 || index >= len(s.influences) {
		return
	}
	if math.IsNaN(float64(weight)) {
		s.influences[index] = 0
		return
	}
	s.influences[index] = math3d.Clamp(weight, 0, 1)
}

// Influence returns modifier index's current blend weight, or 0 if out of range.
func (s *ModifierStack) Influence(index int) float32 {
	if s == nil || index < 0 || index >= len(s.influences) {
		return 0
	}
	return s.influences[index]
}

// Reset clears temporal smoothing state on all modifiers (for example after a
// character teleport or respawn).
func (s *ModifierStack) Reset() {
	if s == nil {
		return
	}
	for _, m := range s.modifiers {
		if bm, ok := m.(bindableModifier); ok && m != nil {
			bm.reset()
		}
	}
}

// Apply evaluates all enabled modifiers in declaration order against pose under
// modelWorld using the stack's configured step duration (default 1/60s).
// The input pose is never modified.
func (s *ModifierStack) Apply(pose Pose, modelWorld math3d.Mat4) Pose {
	if s == nil {
		return pose
	}
	return s.ApplyStep(pose, modelWorld, s.dt)
}

// ApplyStep evaluates all enabled modifiers in declaration order against pose
// under modelWorld using step delta dt (in seconds). The input pose is never
// modified.
func (s *ModifierStack) ApplyStep(pose Pose, modelWorld math3d.Mat4, dt float32) Pose {
	if s == nil {
		return pose
	}
	if len(pose.Joints) == 0 {
		return Pose{}
	}
	s.outPose.Joints = append(s.outPose.Joints[:0], pose.Joints...)
	s.outPose.copyMorphs(pose)
	s.outPose.copyPointers(pose)

	if !isMat4Finite(modelWorld) {
		return s.outPose
	}
	if !isFiniteFloat32(dt) || dt < 0 {
		dt = 0
	}

	s.ctx.modelWorld = modelWorld
	s.ctx.modelRot = extractModelRot(modelWorld)
	s.ctx.modelAffine = isAffineMat4(modelWorld)
	s.ctx.dt = dt
	s.ctx.worldDirty = true

	for i, m := range s.modifiers {
		w := s.influences[i]
		if m == nil || w <= 0 {
			continue
		}
		if w >= 1 {
			m.Apply(&s.outPose, &s.ctx)
			if _, ok := m.(fkMaintainedModifier); !ok {
				s.ctx.worldDirty = true
			}
			continue
		}
		s.before = append(s.before[:0], s.outPose.Joints...)
		m.Apply(&s.outPose, &s.ctx)
		n := min(len(s.before), len(s.outPose.Joints))
		for j := range n {
			s.outPose.Joints[j] = s.before[j].Lerp(s.outPose.Joints[j], w)
		}
		s.ctx.worldDirty = true
	}

	return s.outPose
}

// LookAt rotates a single bone so its local Forward axis aims toward the
// world-space target assigned via ModifierStack.SetTarget(Bone, targetWorld),
// clamped to MaxYaw and MaxPitch while preserving bone twist.
type LookAt struct {
	// Bone names the skeleton joint to aim (e.g. "Head" or "Turret").
	Bone string
	// Forward is the bone's local forward direction. Defaults to
	// math3d.Vec3Forward() (0, 0, -1) when zero or non-finite.
	Forward math3d.Vec3
	// Up is the bone's local reference up direction for yaw/pitch decomposition.
	// Defaults to math3d.Vec3Up() (0, 1, 0) orthogonalized against Forward.
	Up math3d.Vec3
	// MaxYaw is the maximum horizontal rotation in radians around the bone's up
	// axis (in (0, π]). A value <= 0 imposes no yaw limit.
	MaxYaw float32
	// MaxPitch is the maximum vertical elevation in radians (in (0, π/2]). A
	// value <= 0 imposes no pitch limit.
	MaxPitch float32
	// Smooth is the exponential damping rate in 1/s for smooth tracking.
	// A value <= 0 snaps immediately to the clamped aim direction.
	Smooth float32

	boneIdx       int
	fwdLocal      math3d.Vec3
	upLocal       math3d.Vec3
	rightLocal    math3d.Vec3
	smoothedDelta math3d.Quat
	hasState      bool
}

func (l *LookAt) bind(rig *Rig) {
	l.boneIdx = -1
	l.smoothedDelta = math3d.QuatIdentity()
	l.hasState = false

	fwd := l.Forward
	if !fwd.IsFinite() || fwd.LenSq() < 1e-12 {
		fwd = math3d.Vec3Forward()
	} else {
		fwd = fwd.Norm()
	}
	up := l.Up
	if !up.IsFinite() || up.LenSq() < 1e-12 {
		up = math3d.Vec3Up()
	} else {
		up = up.Norm()
	}
	up = orthogonalToward(up, fwd)
	if up.LenSq() < 1e-12 {
		up = arbitraryPerpendicular(fwd)
	}
	right := fwd.Cross(up).Norm()
	l.fwdLocal = fwd
	l.upLocal = up
	l.rightLocal = right

	if rig != nil {
		if idx, ok := rig.BoneIndex(l.Bone); ok {
			l.boneIdx = idx
		}
	}
}

func (l *LookAt) reset() {
	l.smoothedDelta = math3d.QuatIdentity()
	l.hasState = false
}

func (*LookAt) fkMaintained() {}

// Apply rotates l.Bone toward its world-space target within MaxYaw and MaxPitch.
func (l *LookAt) Apply(pose *Pose, ctx *ModifierContext) {
	if l == nil || pose == nil || ctx == nil || l.boneIdx < 0 || l.boneIdx >= len(pose.Joints) {
		return
	}
	target, ok := ctx.Target(l.boneIdx)
	if !ok {
		return
	}

	ctx.ensureWorld(pose)
	bonePos := ctx.WorldPosition(pose, l.boneIdx)
	dirWorld := target.Sub(bonePos)
	if !dirWorld.IsFinite() || dirWorld.LenSq() < 1e-12 {
		return
	}
	dirWorld = dirWorld.Norm()

	boneWorldRot := ctx.worldRot[l.boneIdx]
	dirLocal := boneWorldRot.Inverse().RotateVec3(dirWorld).Norm()

	f := dirLocal.Dot(l.fwdLocal)
	r := dirLocal.Dot(l.rightLocal)
	u := dirLocal.Dot(l.upLocal)

	yaw := float32(math.Atan2(float64(r), float64(f)))
	horiz := float32(math.Hypot(float64(f), float64(r)))
	pitch := float32(math.Atan2(float64(u), float64(horiz)))

	if isFiniteFloat32(l.MaxYaw) && l.MaxYaw > 0 {
		lim := min(l.MaxYaw, math.Pi)
		yaw = math3d.Clamp(yaw, -lim, lim)
	}
	if isFiniteFloat32(l.MaxPitch) && l.MaxPitch > 0 {
		lim := min(l.MaxPitch, math.Pi/2)
		pitch = math3d.Clamp(pitch, -lim, lim)
	}

	// Compose yaw around local up and pitch around local right so zero roll/twist
	// is introduced and the bone's existing twist is preserved.
	qYaw := math3d.QuatFromAxisAngle(l.upLocal, -yaw)
	qPitch := math3d.QuatFromAxisAngle(l.rightLocal, pitch)
	desiredDelta := qYaw.Mul(qPitch).Norm()

	appliedDelta := desiredDelta
	if isFiniteFloat32(l.Smooth) && l.Smooth > 0 {
		if !l.hasState {
			l.smoothedDelta = math3d.QuatIdentity()
			l.hasState = true
		}
		if ctx.dt > 0 {
			alpha := float32(1.0 - math.Exp(-float64(l.Smooth)*float64(ctx.dt)))
			alpha = math3d.Clamp(alpha, 0, 1)
			l.smoothedDelta = l.smoothedDelta.Slerp(desiredDelta, alpha)
		}
		appliedDelta = l.smoothedDelta
	}

	localRot := sanitizeQuat(pose.Joints[l.boneIdx].Rot)
	pose.Joints[l.boneIdx].Rot = localRot.Mul(appliedDelta).Norm()
	ctx.updateSubtreeFK(pose, l.boneIdx)
}

// TwoBoneIK analytically solves a two-bone inverse kinematics chain
// (Root -> Mid -> Tip) using SolveTwoBoneIK and writes local rotations back to
// Root and Mid while preserving bone twist.
//
// Set the end-effector target via ModifierStack.SetTarget(Tip, targetWorld).
type TwoBoneIK struct {
	// Root is the upper bone (e.g. "UpperLeg.L" or "UpperArm.R").
	Root string
	// Mid is the hinge bone (e.g. "LowerLeg.L" or "Forearm.R").
	Mid string
	// Tip is the end-effector bone (e.g. "Foot.L" or "Hand.R").
	Tip string
	// PoleBone optionally names a bone whose world position steers the hinge
	// bend plane (e.g. "Knee.L"). Overridden by ModifierStack.SetPoleTarget.
	PoleBone string

	rootIdx int
	midIdx  int
	tipIdx  int
	poleIdx int
	valid   bool
}

func (ik *TwoBoneIK) bind(rig *Rig) {
	ik.rootIdx, ik.midIdx, ik.tipIdx, ik.poleIdx = -1, -1, -1, -1
	ik.valid = false
	if rig == nil {
		return
	}
	r, okR := rig.BoneIndex(ik.Root)
	m, okM := rig.BoneIndex(ik.Mid)
	t, okT := rig.BoneIndex(ik.Tip)
	if !okR || !okM || !okT {
		return
	}
	if !rig.IsDescendant(r, m) || !rig.IsDescendant(m, t) {
		return
	}
	ik.rootIdx, ik.midIdx, ik.tipIdx = r, m, t
	if ik.PoleBone != "" {
		if p, ok := rig.BoneIndex(ik.PoleBone); ok {
			ik.poleIdx = p
		}
	}
	ik.valid = true
}

func (ik *TwoBoneIK) reset() {}

func (*TwoBoneIK) fkMaintained() {}

// Apply solves two-bone IK for Root -> Mid -> Tip toward the target set on Tip.
func (ik *TwoBoneIK) Apply(pose *Pose, ctx *ModifierContext) {
	if ik == nil || !ik.valid || pose == nil || ctx == nil {
		return
	}
	if ik.rootIdx >= len(pose.Joints) || ik.midIdx >= len(pose.Joints) || ik.tipIdx >= len(pose.Joints) {
		return
	}
	target, ok := ctx.Target(ik.tipIdx)
	if !ok {
		return
	}

	ctx.ensureWorld(pose)
	pole := ctx.WorldPosition(pose, ik.midIdx)
	if p, ok := ctx.PoleTarget(ik.tipIdx); ok {
		pole = p
	} else if ik.poleIdx >= 0 {
		pole = ctx.WorldPosition(pose, ik.poleIdx)
	}

	applyTwoBoneIKIndices(pose, ctx, ik.rootIdx, ik.midIdx, ik.tipIdx, target, pole)
	ctx.updateSubtreeFK(pose, ik.rootIdx)
}

func applyTwoBoneIKIndices(pose *Pose, ctx *ModifierContext, rootIdx, midIdx, tipIdx int, target, pole math3d.Vec3) {
	if !target.IsFinite() {
		return
	}
	rootPos := ctx.WorldPosition(pose, rootIdx)
	midPos := ctx.WorldPosition(pose, midIdx)
	tipPos := ctx.WorldPosition(pose, tipIdx)
	if !rootPos.IsFinite() || !midPos.IsFinite() || !tipPos.IsFinite() {
		return
	}
	if !pole.IsFinite() {
		pole = midPos
	}

	_, _, rootDelta, midDelta := SolveTwoBoneIK(rootPos, midPos, tipPos, target, pole)

	pRootRot := ctx.parentWorldRot(rootIdx)
	pMidRotBefore := ctx.parentWorldRot(midIdx)

	rootLocal := sanitizeQuat(pose.Joints[rootIdx].Rot)
	pose.Joints[rootIdx].Rot = pRootRot.Inverse().Mul(rootDelta).Mul(pRootRot).Mul(rootLocal).Norm()

	// Rotating Root rigidly rotates Mid's parent frame by rootDelta.
	pMidRotAfter := rootDelta.Mul(pMidRotBefore).Norm()
	midLocal := sanitizeQuat(pose.Joints[midIdx].Rot)
	pose.Joints[midIdx].Rot = pMidRotAfter.Inverse().Mul(midDelta).Mul(pMidRotAfter).Mul(midLocal).Norm()
}

// IKSolver selects the multi-joint solver used by ChainIK.
type IKSolver int

const (
	// FABRIK solves the chain using Forward And Backward Reaching Inverse
	// Kinematics (SolveFABRIK math) and converts solved positions to local
	// rotations preserving bone twist.
	FABRIK IKSolver = iota
	// CCD solves the chain using Cyclic Coordinate Descent directly on local
	// rotations, enforcing JointLimit constraints at every iteration.
	CCD
)

// JointLimit restricts a joint's local rotation relative to its rest rotation
// in a ChainIK modifier.
type JointLimit struct {
	// Bone names the constrained joint inside the ChainIK chain.
	Bone string
	// Axis optionally specifies a local hinge axis. When non-zero, the joint's
	// rotation around Axis is clamped to [MinAngle, MaxAngle] (pure hinge).
	// When zero, the total swing angle from rest is clamped to [max(0, MinAngle), MaxAngle].
	Axis math3d.Vec3
	// MinAngle is the minimum rotation angle in radians.
	MinAngle float32
	// MaxAngle is the maximum rotation angle in radians.
	MaxAngle float32
}

type resolvedLimit struct {
	hasLimit bool
	hasAxis  bool
	axis     math3d.Vec3
	minAngle float32
	maxAngle float32
}

func (r resolvedLimit) jointLimit() JointLimit {
	return JointLimit{
		Axis:     r.axis,
		MinAngle: r.minAngle,
		MaxAngle: r.maxAngle,
	}
}

func resolveJointLimit(lim JointLimit) resolvedLimit {
	minA, maxA := lim.MinAngle, lim.MaxAngle
	if math.IsNaN(float64(minA)) {
		minA = 0
	} else if math.IsInf(float64(minA), -1) {
		minA = -math.Pi
	} else if math.IsInf(float64(minA), 1) {
		minA = math.Pi
	}
	if math.IsNaN(float64(maxA)) {
		maxA = math.Pi
	} else if math.IsInf(float64(maxA), -1) {
		maxA = -math.Pi
	} else if math.IsInf(float64(maxA), 1) {
		maxA = math.Pi
	}
	if minA > maxA {
		minA, maxA = maxA, minA
	}
	minA = math3d.Clamp(minA, -math.Pi, math.Pi)
	maxA = math3d.Clamp(maxA, -math.Pi, math.Pi)

	rl := resolvedLimit{
		hasLimit: true,
		minAngle: minA,
		maxAngle: maxA,
	}
	if lim.Axis.IsFinite() {
		ax, ay, az := float64(lim.Axis.X), float64(lim.Axis.Y), float64(lim.Axis.Z)
		if lenSq := ax*ax + ay*ay + az*az; lenSq > 1e-12 {
			inv := 1 / math.Sqrt(lenSq)
			rl.hasAxis = true
			rl.axis = math3d.Vec3{X: float32(ax * inv), Y: float32(ay * inv), Z: float32(az * inv)}
		}
	}
	return rl
}

// ChainIK solves an arbitrary ancestor-to-descendant chain (Root .. Tip) using
// FABRIK or CCD with optional per-joint angular limits, writing local rotations
// that preserve bone twist.
//
// Set the end-effector target via ModifierStack.SetTarget(Tip, targetWorld).
type ChainIK struct {
	// Root names the fixed ancestor bone at the base of the chain.
	Root string
	// Tip names the end-effector bone to pull toward its target.
	Tip string
	// Solver selects FABRIK (default) or CCD.
	Solver IKSolver
	// Iterations is the maximum number of solver sweeps (defaults to 10 when <= 0).
	Iterations int
	// Tolerance stops early once the tip is within this world-space distance of
	// the target (defaults to 1e-4 when <= 0).
	Tolerance float32
	// Limits specifies optional per-bone rotation limits relative to rest pose.
	Limits []JointLimit

	chain        []int
	limits       []resolvedLimit
	pts          []math3d.Vec3
	lengths      []float32
	fallbackDirs []math3d.Vec3
	valid        bool
}

func (c *ChainIK) bind(rig *Rig) {
	c.chain = nil
	c.limits = nil
	c.pts = nil
	c.lengths = nil
	c.fallbackDirs = nil
	c.valid = false
	if rig == nil {
		return
	}
	chain, ok := rig.Chain(c.Root, c.Tip)
	if !ok || len(chain) < 2 {
		return
	}
	m := len(chain)
	c.chain = chain
	c.limits = make([]resolvedLimit, m)
	for _, lim := range c.Limits {
		idx, ok := rig.BoneIndex(lim.Bone)
		if !ok {
			continue
		}
		for pos, jIdx := range chain {
			if jIdx != idx {
				continue
			}
			c.limits[pos] = resolveJointLimit(lim)
			break
		}
	}
	c.pts = make([]math3d.Vec3, m)
	c.lengths = make([]float32, m-1)
	c.fallbackDirs = make([]math3d.Vec3, m-1)
	c.valid = true
}

func (c *ChainIK) reset() {}

func (*ChainIK) fkMaintained() {}

// Apply solves the chain toward the target set on Tip.
func (c *ChainIK) Apply(pose *Pose, ctx *ModifierContext) {
	if c == nil || !c.valid || pose == nil || ctx == nil {
		return
	}
	tipIdx := c.chain[len(c.chain)-1]
	target, ok := ctx.Target(tipIdx)
	if !ok {
		return
	}
	for _, jIdx := range c.chain {
		if jIdx >= len(pose.Joints) {
			return
		}
	}

	iters := c.Iterations
	if iters <= 0 {
		iters = 10
	}
	tol := c.Tolerance
	if tol <= 0 || !isFiniteFloat32(tol) {
		tol = 1e-4
	}

	ctx.ensureWorld(pose)
	switch c.Solver {
	case CCD:
		c.applyCCD(pose, ctx, target, iters, tol)
	default:
		c.applyFABRIK(pose, ctx, target, iters, tol)
	}
	ctx.updateSubtreeFK(pose, c.chain[0])
}

func (c *ChainIK) updateChainFK(pose *Pose, ctx *ModifierContext, from int) {
	for k := from; k < len(c.chain); k++ {
		ctx.updateJointFK(pose, c.chain[k])
	}
}

func (c *ChainIK) applyFABRIK(pose *Pose, ctx *ModifierContext, target math3d.Vec3, iters int, tol float32) {
	m := len(c.chain)
	rig := ctx.rig
	for k := range m - 1 {
		if !c.limits[k].hasLimit {
			continue
		}
		jIdx := c.chain[k]
		pose.Joints[jIdx].Rot = clampJointLimit(sanitizeQuat(pose.Joints[jIdx].Rot), rig.restLocal[jIdx].Rot, c.limits[k])
	}
	c.updateChainFK(pose, ctx, 0)

	for k, jIdx := range c.chain {
		mat := ctx.worldMat[jIdx]
		c.pts[k] = math3d.Vec3{X: mat[12], Y: mat[13], Z: mat[14]}
	}
	solveFABRIKInto(c.pts, c.lengths, c.fallbackDirs, target, iters, tol)

	for k := range m - 1 {
		jIdx := c.chain[k]
		nextIdx := c.chain[k+1]

		pCur := math3d.Vec3{X: ctx.worldMat[jIdx][12], Y: ctx.worldMat[jIdx][13], Z: ctx.worldMat[jIdx][14]}
		pNext := math3d.Vec3{X: ctx.worldMat[nextIdx][12], Y: ctx.worldMat[nextIdx][13], Z: ctx.worldMat[nextIdx][14]}
		curDir := pNext.Sub(pCur)
		wantDir := c.pts[k+1].Sub(pCur)
		if curDir.LenSq() < 1e-12 || wantDir.LenSq() < 1e-12 {
			continue
		}

		parentRot := ctx.parentWorldRot(jIdx)
		fallback := arbitraryPerpendicular(curDir.Norm())
		if c.limits[k].hasAxis {
			fallback = parentRot.Mul(rig.restLocal[jIdx].Rot).RotateVec3(c.limits[k].axis)
		}
		newLocal := aimJointLocal(parentRot, sanitizeQuat(pose.Joints[jIdx].Rot), curDir, wantDir, fallback)
		if c.limits[k].hasLimit {
			newLocal = clampJointLimit(sanitizeQuat(newLocal), rig.restLocal[jIdx].Rot, c.limits[k])
		}
		pose.Joints[jIdx].Rot = newLocal
		c.updateChainFK(pose, ctx, k)
	}
}

func (c *ChainIK) applyCCD(pose *Pose, ctx *ModifierContext, target math3d.Vec3, iters int, tol float32) {
	m := len(c.chain)
	rig := ctx.rig
	tipIdx := c.chain[m-1]

	// Enforce existing limits upfront so even a 0-move step never leaves a bone
	// outside its configured JointLimit.
	for k := range m - 1 {
		if !c.limits[k].hasLimit {
			continue
		}
		jIdx := c.chain[k]
		clamped := clampJointLimit(sanitizeQuat(pose.Joints[jIdx].Rot), rig.restLocal[jIdx].Rot, c.limits[k])
		pose.Joints[jIdx].Rot = clamped
	}
	c.updateChainFK(pose, ctx, 0)

	var totalLen float32
	for k := range m {
		mat := ctx.worldMat[c.chain[k]]
		c.pts[k] = math3d.Vec3{X: mat[12], Y: mat[13], Z: mat[14]}
		if k > 0 {
			totalLen += c.pts[k].Dist(c.pts[k-1])
		}
	}
	if totalLen < 1e-7 {
		return
	}

	// Break collinearity singularity if target is inside reach along a straight chain.
	if m >= 3 && c.pts[0].Dist(target) < totalLen-1e-6 && c.pts[m-1].Dist(target) > tol && isChainCollinear(c.pts, target) {
		axis := c.pts[m-1].Sub(c.pts[0])
		if axis.LenSq() < 1e-12 {
			axis = math3d.Vec3Up()
		} else {
			axis = axis.Norm()
		}
		jIdx := c.chain[1]
		nudgeAxis := arbitraryPerpendicular(axis)
		if c.limits[1].hasAxis {
			nudgeAxis = ctx.worldRot[jIdx].RotateVec3(c.limits[1].axis).Norm()
		}
		deltaWorld := math3d.QuatFromAxisAngle(nudgeAxis, 0.1)
		parentRot := ctx.parentWorldRot(jIdx)
		localRot := sanitizeQuat(pose.Joints[jIdx].Rot)
		newLocal := parentRot.Inverse().Mul(deltaWorld).Mul(parentRot).Mul(localRot).Norm()
		if c.limits[1].hasLimit {
			newLocal = clampJointLimit(sanitizeQuat(newLocal), rig.restLocal[jIdx].Rot, c.limits[1])
		}
		pose.Joints[jIdx].Rot = newLocal
		c.updateChainFK(pose, ctx, 1)
	}

	for range iters {
		tipPos := math3d.Vec3{X: ctx.worldMat[tipIdx][12], Y: ctx.worldMat[tipIdx][13], Z: ctx.worldMat[tipIdx][14]}
		if tipPos.Dist(target) <= tol {
			break
		}
		for k := m - 2; k >= 0; k-- {
			jIdx := c.chain[k]
			pivot := math3d.Vec3{X: ctx.worldMat[jIdx][12], Y: ctx.worldMat[jIdx][13], Z: ctx.worldMat[jIdx][14]}
			tipPos = math3d.Vec3{X: ctx.worldMat[tipIdx][12], Y: ctx.worldMat[tipIdx][13], Z: ctx.worldMat[tipIdx][14]}

			toEnd := tipPos.Sub(pivot)
			toTarget := target.Sub(pivot)
			if toEnd.LenSq() < 1e-12 || toTarget.LenSq() < 1e-12 {
				continue
			}

			parentRot := ctx.parentWorldRot(jIdx)
			fallback := arbitraryPerpendicular(toEnd.Norm())
			if c.limits[k].hasAxis {
				fallback = parentRot.Mul(rig.restLocal[jIdx].Rot).RotateVec3(c.limits[k].axis)
			}
			newLocal := aimJointLocal(parentRot, sanitizeQuat(pose.Joints[jIdx].Rot), toEnd, toTarget, fallback)
			if c.limits[k].hasLimit {
				newLocal = clampJointLimit(sanitizeQuat(newLocal), rig.restLocal[jIdx].Rot, c.limits[k])
			}
			pose.Joints[jIdx].Rot = newLocal
			c.updateChainFK(pose, ctx, k)

			tipPos = math3d.Vec3{X: ctx.worldMat[tipIdx][12], Y: ctx.worldMat[tipIdx][13], Z: ctx.worldMat[tipIdx][14]}
			if tipPos.Dist(target) <= tol {
				return
			}
		}
	}
}

func clampJointLimit(localRot, restRot math3d.Quat, lim resolvedLimit) math3d.Quat {
	if !lim.hasLimit {
		return localRot
	}
	rel := restRot.Inverse().Mul(localRot).Norm()
	if rel.W < 0 {
		rel = math3d.Quat{X: -rel.X, Y: -rel.Y, Z: -rel.Z, W: -rel.W}
	}

	if lim.hasAxis {
		axis := lim.axis
		v := math3d.Vec3{X: rel.X, Y: rel.Y, Z: rel.Z}
		proj := v.Dot(axis)
		twist := math3d.Quat{X: axis.X * proj, Y: axis.Y * proj, Z: axis.Z * proj, W: rel.W}
		var angle float32
		if twist.LenSq() > 1e-12 {
			twist = twist.Norm()
			sinHalf := twist.X*axis.X + twist.Y*axis.Y + twist.Z*axis.Z
			angle = 2 * float32(math.Atan2(float64(sinHalf), float64(twist.W)))
		}
		clamped := clampAngleOnCircle(angle, lim.minAngle, lim.maxAngle)
		return restRot.Mul(math3d.QuatFromAxisAngle(axis, clamped)).Norm()
	}

	v := math3d.Vec3{X: rel.X, Y: rel.Y, Z: rel.Z}
	sinHalf := v.Len()
	angle := 2 * float32(math.Atan2(float64(sinHalf), float64(rel.W)))
	minA := lim.minAngle
	if minA < 0 {
		minA = 0
	}
	maxA := lim.maxAngle
	if maxA < minA {
		maxA = minA
	}
	if angle >= minA && angle <= maxA {
		return localRot
	}
	clamped := math3d.Clamp(angle, minA, maxA)
	var axis math3d.Vec3
	if sinHalf > 1e-7 {
		axis = v.Scale(1 / sinHalf)
	} else {
		axis = math3d.Vec3Right()
	}
	return restRot.Mul(math3d.QuatFromAxisAngle(axis, clamped)).Norm()
}

// ClampJointLimit clamps localRot, measured from restRot, to lim exactly as ChainIK clamps its joints: a hinge about lim.Axis to [MinAngle, MaxAngle] radians when Axis is non-zero, or with a zero Axis a swing cone in [max(0, MinAngle), MaxAngle]. lim.Bone is ignored; non-finite MinAngle or MaxAngle defaults to 0 (NaN min), π (NaN max) or ±π (±Inf), reversed bounds are swapped, and angles are clamped to [-π, π].
func ClampJointLimit(localRot, restRot math3d.Quat, lim JointLimit) math3d.Quat {
	return clampJointLimit(sanitizeQuat(localRot), sanitizeQuat(restRot), resolveJointLimit(lim))
}

// RayFunc casts a world-space ray segment from from to to and returns the hit
// position, surface normal, and whether a surface was hit.
type RayFunc func(from, to math3d.Vec3) (hit, normal math3d.Vec3, ok bool)

// FootConfig configures one foot/leg chain inside a multi-foot FootPlacement.
type FootConfig struct {
	// Foot names the ankle/foot tip bone.
	Foot string
	// UpperLeg optionally names the thigh/hip bone. If empty, inferred as the
	// grandparent of Foot in the rig.
	UpperLeg string
	// LowerLeg optionally names the shin/knee bone. If empty, inferred as the
	// parent of Foot in the rig.
	LowerLeg string
	// PoleBone optionally names the knee pole bone.
	PoleBone string
	// FootHeight is the vertical offset from ground surface to the Foot bone
	// pivot. When zero, FootPlacement.FootHeight is used.
	FootHeight float32
}

type boundFoot struct {
	footIdx    int
	lowerIdx   int
	upperIdx   int
	poleIdx    int
	footHeight float32
	hasTwoBone bool

	// Per-step scratch fields (reused, zero allocations).
	hit         bool
	targetPos   math3d.Vec3
	normal      math3d.Vec3
	deltaY      float32
	preWorldRot math3d.Quat
}

// FootPlacement adapts a character's pelvis height, legs, and feet to uneven
// ground (stairs, slopes, ledges) using a caller-provided Ray callback, with no
// dependency on physics3d.
type FootPlacement struct {
	// Foot names a single foot bone. For multi-foot characters sharing one
	// pelvis offset, populate Feet (if both are set, Foot is evaluated first).
	Foot string
	// Feet configures multiple foot chains sharing one pelvis adjustment.
	Feet []FootConfig
	// Pelvis names the pelvis/hips bone to raise or lower. If empty, it is
	// inferred from the parent of the leg root bone(s).
	Pelvis string
	// UpperLeg and LowerLeg optionally specify the two-bone chain for Foot.
	// If empty, they are inferred as grandparent and parent of Foot.
	UpperLeg string
	LowerLeg string
	// PoleBone optionally names the knee pole bone for Foot.
	PoleBone string

	// Ray casts a world-space segment from above each foot to below it and
	// returns (hitPoint, surfaceNormal, hit).
	Ray RayFunc

	// RayUp is the distance above the animated foot where the ray begins.
	// Defaults to 0.5 when <= 0.
	RayUp float32
	// RayDown is the distance below the animated foot that the ray extends.
	// Defaults to 0.5 when <= 0.
	RayDown float32
	// FootHeight is the default vertical offset from the ground surface to the
	// foot bone pivot.
	FootHeight float32
	// MaxPelvisOffset limits how far the pelvis shifts vertically (world units).
	// Defaults to 0.5 when <= 0.
	MaxPelvisOffset float32
	// MaxFootTilt limits how far each foot tilts to match the surface normal
	// (radians). Defaults to 0.7 (~40 degrees) when <= 0.
	MaxFootTilt float32
	// Up is the world up direction. Defaults to math3d.Vec3Up() when zero.
	Up math3d.Vec3

	pelvisIdx int
	feet      []boundFoot
	upDir     math3d.Vec3
}

func (fp *FootPlacement) bind(rig *Rig) {
	fp.pelvisIdx = -1
	fp.feet = nil

	up := fp.Up
	if !up.IsFinite() || up.LenSq() < 1e-12 {
		up = math3d.Vec3Up()
	} else {
		up = up.Norm()
	}
	fp.upDir = up

	if rig == nil {
		return
	}

	addFoot := func(cfg FootConfig) {
		footIdx, ok := rig.BoneIndex(cfg.Foot)
		if !ok {
			return
		}
		lowerIdx := -1
		if cfg.LowerLeg != "" {
			if idx, ok := rig.BoneIndex(cfg.LowerLeg); ok {
				lowerIdx = idx
			}
		} else {
			lowerIdx = rig.Parent(footIdx)
		}
		upperIdx := -1
		if cfg.UpperLeg != "" {
			if idx, ok := rig.BoneIndex(cfg.UpperLeg); ok {
				upperIdx = idx
			}
		} else if lowerIdx >= 0 {
			upperIdx = rig.Parent(lowerIdx)
		}
		poleIdx := -1
		if cfg.PoleBone != "" {
			if idx, ok := rig.BoneIndex(cfg.PoleBone); ok {
				poleIdx = idx
			}
		}
		hasTwoBone := upperIdx >= 0 && lowerIdx >= 0 &&
			rig.IsDescendant(upperIdx, lowerIdx) &&
			rig.IsDescendant(lowerIdx, footIdx)

		fh := cfg.FootHeight
		if fh == 0 {
			fh = fp.FootHeight
		}
		if !isFiniteFloat32(fh) {
			fh = 0
		}

		fp.feet = append(fp.feet, boundFoot{
			footIdx:    footIdx,
			lowerIdx:   lowerIdx,
			upperIdx:   upperIdx,
			poleIdx:    poleIdx,
			footHeight: fh,
			hasTwoBone: hasTwoBone,
		})
	}

	if fp.Foot != "" {
		addFoot(FootConfig{
			Foot:       fp.Foot,
			UpperLeg:   fp.UpperLeg,
			LowerLeg:   fp.LowerLeg,
			PoleBone:   fp.PoleBone,
			FootHeight: fp.FootHeight,
		})
	}
	for _, cfg := range fp.Feet {
		addFoot(cfg)
	}

	if fp.Pelvis != "" {
		if idx, ok := rig.BoneIndex(fp.Pelvis); ok {
			fp.pelvisIdx = idx
		}
	} else if len(fp.feet) == 1 {
		f0 := fp.feet[0]
		if f0.upperIdx >= 0 {
			if p := rig.Parent(f0.upperIdx); p >= 0 {
				fp.pelvisIdx = p
			} else {
				fp.pelvisIdx = f0.upperIdx
			}
		} else if f0.lowerIdx >= 0 {
			fp.pelvisIdx = f0.lowerIdx
		}
	} else if len(fp.feet) > 1 {
		// Find the lowest common ancestor of all configured feet so multi-foot
		// rigs share one pelvis bone and disconnected multi-root legs do not
		// shift only a single leg root.
		f0 := fp.feet[0]
		cand := -1
		switch {
		case f0.upperIdx >= 0:
			cand = rig.Parent(f0.upperIdx)
		case f0.lowerIdx >= 0:
			cand = rig.Parent(f0.lowerIdx)
		default:
			cand = rig.Parent(f0.footIdx)
		}
		for cur := cand; cur >= 0; cur = rig.Parent(cur) {
			common := true
			for i := 1; i < len(fp.feet); i++ {
				if !rig.IsDescendant(cur, fp.feet[i].footIdx) {
					common = false
					break
				}
			}
			if common {
				fp.pelvisIdx = cur
				break
			}
		}
	}
}

func (fp *FootPlacement) reset() {}

func (*FootPlacement) fkMaintained() {}

// Apply casts ground rays for each foot, adjusts pelvis height, solves leg IK,
// and aligns each foot's orientation to the ground surface normal.
func (fp *FootPlacement) Apply(pose *Pose, ctx *ModifierContext) {
	if fp == nil || fp.Ray == nil || len(fp.feet) == 0 || pose == nil || ctx == nil {
		return
	}

	rayUp := fp.RayUp
	if !isFiniteFloat32(rayUp) || rayUp <= 0 {
		rayUp = 0.5
	}
	rayDown := fp.RayDown
	if !isFiniteFloat32(rayDown) || rayDown <= 0 {
		rayDown = 0.5
	}
	maxPelvis := fp.MaxPelvisOffset
	if !isFiniteFloat32(maxPelvis) || maxPelvis <= 0 {
		maxPelvis = 0.5
	}
	maxTilt := fp.MaxFootTilt
	if !isFiniteFloat32(maxTilt) || maxTilt <= 0 {
		maxTilt = 0.7
	}
	if maxTilt > math.Pi/2 {
		maxTilt = math.Pi / 2
	}

	up := fp.upDir
	ctx.ensureWorld(pose)

	// Pass 1: cast rays for every bound foot.
	hitCount := 0
	var minDeltaY float32
	for i := range fp.feet {
		f := &fp.feet[i]
		f.hit = false
		if f.footIdx >= len(pose.Joints) {
			continue
		}
		footPos := ctx.WorldPosition(pose, f.footIdx)
		from := footPos.Add(up.Scale(rayUp))
		to := footPos.Sub(up.Scale(rayDown))
		hit, normal, ok := fp.Ray(from, to)
		if !ok || !hit.IsFinite() || !normal.IsFinite() || normal.LenSq() < 1e-12 {
			continue
		}
		normal = normal.Norm()
		if normal.Dot(up) < 0 {
			normal = normal.Neg()
		}
		targetPos := hit.Add(normal.Scale(f.footHeight))
		deltaY := targetPos.Sub(footPos).Dot(up)

		f.hit = true
		f.targetPos = targetPos
		f.normal = normal
		f.deltaY = deltaY
		f.preWorldRot = ctx.worldRot[f.footIdx]

		if hitCount == 0 || deltaY < minDeltaY {
			minDeltaY = deltaY
		}
		hitCount++
	}
	if hitCount == 0 {
		return
	}

	// Pass 2: shift pelvis along world Up so the lowest hitting foot stays
	// reachable without over-extending, and raised steps lift the character.
	if fp.pelvisIdx >= 0 && fp.pelvisIdx < len(pose.Joints) && pose.Joints[fp.pelvisIdx].Pos.IsFinite() {
		pelvisDelta := math3d.Clamp(minDeltaY, -maxPelvis, maxPelvis)
		if math.Abs(float64(pelvisDelta)) > 1e-6 {
			shiftWorld := up.Scale(pelvisDelta)
			parentMat := ctx.parentWorldMat(fp.pelvisIdx)
			if inv, ok := parentMat.Mat3().Inverse(); ok {
				shiftLocal := inv.MulVec3(shiftWorld)
				if shiftLocal.IsFinite() {
					pose.Joints[fp.pelvisIdx].Pos = pose.Joints[fp.pelvisIdx].Pos.Add(shiftLocal)
					ctx.updateSubtreeFK(pose, fp.pelvisIdx)
				}
			}
		}
	}

	// Pass 3: solve two-bone leg IK onto each hit point and align each foot to
	// its ground normal.
	for i := range fp.feet {
		f := &fp.feet[i]
		if !f.hit {
			continue
		}
		if f.hasTwoBone && f.upperIdx < len(pose.Joints) && f.lowerIdx < len(pose.Joints) {
			pole := ctx.WorldPosition(pose, f.lowerIdx)
			if p, ok := ctx.PoleTarget(f.footIdx); ok {
				pole = p
			} else if f.poleIdx >= 0 {
				pole = ctx.WorldPosition(pose, f.poleIdx)
			}
			applyTwoBoneIKIndices(pose, ctx, f.upperIdx, f.lowerIdx, f.footIdx, f.targetPos, pole)
			// Refresh world transforms down the solved leg so foot orientation
			// reads the post-IK parent world rotation.
			ctx.updateSubtreeFK(pose, f.upperIdx)
		}

		// Align the foot's pre-IK world orientation from up toward f.normal
		// (clamped to maxTilt), compensating for the shin's IK rotation so the
		// sole sits flush on flat stairs and slopes alike.
		tiltWorld := quatFromTo(up, f.normal, arbitraryPerpendicular(up))
		tiltWorld = clampQuatAngle(tiltWorld, maxTilt)
		pFootRot := ctx.parentWorldRot(f.footIdx)
		pose.Joints[f.footIdx].Rot = pFootRot.Inverse().Mul(tiltWorld).Mul(f.preWorldRot).Norm()
		ctx.updateSubtreeFK(pose, f.footIdx)
	}
}

func clampQuatAngle(q math3d.Quat, maxAngle float32) math3d.Quat {
	q = q.Norm()
	if q.W < 0 {
		q = math3d.Quat{X: -q.X, Y: -q.Y, Z: -q.Z, W: -q.W}
	}
	v := math3d.Vec3{X: q.X, Y: q.Y, Z: q.Z}
	sinHalf := v.Len()
	if sinHalf < 1e-7 {
		return math3d.QuatIdentity()
	}
	angle := 2 * float32(math.Atan2(float64(sinHalf), float64(q.W)))
	if angle <= maxAngle {
		return q
	}
	return math3d.QuatFromAxisAngle(v.Scale(1/sinHalf), maxAngle)
}

func clampAngleOnCircle(angle, minA, maxA float32) float32 {
	if angle >= minA && angle <= maxA {
		return angle
	}
	dMin := math.Abs(wrapPi(float64(angle) - float64(minA)))
	dMax := math.Abs(wrapPi(float64(angle) - float64(maxA)))
	if dMin <= dMax {
		return minA
	}
	return maxA
}

func wrapPi(a float64) float64 {
	for a > math.Pi {
		a -= 2 * math.Pi
	}
	for a < -math.Pi {
		a += 2 * math.Pi
	}
	return a
}

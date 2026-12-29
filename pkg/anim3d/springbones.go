package anim3d

import (
	"fmt"
	"math"
	"slices"

	"github.com/nsgo-dev/nsgo-game/pkg/gltf"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
)

const (
	springFixedStep   float32 = 1.0 / 60.0
	maxSpringSubsteps         = 8
)

// SpringCollider is a collision volume attached to a bone that constrains
// spring-bone joints. Built-in shapes are SphereCollider, CapsuleCollider, and
// PlaneCollider.
type SpringCollider interface {
	springCollider()
}

// SphereCollider is a sphere attached to Bone (or the model root when Bone is
// empty). When Inside is true, joints are kept inside the sphere rather than
// pushed outside it.
type SphereCollider struct {
	Bone   string
	Offset math3d.Vec3
	Radius float32
	Inside bool
	// Group assigns this collider to a named collider group. When empty, the
	// collider is global and collides with every chain.
	Group string
}

func (SphereCollider) springCollider() {}

// CapsuleCollider is a capsule segment from Offset to Tail in Bone's local
// space (or the model root when Bone is empty). When Inside is true, joints are
// kept inside the capsule rather than pushed outside it.
type CapsuleCollider struct {
	Bone   string
	Offset math3d.Vec3
	Tail   math3d.Vec3
	Radius float32
	Inside bool
	// Group assigns this collider to a named collider group. When empty, the
	// collider is global and collides with every chain.
	Group string
}

func (CapsuleCollider) springCollider() {}

// PlaneCollider is a half-space plane passing through Offset with outward unit
// Normal in Bone's local space (or the model root when Bone is empty). A zero
// Normal defaults to +Y (0, 1, 0).
type PlaneCollider struct {
	Bone   string
	Offset math3d.Vec3
	Normal math3d.Vec3
	// Group assigns this collider to a named collider group. When empty, the
	// collider is global and collides with every chain.
	Group string
}

func (PlaneCollider) springCollider() {}

// SpringJoint configures per-joint secondary-motion parameters within a
// SpringChain.
type SpringJoint struct {
	// Bone names the skeleton joint.
	Bone string
	// Stiffness is the restoring force toward the animated/rest pose (>= 0).
	Stiffness float32
	// Drag is the per-step velocity damping factor in [0, 1].
	Drag float32
	// Gravity is the world-space gravity acceleration vector.
	Gravity math3d.Vec3
	// Radius is the joint's collision hit radius (>= 0).
	Radius float32
	// RotationAxis optionally constrains this joint to hinge around a local-space
	// axis. A zero vector allows unconstrained 3D swing.
	RotationAxis math3d.Vec3
}

// SpringChain describes a named secondary-motion bone chain.
//
// Specify either Root and Tip (expanding every joint along the rig hierarchy
// using the chain-level defaults, optionally refined by per-joint entries in
// Joints) or an explicit ordered Joints slice (as loaded from VRMC_springBone).
type SpringChain struct {
	Name           string
	Root, Tip      string
	Center         string
	Stiffness      float32
	Drag           float32
	Gravity        math3d.Vec3
	Radius         float32
	RotationAxis   math3d.Vec3
	Joints         []SpringJoint
	ColliderGroups []string
}

type springColliderKind uint8

const (
	springColSphere springColliderKind = iota + 1
	springColCapsule
	springColPlane
)

type resolvedSpringCollider struct {
	kind    springColliderKind
	boneIdx int // >= 0 bone index, -1 model root, -2 unresolved (inactive)
	offset  math3d.Vec3
	tail    math3d.Vec3
	normal  math3d.Vec3
	radius  float32
	inside  bool
	group   string
}

type worldSpringCollider struct {
	kind   springColliderKind
	active bool
	inside bool
	p0     math3d.Vec3
	p1     math3d.Vec3
	normal math3d.Vec3
	radius float32
}

type resolvedSpringSegment struct {
	headIdx         int
	tailIdx         int
	tailLocalInHead math3d.Vec3
	boneAxis        math3d.Vec3
	restLen         float32

	stiffness   float32
	drag        float32
	gravity     math3d.Vec3
	hitRadius   float32
	hasRotAxis  bool
	rotAxis     math3d.Vec3
	prevTail    math3d.Vec3
	currTail    math3d.Vec3
	prevStep    float32
	animLocal   math3d.Transform
	initialized bool
}

type resolvedSpringChain struct {
	centerIdx      int // -1 for world space
	segments       []resolvedSpringSegment
	colliderGroups []string
	colliderIdx    []int
}

type springBonesModifier struct {
	s *SpringBones
}

func (m *springBonesModifier) bind(_ *Rig) {}

func (m *springBonesModifier) reset() {
	if m != nil && m.s != nil {
		m.s.Reset()
	}
}

func (m *springBonesModifier) Apply(pose *Pose, ctx *ModifierContext) {
	if m == nil || m.s == nil || pose == nil || ctx == nil {
		return
	}
	m.s.applyInPlace(pose, ctx.ModelWorld(), ctx.DeltaTime())
	ctx.MarkDirty()
}

// SpringBones simulates secondary motion for hair, tails, ears, capes, and
// soft accessories using deterministic fixed-step Verlet integration with
// sphere, capsule, and plane colliders.
//
// All scratch buffers and per-segment state are preallocated so Apply performs
// zero heap allocations per step. The Pose returned by Apply aliases an
// internal buffer owned by SpringBones and remains valid until the next Apply
// call; call Pose.Clone to retain a snapshot. One SpringBones instance is not
// safe for concurrent use.
type SpringBones struct {
	Chains    []SpringChain
	Colliders []SpringCollider

	rig          *Rig
	wind         math3d.Vec3
	chains       []resolvedSpringChain
	colliders    []resolvedSpringCollider
	evalCollider []worldSpringCollider

	outPose    Pose
	worldMat   []math3d.Mat4
	worldRot   []math3d.Quat
	restWorld  []math3d.Mat4
	ancScratch []int

	mod springBonesModifier
}

// NewSpringBones creates a spring-bone simulator bound to rig for chains.
// Unknown bone names or invalid chains are ignored safely without panicking.
func NewSpringBones(rig *Rig, chains ...SpringChain) *SpringBones {
	n := 0
	if rig != nil {
		n = rig.JointCount()
	}
	s := &SpringBones{
		rig:        rig,
		outPose:    Pose{Joints: make([]math3d.Transform, 0, n)},
		worldMat:   make([]math3d.Mat4, n),
		worldRot:   make([]math3d.Quat, n),
		restWorld:  computeRestWorldMatrices(rig),
		ancScratch: make([]int, 0, n),
	}
	s.mod.s = s
	for _, ch := range chains {
		s.AddChain(ch)
	}
	return s
}

// SpringBonesFromGLTF reads VRMC_springBone directly from doc and returns a
// SpringBones simulator bound to doc's skeleton with no intermediate conversion.
//
// When doc carries no VRMC_springBone extension (and no unsupported legacy VRM
// extension), it returns an empty *SpringBones bound to doc's rig. Unsupported
// extension versions (including legacy VRM 0.x) and malformed extension data
// return a clear error.
func SpringBonesFromGLTF(doc *gltf.Document) (*SpringBones, error) {
	if doc == nil {
		return nil, ErrNilDocument
	}
	sb, err := doc.SpringBone()
	if err != nil {
		return nil, err
	}
	if sb == nil {
		rig, err := NewRig(doc, 0)
		if err != nil {
			return nil, err
		}
		return NewSpringBones(rig), nil
	}
	if sb.SpecVersion != gltf.VRMCSpringBoneSpecVersion {
		return nil, fmt.Errorf("anim3d: unsupported %s specVersion %q (supported: %q)", gltf.ExtVRMCSpringBone, sb.SpecVersion, gltf.VRMCSpringBoneSpecVersion)
	}

	rig, err := NewRig(doc, 0)
	if err != nil {
		return nil, err
	}
	s := NewSpringBones(rig)

	// Map each VRM colliderGroup to a unique internal group key so duplicate or
	// empty VRM colliderGroup names never collide with each other or global colliders.
	groupKey := func(gi int) string {
		return fmt.Sprintf("vrmc_group_%d", gi)
	}

	// Register colliders per group so VRM springs only collide with their
	// referenced colliderGroups (and any global colliders added later via AddCollider).
	for gi, grp := range sb.ColliderGroups {
		key := groupKey(gi)
		for _, ci := range grp.Colliders {
			if ci < 0 || ci >= len(sb.Colliders) {
				continue
			}
			c := sb.Colliders[ci]
			boneName := rig.BoneName(c.Node)
			switch c.Shape.Kind {
			case gltf.VRMCColliderSphere:
				sc := SphereCollider{
					Bone:   boneName,
					Offset: c.Shape.Offset,
					Radius: c.Shape.Radius,
					Inside: c.Shape.Inside,
					Group:  key,
				}
				s.addResolvedCollider(sc, c.Node, key)
			case gltf.VRMCColliderCapsule:
				cc := CapsuleCollider{
					Bone:   boneName,
					Offset: c.Shape.Offset,
					Tail:   c.Shape.Tail,
					Radius: c.Shape.Radius,
					Inside: c.Shape.Inside,
					Group:  key,
				}
				s.addResolvedCollider(cc, c.Node, key)
			case gltf.VRMCColliderPlane:
				pc := PlaneCollider{
					Bone:   boneName,
					Offset: c.Shape.Offset,
					Normal: c.Shape.Normal,
					Group:  key,
				}
				s.addResolvedCollider(pc, c.Node, key)
			}
		}
	}

	// Build each spring chain directly from glTF node indices (preserving unnamed nodes too).
	for _, sp := range sb.Springs {
		chain := SpringChain{
			Name:   sp.Name,
			Center: rig.BoneName(sp.Center),
			Joints: make([]SpringJoint, len(sp.Joints)),
		}
		if len(sp.Joints) > 0 {
			chain.Root = rig.BoneName(sp.Joints[0].Node)
			chain.Tip = rig.BoneName(sp.Joints[len(sp.Joints)-1].Node)
			chain.Stiffness = sp.Joints[0].Stiffness
			chain.Drag = sp.Joints[0].DragForce
			chain.Gravity = sp.Joints[0].GravityDir.Scale(sp.Joints[0].GravityPower)
			chain.Radius = sp.Joints[0].HitRadius
		}
		if len(sp.ColliderGroups) > 0 {
			chain.ColliderGroups = make([]string, len(sp.ColliderGroups))
			for j, gi := range sp.ColliderGroups {
				chain.ColliderGroups[j] = groupKey(gi)
			}
		}
		nodeIndices := make([]int, len(sp.Joints))
		for j, jt := range sp.Joints {
			nodeIndices[j] = jt.Node
			chain.Joints[j] = SpringJoint{
				Bone:      rig.BoneName(jt.Node),
				Stiffness: jt.Stiffness,
				Drag:      jt.DragForce,
				Gravity:   jt.GravityDir.Scale(jt.GravityPower),
				Radius:    jt.HitRadius,
			}
		}
		s.Chains = append(s.Chains, cloneSpringChain(chain))
		s.appendResolvedChain(nodeIndices, chain.Joints, sp.Center, chain.ColliderGroups)
	}

	s.rebuildChainColliderIndices()
	return s, nil
}

// Rig returns the skeleton Rig bound to s, or nil.
func (s *SpringBones) Rig() *Rig {
	if s == nil {
		return nil
	}
	return s.rig
}

// AddChain appends a spring-bone chain to s and binds it to s's Rig.
// It does nothing on a nil receiver.
func (s *SpringBones) AddChain(chain SpringChain) {
	if s == nil {
		return
	}
	cloned := cloneSpringChain(chain)
	s.Chains = append(s.Chains, cloned)
	if s.rig == nil {
		return
	}

	centerIdx := -1
	if chain.Center != "" {
		if idx, ok := s.rig.BoneIndex(chain.Center); ok {
			centerIdx = idx
		}
	}

	var nodeIndices []int
	var joints []SpringJoint

	switch {
	case chain.Root != "" && chain.Tip != "":
		indices, ok := s.rig.Chain(chain.Root, chain.Tip)
		if !ok || len(indices) < 2 {
			return
		}
		nodeIndices = indices
		joints = make([]SpringJoint, len(indices))
		overrides := make(map[string]SpringJoint, len(chain.Joints))
		for _, j := range chain.Joints {
			if j.Bone != "" {
				overrides[j.Bone] = j
			}
		}
		for i, idx := range indices {
			name := s.rig.BoneName(idx)
			if ov, ok := overrides[name]; ok {
				joints[i] = ov
			} else {
				joints[i] = SpringJoint{
					Bone:         name,
					Stiffness:    chain.Stiffness,
					Drag:         chain.Drag,
					Gravity:      chain.Gravity,
					Radius:       chain.Radius,
					RotationAxis: chain.RotationAxis,
				}
			}
		}
	case len(chain.Joints) >= 2:
		nodeIndices = make([]int, 0, len(chain.Joints))
		joints = make([]SpringJoint, 0, len(chain.Joints))
		for _, j := range chain.Joints {
			idx, ok := s.rig.BoneIndex(j.Bone)
			if !ok {
				return
			}
			nodeIndices = append(nodeIndices, idx)
			joints = append(joints, j)
		}
	default:
		return
	}

	s.appendResolvedChain(nodeIndices, joints, centerIdx, chain.ColliderGroups)
	s.rebuildChainColliderIndices()
}

// AddCollider adds a SphereCollider, CapsuleCollider, or PlaneCollider.
// Colliders with an empty Group collide with every chain; colliders with a
// non-empty Group collide with chains that list that group in ColliderGroups.
// It does nothing on a nil receiver or nil collider.
func (s *SpringBones) AddCollider(c SpringCollider) {
	if s == nil || c == nil {
		return
	}
	boneIdx := -1
	group := ""
	switch v := c.(type) {
	case SphereCollider:
		group = v.Group
		boneIdx = s.resolveColliderBone(v.Bone)
	case *SphereCollider:
		if v == nil {
			return
		}
		c = *v
		group = v.Group
		boneIdx = s.resolveColliderBone(v.Bone)
	case CapsuleCollider:
		group = v.Group
		boneIdx = s.resolveColliderBone(v.Bone)
	case *CapsuleCollider:
		if v == nil {
			return
		}
		c = *v
		group = v.Group
		boneIdx = s.resolveColliderBone(v.Bone)
	case PlaneCollider:
		group = v.Group
		boneIdx = s.resolveColliderBone(v.Bone)
	case *PlaneCollider:
		if v == nil {
			return
		}
		c = *v
		group = v.Group
		boneIdx = s.resolveColliderBone(v.Bone)
	default:
		return
	}
	s.addResolvedCollider(c, boneIdx, group)
	s.rebuildChainColliderIndices()
}

// AddColliderGroup adds colliders assigned to the named collider group.
// Any collider with an empty Group inherits group.
func (s *SpringBones) AddColliderGroup(group string, colliders ...SpringCollider) {
	if s == nil {
		return
	}
	for _, c := range colliders {
		if c == nil {
			continue
		}
		switch v := c.(type) {
		case SphereCollider:
			if v.Group == "" {
				v.Group = group
			}
			s.AddCollider(v)
		case *SphereCollider:
			if v != nil {
				cp := *v
				if cp.Group == "" {
					cp.Group = group
				}
				s.AddCollider(cp)
			}
		case CapsuleCollider:
			if v.Group == "" {
				v.Group = group
			}
			s.AddCollider(v)
		case *CapsuleCollider:
			if v != nil {
				cp := *v
				if cp.Group == "" {
					cp.Group = group
				}
				s.AddCollider(cp)
			}
		case PlaneCollider:
			if v.Group == "" {
				v.Group = group
			}
			s.AddCollider(v)
		case *PlaneCollider:
			if v != nil {
				cp := *v
				if cp.Group == "" {
					cp.Group = group
				}
				s.AddCollider(cp)
			}
		}
	}
}

// SetWind sets an external world-space wind force applied to every spring joint
// on subsequent steps. Non-finite vectors are ignored.
func (s *SpringBones) SetWind(wind math3d.Vec3) {
	if s == nil || !wind.IsFinite() {
		return
	}
	s.wind = wind
}

// Wind returns the current external world-space wind force vector.
func (s *SpringBones) Wind() math3d.Vec3 {
	if s == nil {
		return math3d.Vec3Zero()
	}
	return s.wind
}

// Reset clears accumulated velocity and simulation state so the next Apply
// starts every chain at rest in the new pose and world transform (for example
// after a character teleport). It does nothing on a nil receiver.
func (s *SpringBones) Reset() {
	if s == nil {
		return
	}
	for ci := range s.chains {
		segs := s.chains[ci].segments
		for si := range segs {
			segs[si].initialized = false
			segs[si].prevTail = math3d.Vec3Zero()
			segs[si].currTail = math3d.Vec3Zero()
			segs[si].prevStep = springFixedStep
		}
	}
}

// Modifier returns a Modifier adapter that runs s inside a ModifierStack.
// ModifierStack.Reset resets s as well.
func (s *SpringBones) Modifier() Modifier {
	if s == nil {
		return nil
	}
	return &s.mod
}

// Apply advances all spring chains by dt seconds under modelWorld and returns
// the resulting Pose without mutating pose.
//
// Apply performs zero heap allocations per step when pose matches the bound
// rig's joint count. The returned Pose aliases an internal buffer owned by s
// until the next Apply call.
func (s *SpringBones) Apply(pose Pose, modelWorld math3d.Mat4, dt float32) Pose {
	if s == nil {
		return pose
	}
	if len(pose.Joints) == 0 {
		return Pose{}
	}
	s.outPose.Joints = append(s.outPose.Joints[:0], pose.Joints...)
	s.outPose.copyMorphs(pose)
	s.outPose.copyPointers(pose)
	s.applyInPlace(&s.outPose, modelWorld, dt)
	return s.outPose
}

func (s *SpringBones) applyInPlace(pose *Pose, modelWorld math3d.Mat4, dt float32) {
	if s == nil || s.rig == nil || pose == nil || len(pose.Joints) == 0 || len(s.chains) == 0 {
		return
	}
	if !isMat4Finite(modelWorld) {
		return
	}
	if !isFiniteFloat32(dt) || dt < 0 {
		dt = 0
	}
	maxDt := float32(maxSpringSubsteps) * springFixedStep
	if dt > maxDt {
		dt = maxDt
	}

	modelRot := extractModelRot(modelWorld)
	s.computeFK(pose, modelWorld, modelRot)

	// Capture each segment's incoming animated local transform before substeps
	// overwrite pose.Joints[headIdx].Rot.
	for ci := range s.chains {
		segs := s.chains[ci].segments
		for si := range segs {
			segs[si].animLocal = poseTransform(pose, s.rig, segs[si].headIdx)
		}
	}

	// Initialize any uninitialized segments from the current animated pose.
	for ci := range s.chains {
		ch := &s.chains[ci]
		_, invCenterMat, _, useCenter := s.centerTransform(ch.centerIdx)
		for si := range ch.segments {
			seg := &ch.segments[si]
			if seg.initialized || seg.restLen <= 1e-6 {
				continue
			}
			headPos := s.worldPos(seg.headIdx)
			tailPos := s.segmentAnimatedTailPos(pose, seg, headPos)
			if useCenter {
				tailPos = invCenterMat.TransformPoint(tailPos)
			}
			if !tailPos.IsFinite() {
				continue
			}
			seg.prevTail = tailPos
			seg.currTail = tailPos
			seg.prevStep = springFixedStep
			seg.initialized = true
		}
	}

	// Evaluate world-space collider geometry from current FK.
	s.updateWorldColliders(modelWorld)

	if dt == 0 {
		// Paused step: apply current spring orientations without integrating.
		s.applyPausedPose(pose, modelWorld, modelRot)
		return
	}

	substeps := 1
	if dt > springFixedStep*1.0001 {
		substeps = int(math.Ceil(float64(dt) / float64(springFixedStep)))
		if substeps > maxSpringSubsteps {
			substeps = maxSpringSubsteps
		}
	}
	h := dt / float32(substeps)

	for range substeps {
		for ci := range s.chains {
			ch := &s.chains[ci]
			centerMat, invCenterMat, invCenterRot, useCenter := s.centerTransform(ch.centerIdx)
			for si := range ch.segments {
				seg := &ch.segments[si]
				if seg.restLen <= 1e-6 {
					continue
				}
				s.stepSegment(pose, modelWorld, modelRot, ch, seg, h, centerMat, invCenterMat, invCenterRot, useCenter)
			}
		}
	}
}

func (s *SpringBones) applyPausedPose(pose *Pose, modelWorld math3d.Mat4, modelRot math3d.Quat) {
	for ci := range s.chains {
		ch := &s.chains[ci]
		centerMat, _, _, useCenter := s.centerTransform(ch.centerIdx)
		for si := range ch.segments {
			seg := &ch.segments[si]
			if seg.restLen <= 1e-6 || !seg.initialized {
				continue
			}
			parentMat, parentRot := s.parentWorld(seg.headIdx, modelWorld, modelRot)
			headLocal := seg.animLocal
			headPos := parentMat.TransformPoint(headLocal.Pos)
			var headAnimMat math3d.Mat4
			if isAffineMat4(parentMat) {
				mulAffineTRSInto(&headAnimMat, &parentMat, &headLocal)
			} else {
				headAnimMat = parentMat.Mul(trsToMat4Fast(headLocal))
			}
			targetWorldRot := fastNormQuat(parentRot.Mul(headLocal.Rot))
			tailAnimPos := s.segmentAnimatedTailPosWithMat(pose, seg, headAnimMat)
			boneVecWorld := tailAnimPos.Sub(headPos)
			boneLen := boneVecWorld.Len()
			if !isFiniteFloat32(boneLen) || boneLen < 1e-6 {
				continue
			}
			targetDirWorld := boneVecWorld.Scale(1 / boneLen)

			currTailWorld := seg.currTail
			if useCenter {
				currTailWorld = centerMat.TransformPoint(currTailWorld)
			}
			diff := currTailWorld.Sub(headPos)
			if !diff.IsFinite() || diff.LenSq() < 1e-12 {
				continue
			}
			newDirWorld := diff.Norm()
			newLocalRot := computeSpringLocalRot(headLocal.Rot, parentRot, targetWorldRot, targetDirWorld, newDirWorld, seg.hasRotAxis, seg.rotAxis)
			s.writeSegmentRotation(pose, modelWorld, modelRot, seg, headLocal, newLocalRot)
		}
	}
}

func (s *SpringBones) stepSegment(
	pose *Pose,
	modelWorld math3d.Mat4,
	modelRot math3d.Quat,
	ch *resolvedSpringChain,
	seg *resolvedSpringSegment,
	h float32,
	centerMat math3d.Mat4,
	invCenterMat math3d.Mat4,
	invCenterRot math3d.Quat,
	useCenter bool,
) {
	parentMat, parentRot := s.parentWorld(seg.headIdx, modelWorld, modelRot)
	headLocal := seg.animLocal
	headPos := parentMat.TransformPoint(headLocal.Pos)
	var headAnimMat math3d.Mat4
	if isAffineMat4(parentMat) {
		mulAffineTRSInto(&headAnimMat, &parentMat, &headLocal)
	} else {
		headAnimMat = parentMat.Mul(trsToMat4Fast(headLocal))
	}
	targetWorldRot := fastNormQuat(parentRot.Mul(headLocal.Rot))

	tailAnimPos := s.segmentAnimatedTailPosWithMat(pose, seg, headAnimMat)
	boneVecWorld := tailAnimPos.Sub(headPos)
	boneLen := boneVecWorld.Len()
	if !isFiniteFloat32(boneLen) || boneLen < 1e-6 {
		return
	}
	targetDirWorld := boneVecWorld.Scale(1 / boneLen)

	headSim := headPos
	targetDirSim := targetDirWorld
	simBoneLen := boneLen
	extForceWorld := seg.gravity.Add(s.wind)
	stiffnessDisp := targetDirWorld.Scale(seg.stiffness * h)
	externalDisp := extForceWorld.Scale(h)
	var axisWorld, axisSim math3d.Vec3
	if seg.hasRotAxis {
		axisWorld = targetWorldRot.RotateVec3(seg.rotAxis).Norm()
		axisSim = axisWorld
	}
	if useCenter {
		headSim = invCenterMat.TransformPoint(headPos)
		tailAnimSim := invCenterMat.TransformPoint(tailAnimPos)
		simVec := tailAnimSim.Sub(headSim)
		simBoneLen = simVec.Len()
		if !isFiniteFloat32(simBoneLen) || simBoneLen < 1e-6 {
			return
		}
		targetDirSim = simVec.Scale(1 / simBoneLen)
		// Transform displacements via invCenterMat so scaled rigs (e.g. 0.01 cm-to-m)
		// preserve identical stiffness and gravity/wind response in center space.
		stiffnessDisp = invCenterMat.TransformDir(stiffnessDisp)
		externalDisp = invCenterMat.TransformDir(externalDisp)
		if seg.hasRotAxis {
			axisSim = invCenterRot.RotateVec3(axisWorld).Norm()
		}
	}

	var damping float32
	switch {
	case seg.drag <= 0:
		damping = 1
	case seg.drag >= 1:
		damping = 0
	case math3d.ApproxEqual(h, springFixedStep, 1e-6):
		damping = 1 - seg.drag
	default:
		damping = float32(math.Pow(float64(1-seg.drag), float64(h*60)))
	}
	velScale := damping
	if seg.prevStep > 1e-6 && !math3d.ApproxEqual(h, seg.prevStep, 1e-6) {
		velScale *= h / seg.prevStep
	}

	inertia := seg.currTail.Sub(seg.prevTail).Scale(velScale)
	nextTail := seg.currTail.Add(inertia).Add(stiffnessDisp).Add(externalDisp)

	// Constrain to bone length and optional local rotation axis.
	nextTail = constrainSpringLength(headSim, nextTail, targetDirSim, simBoneLen)
	if seg.hasRotAxis {
		nextTail = constrainSpringAxis(headSim, nextTail, targetDirSim, axisSim, simBoneLen)
	}

	// Collide against this chain's colliders (in world space for exact metric radii,
	// then convert back to simulation space when center space is active).
	if len(ch.colliderIdx) > 0 {
		nextTailWorld := nextTail
		if useCenter {
			nextTailWorld = centerMat.TransformPoint(nextTail)
		}
		// Early-exit Gauss-Seidel passes resolve multi-collider corners and
		// alternating collider + hinge-axis projections without sinking back in.
		maxPasses := 1
		if len(ch.colliderIdx) > 1 || seg.hasRotAxis {
			maxPasses = 4
		}
		for range maxPasses {
			moved := false
			for _, colIdx := range ch.colliderIdx {
				col := &s.evalCollider[colIdx]
				if !col.active {
					continue
				}
				updated := resolveSpringCollision(headPos, nextTailWorld, targetDirWorld, boneLen, seg.hitRadius, col)
				if updated.DistSq(nextTailWorld) > 1e-12 {
					nextTailWorld = updated
					moved = true
				}
			}
			if seg.hasRotAxis && moved {
				nextTailWorld = constrainSpringAxis(headPos, nextTailWorld, targetDirWorld, axisWorld, boneLen)
			}
			if !moved {
				break
			}
		}
		if useCenter {
			nextTail = invCenterMat.TransformPoint(nextTailWorld)
		} else {
			nextTail = nextTailWorld
		}
		nextTail = constrainSpringLength(headSim, nextTail, targetDirSim, simBoneLen)
		if seg.hasRotAxis {
			nextTail = constrainSpringAxis(headSim, nextTail, targetDirSim, axisSim, simBoneLen)
		}
	}

	if !nextTail.IsFinite() {
		nextTail = headSim.Add(targetDirSim.Scale(simBoneLen))
	}

	seg.prevTail = seg.currTail
	seg.currTail = nextTail
	seg.prevStep = h

	nextTailWorld := nextTail
	if useCenter {
		nextTailWorld = centerMat.TransformPoint(nextTail)
	}
	newVecWorld := nextTailWorld.Sub(headPos)
	newLen := newVecWorld.Len()
	if !isFiniteFloat32(newLen) || newLen < 1e-6 {
		return
	}
	newDirWorld := newVecWorld.Scale(1 / newLen)

	newLocalRot := computeSpringLocalRot(headLocal.Rot, parentRot, targetWorldRot, targetDirWorld, newDirWorld, seg.hasRotAxis, seg.rotAxis)
	s.writeSegmentRotation(pose, modelWorld, modelRot, seg, headLocal, newLocalRot)
}

func (s *SpringBones) writeSegmentRotation(
	pose *Pose,
	modelWorld math3d.Mat4,
	modelRot math3d.Quat,
	seg *resolvedSpringSegment,
	headLocal math3d.Transform,
	newLocalRot math3d.Quat,
) {
	if seg.headIdx >= 0 && seg.headIdx < len(pose.Joints) {
		pose.Joints[seg.headIdx].Rot = newLocalRot
	}
	headLocal.Rot = newLocalRot
	parentMat, parentRot := s.parentWorld(seg.headIdx, modelWorld, modelRot)
	if isAffineMat4(parentMat) {
		mulAffineTRSInto(&s.worldMat[seg.headIdx], &parentMat, &headLocal)
	} else {
		s.worldMat[seg.headIdx] = parentMat.Mul(trsToMat4Fast(headLocal))
	}
	s.worldRot[seg.headIdx] = fastNormQuat(parentRot.Mul(newLocalRot))

	// Update tail (and any skipped intermediate bones between headIdx and tailIdx)
	// so the next segment in the chain sees the updated world transform.
	if seg.tailIdx >= 0 && seg.tailIdx < len(s.worldMat) {
		if s.rig.parents[seg.tailIdx] == seg.headIdx {
			s.updateJointFK(pose, seg.tailIdx, modelWorld, modelRot)
		} else {
			s.ancScratch = s.ancScratch[:0]
			for cur := seg.tailIdx; cur >= 0 && cur != seg.headIdx; cur = s.rig.parents[cur] {
				s.ancScratch = append(s.ancScratch, cur)
			}
			for i := len(s.ancScratch) - 1; i >= 0; i-- {
				s.updateJointFK(pose, s.ancScratch[i], modelWorld, modelRot)
			}
		}
	}
}

func computeSpringLocalRot(
	animLocalRot math3d.Quat,
	parentWorldRot math3d.Quat,
	targetWorldRot math3d.Quat,
	targetDirWorld math3d.Vec3,
	newDirWorld math3d.Vec3,
	hasRotAxis bool,
	rotAxisLocal math3d.Vec3,
) math3d.Quat {
	if hasRotAxis {
		axisWorld := targetWorldRot.RotateVec3(rotAxisLocal).Norm()
		tPerp := targetDirWorld.Sub(axisWorld.Scale(targetDirWorld.Dot(axisWorld)))
		nPerp := newDirWorld.Sub(axisWorld.Scale(newDirWorld.Dot(axisWorld)))
		if tPerp.LenSq() < 1e-12 || nPerp.LenSq() < 1e-12 {
			return sanitizeQuat(animLocalRot)
		}
		tPerp = tPerp.Norm()
		nPerp = nPerp.Norm()
		sinA := tPerp.Cross(nPerp).Dot(axisWorld)
		cosA := math3d.Clamp(tPerp.Dot(nPerp), -1, 1)
		angle := float32(math.Atan2(float64(sinA), float64(cosA)))
		return sanitizeQuat(animLocalRot.Mul(math3d.QuatFromAxisAngle(rotAxisLocal, angle)))
	}

	if targetDirWorld.Dot(newDirWorld) > 1-1e-6 {
		return sanitizeQuat(animLocalRot)
	}
	fallback := arbitraryPerpendicular(targetDirWorld)
	worldDelta := quatFromTo(targetDirWorld, newDirWorld, fallback)
	newWorldRot := worldDelta.Mul(targetWorldRot).Norm()
	return sanitizeQuat(parentWorldRot.Inverse().Mul(newWorldRot))
}

func constrainSpringLength(head, tail, fallbackDir math3d.Vec3, boneLen float32) math3d.Vec3 {
	diff := tail.Sub(head)
	d := diff.Len()
	if !isFiniteFloat32(d) || d < 1e-6 {
		return head.Add(fallbackDir.Scale(boneLen))
	}
	return head.Add(diff.Scale(boneLen / d))
}

func constrainSpringAxis(head, tail, targetDir, axis math3d.Vec3, boneLen float32) math3d.Vec3 {
	dotRest := targetDir.Dot(axis) * boneLen
	perpRestSq := float64(boneLen*boneLen) - float64(dotRest*dotRest)
	if perpRestSq <= 1e-12 {
		return head.Add(targetDir.Scale(boneLen))
	}
	perpRest := float32(math.Sqrt(perpRestSq))
	rel := tail.Sub(head)
	perp := rel.Sub(axis.Scale(rel.Dot(axis)))
	if perp.LenSq() < 1e-12 {
		return head.Add(targetDir.Scale(boneLen))
	}
	return head.Add(axis.Scale(dotRest)).Add(perp.Norm().Scale(perpRest))
}

func resolveSpringCollision(headPos, tailPos, fallbackDir math3d.Vec3, boneLen, hitRadius float32, col *worldSpringCollider) math3d.Vec3 {
	switch col.kind {
	case springColSphere:
		return resolveSphereCollision(headPos, tailPos, fallbackDir, boneLen, hitRadius, col.p0, col.radius, col.inside)
	case springColCapsule:
		seg := col.p1.Sub(col.p0)
		segLenSq := seg.LenSq()
		if segLenSq <= 1e-12 {
			return resolveSphereCollision(headPos, tailPos, fallbackDir, boneLen, hitRadius, col.p0, col.radius, col.inside)
		}
		cur := tailPos
		// Iterate up to 3 times because projecting onto the bone-length sphere
		// can shift the closest point slightly along the capsule axis.
		for range 3 {
			t := math3d.Clamp(cur.Sub(col.p0).Dot(seg)/segLenSq, 0, 1)
			closest := col.p0.Add(seg.Scale(t))
			next := resolveSphereCollision(headPos, cur, fallbackDir, boneLen, hitRadius, closest, col.radius, col.inside)
			if next.DistSq(cur) <= 1e-12 {
				return next
			}
			cur = next
		}
		return cur
	case springColPlane:
		return resolvePlaneCollision(headPos, tailPos, fallbackDir, boneLen, hitRadius, col.p0, col.normal)
	default:
		return tailPos
	}
}

func resolveSphereCollision(headPos, tailPos, fallbackDir math3d.Vec3, boneLen, hitRadius float32, center math3d.Vec3, radius float32, inside bool) math3d.Vec3 {
	if inside {
		maxDist := radius - hitRadius
		if maxDist < 0 {
			maxDist = 0
		}
		diff := tailPos.Sub(center)
		if diff.LenSq() <= maxDist*maxDist {
			return tailPos
		}
		toCenter := center.Sub(headPos)
		d := toCenter.Len()
		if d < 1e-6 {
			// Head is at sphere center; any point at boneLen has fixed distance boneLen.
			return tailPos
		}
		u := toCenter.Scale(1 / d)
		if maxDist <= 1e-6 || d-boneLen >= maxDist {
			return headPos.Add(u.Scale(boneLen))
		}
		// Exact intersection circle of sphere(headPos, boneLen) and sphere(center, maxDist).
		rEff := max(float64(maxDist)-1e-6, 0)
		l64 := float64(boneLen)
		d64 := float64(d)
		a64 := (l64*l64 + d64*d64 - rEff*rEff) / (2 * d64)
		a := math3d.Clamp(float32(a64), -boneLen, boneLen)
		b := float32(math.Sqrt(math.Max(0, l64*l64-float64(a)*float64(a))))
		rel := tailPos.Sub(headPos)
		perp := rel.Sub(u.Scale(rel.Dot(u)))
		if perp.LenSq() < 1e-12 {
			perp = fallbackDir.Sub(u.Scale(fallbackDir.Dot(u)))
			if perp.LenSq() < 1e-12 {
				perp = arbitraryPerpendicular(u)
			} else {
				perp = perp.Norm()
			}
		} else {
			perp = perp.Norm()
		}
		return headPos.Add(u.Scale(a)).Add(perp.Scale(b))
	}

	minDist := radius + hitRadius
	if minDist <= 0 {
		return tailPos
	}
	diff := tailPos.Sub(center)
	if diff.LenSq() >= minDist*minDist {
		return tailPos
	}

	toCenter := center.Sub(headPos)
	d := toCenter.Len()
	if d < 1e-6 {
		// Head is at collider center; keep current direction at boneLen.
		return constrainSpringLength(headPos, tailPos, fallbackDir, boneLen)
	}
	u := toCenter.Scale(1 / d)
	if d+boneLen <= minDist {
		// Entire reach sphere is inside collider: push maximally away from center.
		return headPos.Sub(u.Scale(boneLen))
	}
	// Exact intersection circle where |p - headPos| == boneLen and |p - center| == minDist.
	rEff := float64(minDist) + 1e-6
	l64 := float64(boneLen)
	d64 := float64(d)
	if d64+l64 <= rEff {
		rEff = float64(minDist)
	}
	a64 := (l64*l64 + d64*d64 - rEff*rEff) / (2 * d64)
	a := math3d.Clamp(float32(a64), -boneLen, boneLen)
	b := float32(math.Sqrt(math.Max(0, l64*l64-float64(a)*float64(a))))
	rel := tailPos.Sub(headPos)
	perp := rel.Sub(u.Scale(rel.Dot(u)))
	if perp.LenSq() < 1e-12 {
		perp = fallbackDir.Sub(u.Scale(fallbackDir.Dot(u)))
		if perp.LenSq() < 1e-12 {
			perp = arbitraryPerpendicular(u)
		} else {
			perp = perp.Norm()
		}
	} else {
		perp = perp.Norm()
	}
	return headPos.Add(u.Scale(a)).Add(perp.Scale(b))
}

func resolvePlaneCollision(headPos, tailPos, fallbackDir math3d.Vec3, boneLen, hitRadius float32, p0, normal math3d.Vec3) math3d.Vec3 {
	dist := tailPos.Sub(p0).Dot(normal)
	if dist >= hitRadius {
		return tailPos
	}
	headDist := headPos.Sub(p0).Dot(normal)
	if headDist+boneLen <= hitRadius {
		return headPos.Add(normal.Scale(boneLen))
	}
	targetHeight := hitRadius + 1e-6
	if headDist+boneLen <= targetHeight {
		targetHeight = hitRadius
	}
	a := math3d.Clamp(targetHeight-headDist, -boneLen, boneLen)
	b := float32(math.Sqrt(math.Max(0, float64(boneLen*boneLen)-float64(a*a))))
	rel := tailPos.Sub(headPos)
	perp := rel.Sub(normal.Scale(rel.Dot(normal)))
	if perp.LenSq() < 1e-12 {
		// Try fallbackDir projected onto plane before arbitrary perpendicular.
		perp = fallbackDir.Sub(normal.Scale(fallbackDir.Dot(normal)))
		if perp.LenSq() < 1e-12 {
			perp = arbitraryPerpendicular(normal)
		} else {
			perp = perp.Norm()
		}
	} else {
		perp = perp.Norm()
	}
	return headPos.Add(normal.Scale(a)).Add(perp.Scale(b))
}

func (s *SpringBones) computeFK(pose *Pose, modelWorld math3d.Mat4, modelRot math3d.Quat) {
	if isAffineMat4(modelWorld) {
		parents := s.rig.parents
		worldMat := s.worldMat
		worldRot := s.worldRot
		for _, idx := range s.rig.evalOrder {
			tr := poseTransform(pose, s.rig, idx)
			parent := parents[idx]
			if parent < 0 {
				mulAffineTRSInto(&worldMat[idx], &modelWorld, &tr)
				worldRot[idx] = fastNormQuat(modelRot.Mul(tr.Rot))
			} else {
				mulAffineTRSInto(&worldMat[idx], &worldMat[parent], &tr)
				worldRot[idx] = fastNormQuat(worldRot[parent].Mul(tr.Rot))
			}
		}
		return
	}
	for _, idx := range s.rig.evalOrder {
		s.updateJointFK(pose, idx, modelWorld, modelRot)
	}
}

func (s *SpringBones) updateJointFK(pose *Pose, idx int, modelWorld math3d.Mat4, modelRot math3d.Quat) {
	tr := poseTransform(pose, s.rig, idx)
	parent := s.rig.parents[idx]
	if parent < 0 {
		if isAffineMat4(modelWorld) {
			mulAffineTRSInto(&s.worldMat[idx], &modelWorld, &tr)
		} else {
			s.worldMat[idx] = modelWorld.Mul(trsToMat4Fast(tr))
		}
		s.worldRot[idx] = fastNormQuat(modelRot.Mul(tr.Rot))
	} else {
		if isAffineMat4(s.worldMat[parent]) {
			mulAffineTRSInto(&s.worldMat[idx], &s.worldMat[parent], &tr)
		} else {
			s.worldMat[idx] = s.worldMat[parent].Mul(trsToMat4Fast(tr))
		}
		s.worldRot[idx] = fastNormQuat(s.worldRot[parent].Mul(tr.Rot))
	}
}

func (s *SpringBones) parentWorld(idx int, modelWorld math3d.Mat4, modelRot math3d.Quat) (math3d.Mat4, math3d.Quat) {
	parent := s.rig.parents[idx]
	if parent < 0 {
		return modelWorld, modelRot
	}
	return s.worldMat[parent], s.worldRot[parent]
}

func (s *SpringBones) worldPos(idx int) math3d.Vec3 {
	m := s.worldMat[idx]
	return math3d.Vec3{X: m[12], Y: m[13], Z: m[14]}
}

func (s *SpringBones) segmentAnimatedTailPos(pose *Pose, seg *resolvedSpringSegment, headPos math3d.Vec3) math3d.Vec3 {
	if seg.headIdx >= 0 && seg.headIdx < len(s.worldMat) {
		return s.segmentAnimatedTailPosWithMat(pose, seg, s.worldMat[seg.headIdx])
	}
	return headPos.Add(seg.tailLocalInHead)
}

func (s *SpringBones) segmentAnimatedTailPosWithMat(pose *Pose, seg *resolvedSpringSegment, headWorldMat math3d.Mat4) math3d.Vec3 {
	localOff := seg.tailLocalInHead
	if s.rig.parents[seg.tailIdx] == seg.headIdx && pose != nil && seg.tailIdx < len(pose.Joints) {
		p := pose.Joints[seg.tailIdx].Pos
		if p.IsFinite() && p.LenSq() > 1e-12 {
			localOff = p
		}
	}
	return headWorldMat.TransformPoint(localOff)
}

func (s *SpringBones) centerTransform(centerIdx int) (centerMat, invCenterMat math3d.Mat4, invCenterRot math3d.Quat, ok bool) {
	if centerIdx < 0 || centerIdx >= len(s.worldMat) {
		return math3d.Mat4Identity(), math3d.Mat4Identity(), math3d.QuatIdentity(), false
	}
	cm := s.worldMat[centerIdx]
	inv, valid := cm.Inverse()
	if !valid || !isMat4Finite(inv) {
		return math3d.Mat4Identity(), math3d.Mat4Identity(), math3d.QuatIdentity(), false
	}
	return cm, inv, s.worldRot[centerIdx].Inverse(), true
}

func (s *SpringBones) updateWorldColliders(modelWorld math3d.Mat4) {
	for i := range s.colliders {
		rc := &s.colliders[i]
		wc := &s.evalCollider[i]
		wc.kind = rc.kind
		wc.inside = rc.inside
		wc.active = false

		if rc.boneIdx == -2 {
			continue
		}
		m := modelWorld
		if rc.boneIdx >= 0 && rc.boneIdx < len(s.worldMat) {
			m = s.worldMat[rc.boneIdx]
		}
		if !isMat4Finite(m) {
			continue
		}
		scale := maxMat4AxisScale(m)
		if !isFiniteFloat32(scale) || scale < 1e-6 {
			continue
		}

		switch rc.kind {
		case springColSphere:
			wc.p0 = m.TransformPoint(rc.offset)
			wc.radius = rc.radius * scale
			wc.active = wc.p0.IsFinite() && isFiniteFloat32(wc.radius)
		case springColCapsule:
			wc.p0 = m.TransformPoint(rc.offset)
			wc.p1 = m.TransformPoint(rc.tail)
			wc.radius = rc.radius * scale
			wc.active = wc.p0.IsFinite() && wc.p1.IsFinite() && isFiniteFloat32(wc.radius)
		case springColPlane:
			wc.p0 = m.TransformPoint(rc.offset)
			var n math3d.Vec3
			if nm, ok := math3d.NormalMatrix(m); ok {
				n = nm.MulVec3(rc.normal)
			} else {
				n = m.TransformDir(rc.normal)
			}
			if n.LenSq() < 1e-12 || !n.IsFinite() {
				continue
			}
			wc.normal = n.Norm()
			wc.active = wc.p0.IsFinite() && wc.normal.IsFinite()
		}
	}
}

func (s *SpringBones) resolveColliderBone(bone string) int {
	if bone == "" {
		return -1
	}
	if s.rig == nil {
		return -2
	}
	if idx, ok := s.rig.BoneIndex(bone); ok {
		return idx
	}
	return -2
}

func (s *SpringBones) addResolvedCollider(c SpringCollider, boneIdx int, group string) {
	s.Colliders = append(s.Colliders, c)
	var rc resolvedSpringCollider
	rc.boneIdx = boneIdx
	rc.group = group
	switch v := c.(type) {
	case SphereCollider:
		rc.kind = springColSphere
		rc.offset = sanitizeVec3(v.Offset)
		rc.radius = sanitizeNonNeg(v.Radius)
		rc.inside = v.Inside
	case CapsuleCollider:
		rc.kind = springColCapsule
		rc.offset = sanitizeVec3(v.Offset)
		rc.tail = sanitizeVec3(v.Tail)
		rc.radius = sanitizeNonNeg(v.Radius)
		rc.inside = v.Inside
	case PlaneCollider:
		rc.kind = springColPlane
		rc.offset = sanitizeVec3(v.Offset)
		n := sanitizeVec3(v.Normal)
		if n.LenSq() < 1e-12 {
			n = math3d.Vec3{Y: 1}
		} else {
			n = n.Norm()
		}
		rc.normal = n
	default:
		return
	}
	s.colliders = append(s.colliders, rc)
	s.evalCollider = append(s.evalCollider, worldSpringCollider{})
}

func (s *SpringBones) appendResolvedChain(nodeIndices []int, joints []SpringJoint, centerIdx int, colliderGroups []string) {
	if s.rig == nil || len(nodeIndices) < 2 {
		return
	}
	segs := make([]resolvedSpringSegment, 0, len(nodeIndices)-1)
	for i := 0; i+1 < len(nodeIndices); i++ {
		headIdx := nodeIndices[i]
		tailIdx := nodeIndices[i+1]
		if headIdx < 0 || headIdx >= len(s.restWorld) || tailIdx < 0 || tailIdx >= len(s.restWorld) || !s.isDescendant(headIdx, tailIdx) {
			return
		}
		var tailLocal math3d.Vec3
		if s.rig.parents[tailIdx] == headIdx {
			tailLocal = s.rig.restLocal[tailIdx].Pos
		} else if invHead, ok := s.restWorld[headIdx].Inverse(); ok {
			tw := s.restWorld[tailIdx]
			tailLocal = invHead.TransformPoint(math3d.Vec3{X: tw[12], Y: tw[13], Z: tw[14]})
		}
		restLen := tailLocal.Len()
		var boneAxis math3d.Vec3
		if isFiniteFloat32(restLen) && restLen > 1e-6 {
			boneAxis = tailLocal.Scale(1 / restLen)
		} else {
			restLen = 0
		}

		jt := joints[i]
		rotAxis := sanitizeVec3(jt.RotationAxis)
		hasRotAxis := rotAxis.LenSq() > 1e-12
		if hasRotAxis {
			rotAxis = rotAxis.Norm()
		}
		segs = append(segs, resolvedSpringSegment{
			headIdx:         headIdx,
			tailIdx:         tailIdx,
			tailLocalInHead: tailLocal,
			boneAxis:        boneAxis,
			restLen:         restLen,
			stiffness:       sanitizeNonNeg(jt.Stiffness),
			drag:            sanitizeUnit(jt.Drag),
			gravity:         sanitizeVec3(jt.Gravity),
			hitRadius:       sanitizeNonNeg(jt.Radius),
			hasRotAxis:      hasRotAxis,
			rotAxis:         rotAxis,
			prevStep:        springFixedStep,
		})
	}
	if len(segs) == 0 {
		return
	}
	s.chains = append(s.chains, resolvedSpringChain{
		centerIdx:      centerIdx,
		segments:       segs,
		colliderGroups: append([]string(nil), colliderGroups...),
	})
}

func (s *SpringBones) isDescendant(ancestor, node int) bool {
	if s.rig == nil || ancestor < 0 || node < 0 || ancestor == node || node >= len(s.rig.parents) {
		return false
	}
	for cur := s.rig.parents[node]; cur >= 0; cur = s.rig.parents[cur] {
		if cur == ancestor {
			return true
		}
	}
	return false
}

func (s *SpringBones) rebuildChainColliderIndices() {
	for ci := range s.chains {
		ch := &s.chains[ci]
		ch.colliderIdx = ch.colliderIdx[:0]
		for colIdx, rc := range s.colliders {
			if rc.group == "" || slices.Contains(ch.colliderGroups, rc.group) {
				ch.colliderIdx = append(ch.colliderIdx, colIdx)
			}
		}
	}
}

func computeRestWorldMatrices(rig *Rig) []math3d.Mat4 {
	if rig == nil {
		return nil
	}
	n := rig.JointCount()
	out := make([]math3d.Mat4, n)
	for _, idx := range rig.evalOrder {
		localMat := rig.restLocal[idx].ToMat4()
		parent := rig.parents[idx]
		if parent < 0 {
			out[idx] = localMat
		} else {
			out[idx] = out[parent].Mul(localMat)
		}
	}
	return out
}

func cloneSpringChain(c SpringChain) SpringChain {
	cp := c
	if len(c.Joints) > 0 {
		cp.Joints = append([]SpringJoint(nil), c.Joints...)
	}
	if len(c.ColliderGroups) > 0 {
		cp.ColliderGroups = append([]string(nil), c.ColliderGroups...)
	}
	return cp
}

func maxMat4AxisScale(m math3d.Mat4) float32 {
	sx := math3d.Vec3{X: m[0], Y: m[1], Z: m[2]}.Len()
	sy := math3d.Vec3{X: m[4], Y: m[5], Z: m[6]}.Len()
	sz := math3d.Vec3{X: m[8], Y: m[9], Z: m[10]}.Len()
	return max(sx, max(sy, sz))
}

func sanitizeVec3(v math3d.Vec3) math3d.Vec3 {
	if !v.IsFinite() {
		return math3d.Vec3Zero()
	}
	return v
}

func sanitizeNonNeg(v float32) float32 {
	if !isFiniteFloat32(v) || v < 0 {
		return 0
	}
	return v
}

func sanitizeUnit(v float32) float32 {
	if !isFiniteFloat32(v) || v < 0 {
		return 0
	}
	if v > 1 {
		return 1
	}
	return v
}

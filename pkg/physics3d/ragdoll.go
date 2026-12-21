package physics3d

import (
	"math"
	"strings"

	"github.com/nsgo-dev/nsgo-game/internal/detmath"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
)

// RagdollMode controls how a Ragdoll's bodies respond to animation vs physics.
type RagdollMode int

const (
	// RagdollKinematic drives bone bodies directly from SyncFromPose,
	// bypassing gravity and physics impulses while remaining collidable.
	RagdollKinematic RagdollMode = iota
	// RagdollDynamic simulates bone bodies under full rigid-body dynamics
	// and skeleton joint constraints with angular drives disabled.
	RagdollDynamic
	// RagdollBlended blends between the animated pose provided to SyncFromPose
	// and the physics simulation using BlendWeight in [0, 1]
	// (0 = pure animation, 1 = pure physics).
	RagdollBlended
	// RagdollActive simulates bone bodies dynamically while driving connecting
	// HingeJoint and SwingTwistJoint angular PD springs (and optional root bone
	// world-space PD springs) toward the animated pose supplied to SyncFromPose,
	// so gravity, collisions, and hit impulses react physically and recover.
	RagdollActive
)

// Default active-ragdoll PD drive parameters used by BuildRagdoll.
const (
	// DefaultRagdollDriveStiffness is the default angular PD spring stiffness
	// (N*m/rad) for RagdollActive bone joints when unspecified on SkeletonJoint.
	DefaultRagdollDriveStiffness float32 = 120.0
	// DefaultRagdollDriveDamping is the default angular PD damping (N*m*s/rad)
	// for RagdollActive bone joints when unspecified on SkeletonJoint.
	DefaultRagdollDriveDamping float32 = 14.0
	// DefaultRagdollRootLinearStiffnessPerKg scales the default root linear PD
	// stiffness (N/m per kg of total ragdoll mass) in RagdollActive mode.
	DefaultRagdollRootLinearStiffnessPerKg float32 = 200.0
	// DefaultRagdollRootLinearDampingPerKg scales the default root linear PD
	// damping (N*s/m per kg of total ragdoll mass) in RagdollActive mode.
	DefaultRagdollRootLinearDampingPerKg float32 = 22.0
	// DefaultRagdollRootAngularStiffnessPerKg scales the default root angular PD
	// stiffness (N*m/rad per kg of total ragdoll mass) in RagdollActive mode.
	DefaultRagdollRootAngularStiffnessPerKg float32 = 20.0
	// DefaultRagdollRootAngularDampingPerKg scales the default root angular PD
	// damping (N*m*s/rad per kg of total ragdoll mass) in RagdollActive mode.
	DefaultRagdollRootAngularDampingPerKg float32 = 2.4
)

// RagdollFacing reports whether a resting ragdoll is lying face-up or face-down.
type RagdollFacing int

const (
	// RagdollFacingUp indicates the character's chest/front faces upward
	// (play a get-up-from-back recovery clip).
	RagdollFacingUp RagdollFacing = iota
	// RagdollFacingDown indicates the character's chest/front faces downward
	// (play a get-up-from-belly recovery clip).
	RagdollFacingDown
)

// RagdollRecoveryOptions configures Ragdoll.RecoveryRootPose.
type RagdollRecoveryOptions struct {
	// RootBone optionally names the root/pelvis bone (defaults to bone 0).
	RootBone string
	// FacingBone optionally names the bone whose LocalForward axis determines
	// face-up vs face-down resting orientation (defaults to RootBone).
	FacingBone string
	// HeadBone optionally names a head or upper-chest bone; when set, the
	// horizontal vector from RootBone to HeadBone determines the character's
	// ground yaw instead of FacingBone's LocalUp axis.
	HeadBone string
	// LocalForward is the bone-local forward direction when standing upright.
	// Defaults to (0, 0, -1) (matching math3d.Vec3Forward) when zero or non-finite.
	LocalForward Vec3
	// LocalUp is the bone-local spine/up direction when standing upright.
	// Defaults to (0, 1, 0) when zero or non-finite.
	LocalUp Vec3
	// WorldUp is the world up axis. Defaults to (0, 1, 0) when zero or non-finite.
	WorldUp Vec3
	// GroundHeight, when non-nil and finite, places RootPos at this coordinate
	// along WorldUp without performing a world raycast.
	GroundHeight *float32
	// RaycastDistance is the downward raycast length below RootBone when
	// GroundHeight is nil and Ragdoll.World is non-nil (defaults to 2.0 m when <= 0).
	RaycastDistance float32
	// RaycastUpOffset lifts the raycast origin along WorldUp above RootBone so a
	// pelvis resting flush on a surface still hits the ground (defaults to 0.5 m when <= 0).
	RaycastUpOffset float32
	// GroundMask filters the downward ground raycast (0 matches all layers).
	GroundMask LayerMask
	// RootHeightOffset adds an optional offset along WorldUp above the detected
	// ground point (for rigs whose root origin sits above the feet).
	RootHeightOffset float32
}

// RagdollRecoveryPose is the ground-aligned upright root transform and resting
// facing computed by Ragdoll.RecoveryRootPose for transitioning smoothly from a
// settled ragdoll back into a get-up animation clip without root teleport pops.
type RagdollRecoveryPose struct {
	// RootPos is the world-space root position aligned on the ground beneath the pelvis.
	RootPos Vec3
	// RootRot is the upright yaw-only world-space root rotation aligned with the
	// character's resting body direction on the ground plane.
	RootRot Quat
	// Yaw is the signed yaw angle in radians around WorldUp.
	Yaw float32
	// Facing reports RagdollFacingUp (lying on back) or RagdollFacingDown (lying on belly).
	Facing RagdollFacing
	// FaceUp is true when Facing == RagdollFacingUp.
	FaceUp bool
	// Grounded is true when GroundHeight was provided or the downward raycast hit a surface.
	Grounded bool
	// GroundNormal is the hit ground surface normal, or WorldUp when GroundHeight was used.
	GroundNormal Vec3
}

// RootTransform returns RootPos and RootRot as a unit-scale math3d.Transform
// ready to place an animated character root before blending out of ragdoll.
func (p RagdollRecoveryPose) RootTransform() math3d.Transform {
	return math3d.Transform{
		Pos:   math3d.Vec3{X: p.RootPos.X, Y: p.RootPos.Y, Z: p.RootPos.Z},
		Rot:   math3d.Quat{X: p.RootRot.X, Y: p.RootRot.Y, Z: p.RootRot.Z, W: p.RootRot.W},
		Scale: math3d.Vec3{X: 1, Y: 1, Z: 1},
	}
}

// SkeletonJoint describes one bone in a skeletal hierarchy used by BuildRagdoll.
type SkeletonJoint struct {
	Name       string
	Parent     int     // parent joint index, or < 0 for root
	LocalPos   Vec3    // joint offset in parent space
	LocalRot   Quat    // joint orientation in parent space (zero => identity)
	Radius     float32 // capsule radius (defaults to 0.08 when <= 0)
	Length     float32 // bone length (defaults to 0.25 when <= 0)
	Mass       float32 // bone mass in kg (defaults to 1.0 when <= 0)
	SwingLimit float32 // optional symmetric cone/hinge swing limit in radians (> 0 enables)
	HingeAxis  Vec3    // optional explicit hinge axis (non-zero selects HingeJoint)
	// Optional asymmetric swing limits in radians for SwingTwistJoint.
	// When any of these four fields is non-zero, they override symmetric SwingLimit
	// on their respective axis (or all four when both axes are specified).
	SwingMin1  float32
	SwingMax1  float32
	SwingMin2  float32
	SwingMax2  float32
	TwistLimit float32 // optional symmetric twist half-angle in radians (> 0 sets [-TwistLimit, +TwistLimit])
	MinTwist   float32 // optional asymmetric lower twist limit in radians
	MaxTwist   float32 // optional asymmetric upper twist limit in radians
	// Optional active-ragdoll angular PD drive overrides for this bone's joint to
	// its parent (<= 0 falls back to Ragdoll.DriveStiffness / DriveDamping / DriveMaxTorque).
	DriveStiffness float32 // angular spring stiffness in N*m/rad
	DriveDamping   float32 // angular damping in N*m*s/rad
	DriveMaxTorque float32 // max drive torque in N*m (<= 0 falls back to Ragdoll.DriveMaxTorque)
	// Group optionally assigns this bone to a named partial-body simulation group
	// controlled via Ragdoll.SetGroupMode (e.g. "upper_body", "left_arm", "legs").
	Group string
}

// Ragdoll manages the rigid bodies and joint constraints generated from a
// skeletal hierarchy, supporting kinematic animation following, dynamic ragdoll
// simulation, animation-to-ragdoll blending, physically powered active ragdolls,
// partial-body per-bone/subtree/group modes, hit impulses, and get-up recovery.
type Ragdoll struct {
	World       *World
	Skeleton    []SkeletonJoint
	Bodies      []*Body
	Joints      []Joint3D
	Mode        RagdollMode
	BlendWeight float32 // [0, 1]: 0 = animated pose, 1 = full physics (used in RagdollBlended)

	// Default active-ragdoll angular PD drive parameters applied to HingeJoint and
	// SwingTwistJoint constraints for bones in RagdollActive mode whose SkeletonJoint
	// leaves the corresponding field <= 0.
	DriveStiffness float32 // angular spring stiffness in N*m/rad
	DriveDamping   float32 // angular damping in N*m*s/rad
	DriveMaxTorque float32 // max drive torque in N*m (<= 0 means unlimited)

	// World-space PD spring parameters for root bones (Parent < 0) in RagdollActive
	// mode. BuildRagdoll scales these with total ragdoll mass so an active ragdoll
	// tracks its animated root while still recoiling physically on impact. Set to 0
	// to leave root bones unpinned, or call SetBoneMode(0, RagdollKinematic) for a
	// rigidly pinned root with dynamic active limbs.
	RootLinearStiffness  float32 // N/m
	RootLinearDamping    float32 // N*s/m
	RootLinearMaxForce   float32 // N (<= 0 means unlimited)
	RootAngularStiffness float32 // N*m/rad
	RootAngularDamping   float32 // N*m*s/rad
	RootAngularMaxTorque float32 // N*m (<= 0 means unlimited)

	localCenterOffsets []Vec3
	animPos            []Vec3
	animRot            []Quat
	hasAnimPose        bool
	boneModes          []RagdollMode
	boneJoints         []Joint3D
	rootDrives         []*SixDOFJoint
	children           [][]int
	nameToIndex        map[string]int
}

// BuildRagdoll spawns per-bone capsule/box bodies and connecting SwingTwistJoint /
// HingeJoint constraints in world matching the skeleton hierarchy rooted at
// (rootPos, rootRot).
//
// The returned Ragdoll starts in RagdollDynamic mode with BlendWeight = 1.
func BuildRagdoll(world *World, joints []SkeletonJoint, rootPos Vec3, rootRot Quat) *Ragdoll {
	r := &Ragdoll{
		World:          world,
		Mode:           RagdollDynamic,
		BlendWeight:    1,
		DriveStiffness: DefaultRagdollDriveStiffness,
		DriveDamping:   DefaultRagdollDriveDamping,
	}
	n := len(joints)
	if world == nil || n == 0 {
		return r
	}

	r.Skeleton = make([]SkeletonJoint, n)
	copy(r.Skeleton, joints)
	r.Bodies = make([]*Body, n)
	r.localCenterOffsets = make([]Vec3, n)
	r.animPos = make([]Vec3, n)
	r.animRot = make([]Quat, n)
	r.boneModes = make([]RagdollMode, n)
	r.boneJoints = make([]Joint3D, n)
	r.rootDrives = make([]*SixDOFJoint, n)
	r.nameToIndex = make(map[string]int, n)
	for i, sj := range r.Skeleton {
		r.boneModes[i] = RagdollDynamic
		if sj.Name != "" {
			if _, exists := r.nameToIndex[sj.Name]; !exists {
				r.nameToIndex[sj.Name] = i
			}
		}
	}

	if !isFiniteVec(rootPos) {
		rootPos = Vec3{}
	}
	if !isFiniteQuat(rootRot) {
		rootRot = QuatIdentity()
	}
	rRot := normalizedQuat(rootRot)

	for i := range r.Skeleton {
		if !isFiniteVec(r.Skeleton[i].LocalPos) {
			r.Skeleton[i].LocalPos = Vec3{}
		}
		if !isFiniteQuat(r.Skeleton[i].LocalRot) {
			r.Skeleton[i].LocalRot = QuatIdentity()
		}
	}

	// 1. Forward kinematics (handles arbitrary parent index ordering safely).
	worldPos := make([]Vec3, n)
	worldRot := make([]Quat, n)
	resolved := make([]uint8, n) // 0=unvisited, 1=visiting, 2=done

	var resolve func(i int)
	resolve = func(i int) {
		if resolved[i] == 2 {
			return
		}
		if resolved[i] == 1 {
			// Cycle guard: fall back to root transform.
			worldRot[i] = rRot
			worldPos[i] = rootPos
			resolved[i] = 2
			return
		}
		resolved[i] = 1
		sj := r.Skeleton[i]
		lRot := normalizedQuat(sj.LocalRot)
		if sj.Parent < 0 || sj.Parent >= n || sj.Parent == i {
			worldRot[i] = rRot.Mul(lRot).Norm()
			worldPos[i] = rootPos.Add(rRot.RotateVec(sj.LocalPos))
		} else {
			resolve(sj.Parent)
			p := sj.Parent
			worldRot[i] = worldRot[p].Mul(lRot).Norm()
			worldPos[i] = worldPos[p].Add(worldRot[p].RotateVec(sj.LocalPos))
		}
		resolved[i] = 2
	}
	for i := range n {
		resolve(i)
		r.animPos[i] = worldPos[i]
		r.animRot[i] = worldRot[i]
	}

	// 2. Count children per joint to pick sensible bone directions and center offsets.
	childIndices := make([][]int, n)
	for i, sj := range r.Skeleton {
		if sj.Parent >= 0 && sj.Parent < n && sj.Parent != i {
			childIndices[sj.Parent] = append(childIndices[sj.Parent], i)
		}
	}
	r.children = childIndices

	boneDirs := make([]Vec3, n)
	bodyPos := make([]Vec3, n)
	var totalMass float32
	for i, sj := range r.Skeleton {
		radius := sj.Radius
		if !isFinite32(radius) || radius <= 0 {
			radius = 0.08
		}
		length := sj.Length
		if !isFinite32(length) || length <= 0 {
			length = 0
			if len(childIndices[i]) == 1 {
				if d := r.Skeleton[childIndices[i][0]].LocalPos.Len(); isFinite32(d) && d > 1e-3 {
					length = d
				}
			}
			if !isFinite32(length) || length <= 0 {
				length = 0.25
			}
		}
		mass := sj.Mass
		if !isFinite32(mass) || mass <= 0 {
			mass = 1.0
		}
		totalMass += mass

		var dir Vec3
		switch {
		case len(childIndices[i]) == 1 && r.Skeleton[childIndices[i][0]].LocalPos.LenSq() > 1e-6:
			dir = r.Skeleton[childIndices[i][0]].LocalPos.Norm()
		case sj.Parent >= 0 && sj.Parent < n && sj.LocalPos.LenSq() > 1e-6:
			dir = normalizedQuat(sj.LocalRot).Conjugate().RotateVec(sj.LocalPos).Norm()
		default:
			dir = Vec3{Y: 1}
		}
		if dir.LenSq() == 0 {
			dir = Vec3{Y: 1}
		}
		boneDirs[i] = dir

		var shape Shape
		var centerOffset Vec3
		if sj.Parent < 0 && len(childIndices[i]) > 1 {
			// Multi-branch root (e.g. pelvis/torso hub): center a compact box at root joint.
			shape = BoxShape(Box{HalfExtents: Vec3{X: radius, Y: max(radius, length*0.5), Z: radius}})
			centerOffset = Vec3{}
		} else {
			halfSeg := float32(length*0.5) - radius
			if halfSeg < 0 {
				halfSeg = 0
			}
			shape = CapsuleShape(Capsule{
				A:      dir.Scale(-halfSeg),
				B:      dir.Scale(halfSeg),
				Radius: radius,
			})
			centerOffset = dir.Scale(length * 0.5)
		}

		r.localCenterOffsets[i] = centerOffset
		bPos := worldPos[i].Add(worldRot[i].RotateVec(centerOffset))
		bodyPos[i] = bPos

		b := NewDynamicBody(shape, bPos, mass)
		b.Tag = sj.Name
		b.Rot = worldRot[i]
		b.LinearDamping = 0.05
		b.AngularDamping = 0.15
		r.Bodies[i] = world.AddBody(b)
	}

	r.RootLinearStiffness = totalMass * DefaultRagdollRootLinearStiffnessPerKg
	r.RootLinearDamping = totalMass * DefaultRagdollRootLinearDampingPerKg
	r.RootAngularStiffness = totalMass * DefaultRagdollRootAngularStiffnessPerKg
	r.RootAngularDamping = totalMass * DefaultRagdollRootAngularDampingPerKg

	// Disable intra-ragdoll self-collisions so overlapping capsules at joints
	// never fight the skeleton constraints.
	for i := 0; i < n; i++ {
		for j := i + 1; j < n; j++ {
			world.IgnoreCollision(r.Bodies[i], r.Bodies[j])
		}
	}

	// 3. Connect each child bone to its parent at the child's world joint pivot.
	for i, sj := range r.Skeleton {
		if sj.Parent < 0 || sj.Parent >= n || sj.Parent == i {
			continue
		}
		p := sj.Parent
		bodyP := r.Bodies[p]
		bodyC := r.Bodies[i]
		pivot := worldPos[i]

		localAnchorP := worldRot[p].Conjugate().RotateVec(pivot.Sub(bodyPos[p]))
		localAnchorC := worldRot[i].Conjugate().RotateVec(pivot.Sub(bodyPos[i]))

		lowerName := strings.ToLower(sj.Name)
		useHinge := sj.HingeAxis.LenSq() > 1e-6 ||
			strings.Contains(lowerName, "knee") ||
			strings.Contains(lowerName, "elbow")

		if useHinge {
			hingeAxis := sj.HingeAxis.Norm()
			if hingeAxis.LenSq() == 0 {
				hingeAxis = Vec3{X: 1}
			}
			hj := NewHingeJoint(bodyP, bodyC, localAnchorP, localAnchorC, hingeAxis)
			// Align B's local axis with the same world axis as A's hinge axis.
			worldAxis := worldRot[p].RotateVec(hingeAxis)
			hj.LocalAxisB = worldRot[i].Conjugate().RotateVec(worldAxis).Norm()
			hj.refInitialized = false
			hj.initReference()
			if sj.SwingLimit > 0 {
				hj.EnableLimits = true
				hj.MinAngle = -sj.SwingLimit
				hj.MaxAngle = sj.SwingLimit
			}
			added := world.AddJoint(hj)
			r.Joints = append(r.Joints, added)
			r.boneJoints[i] = added
		} else {
			worldAxisB := worldRot[i].RotateVec(boneDirs[i])
			twistAxisA := worldRot[p].Conjugate().RotateVec(worldAxisB).Norm()
			st := NewSwingTwistJoint(bodyP, bodyC, localAnchorP, localAnchorC, twistAxisA)

			hasAsym1 := sj.SwingMin1 != 0 || sj.SwingMax1 != 0
			hasAsym2 := sj.SwingMin2 != 0 || sj.SwingMax2 != 0
			if hasAsym1 || hasAsym2 {
				st.EnableSwingLimits = true
				if hasAsym1 {
					st.SwingMin1 = sj.SwingMin1
					st.SwingMax1 = sj.SwingMax1
				} else if sj.SwingLimit > 0 {
					st.SwingMin1 = -sj.SwingLimit
					st.SwingMax1 = sj.SwingLimit
				}
				if hasAsym2 {
					st.SwingMin2 = sj.SwingMin2
					st.SwingMax2 = sj.SwingMax2
				} else if sj.SwingLimit > 0 {
					st.SwingMin2 = -sj.SwingLimit
					st.SwingMax2 = sj.SwingLimit
				}
			} else if sj.SwingLimit > 0 {
				st.EnableSwingLimits = true
				st.SwingMin1 = -sj.SwingLimit
				st.SwingMax1 = sj.SwingLimit
				st.SwingMin2 = -sj.SwingLimit
				st.SwingMax2 = sj.SwingLimit
			}

			switch {
			case sj.MinTwist != 0 || sj.MaxTwist != 0:
				st.EnableTwistLimits = true
				st.MinTwist = sj.MinTwist
				st.MaxTwist = sj.MaxTwist
			case sj.TwistLimit > 0:
				st.EnableTwistLimits = true
				st.MinTwist = -sj.TwistLimit
				st.MaxTwist = sj.TwistLimit
			case st.EnableSwingLimits:
				// Default anatomically plausible twist range when swing limits are enabled
				// so shoulders and hips cannot spin freely around their own bone axis.
				const defaultTwist = float32(math.Pi / 4)
				st.EnableTwistLimits = true
				st.MinTwist = -defaultTwist
				st.MaxTwist = defaultTwist
			}
			added := world.AddJoint(st)
			r.Joints = append(r.Joints, added)
			r.boneJoints[i] = added
		}
	}

	return r
}

func (r *Ragdoll) ensureBoneState() {
	n := len(r.Bodies)
	if len(r.boneModes) < n {
		modes := make([]RagdollMode, n)
		for i := range n {
			if i < len(r.boneModes) {
				modes[i] = r.boneModes[i]
			} else {
				modes[i] = r.Mode
			}
		}
		r.boneModes = modes
	}
	if len(r.rootDrives) < n {
		drives := make([]*SixDOFJoint, n)
		copy(drives, r.rootDrives)
		r.rootDrives = drives
	}
	if len(r.boneJoints) < n {
		bj := make([]Joint3D, n)
		copy(bj, r.boneJoints)
		r.boneJoints = bj
	}
	if len(r.animPos) < n {
		ap := make([]Vec3, n)
		copy(ap, r.animPos)
		r.animPos = ap
	}
	if len(r.animRot) < n {
		ar := make([]Quat, n)
		for i := range n {
			if i < len(r.animRot) {
				ar[i] = r.animRot[i]
			} else {
				ar[i] = QuatIdentity()
			}
		}
		r.animRot = ar
	}
}

func (r *Ragdoll) boneModeAt(idx int) RagdollMode {
	if idx >= 0 && idx < len(r.boneModes) {
		return r.boneModes[idx]
	}
	return r.Mode
}

func (r *Ragdoll) isRootBone(idx int) bool {
	if idx < 0 || idx >= len(r.Skeleton) {
		return true
	}
	p := r.Skeleton[idx].Parent
	return p < 0 || p >= len(r.Skeleton) || p == idx
}

func finiteNonNeg(v float32) float32 {
	if !isFinite32(v) || v <= 0 {
		return 0
	}
	return v
}

func (r *Ragdoll) effectiveDriveParams(boneIdx int) (stiffness, damping, maxTorque float32) {
	var sj SkeletonJoint
	if boneIdx >= 0 && boneIdx < len(r.Skeleton) {
		sj = r.Skeleton[boneIdx]
	}
	stiffness = finiteNonNeg(sj.DriveStiffness)
	if stiffness == 0 {
		stiffness = finiteNonNeg(r.DriveStiffness)
	}
	damping = finiteNonNeg(sj.DriveDamping)
	if damping == 0 {
		damping = finiteNonNeg(r.DriveDamping)
	}
	maxTorque = finiteNonNeg(sj.DriveMaxTorque)
	if maxTorque == 0 {
		maxTorque = finiteNonNeg(r.DriveMaxTorque)
	}
	return stiffness, damping, maxTorque
}

func validRagdollMode(mode RagdollMode) bool {
	return mode >= RagdollKinematic && mode <= RagdollActive
}

func resolveHingeTargetAngle(hj *HingeJoint, rawTarget float32) float32 {
	cur := hj.Angle()
	if !hj.EnableLimits || hj.MinAngle > hj.MaxAngle {
		return cur + wrapPi(rawTarget-cur)
	}
	const twoPi = float32(2 * math.Pi)
	baseTurn := float32(math.Round(float64((cur - rawTarget) / twoPi)))
	found := false
	best := float32(0)
	bestDist := float32(0)
	for delta := -1; delta <= 1; delta++ {
		cand := rawTarget + float32((baseTurn+float32(delta))*twoPi)
		if cand >= hj.MinAngle && cand <= hj.MaxAngle {
			d := abs32(cand - cur)
			if !found || d < bestDist {
				best = cand
				bestDist = d
				found = true
			}
		}
	}
	if found {
		return best
	}
	// Target lies outside [MinAngle, MaxAngle]: clamp to whichever limit stop
	// has smaller circular distance to rawTarget, breaking ties toward cur.
	dMin := abs32(wrapPi(rawTarget - hj.MinAngle))
	dMax := abs32(wrapPi(rawTarget - hj.MaxAngle))
	const tieTol = float32(1e-5)
	if abs32(dMin-dMax) <= tieTol {
		if abs32(hj.MinAngle-cur) <= abs32(hj.MaxAngle-cur) {
			return hj.MinAngle
		}
		return hj.MaxAngle
	}
	if dMin < dMax {
		return hj.MinAngle
	}
	return hj.MaxAngle
}

func (w *World) hasJoint(j Joint3D) bool {
	if w == nil || j == nil {
		return false
	}
	for _, existing := range w.joints {
		if existing == j {
			return true
		}
	}
	return false
}

func (r *Ragdoll) findWorldRootDrive(b *Body) *SixDOFJoint {
	if r == nil || r.World == nil || b == nil {
		return nil
	}
	for _, j := range r.World.joints {
		if sj, ok := j.(*SixDOFJoint); ok && sj.ragdollRootDrive && sj.BodyA == nil && sj.BodyB == b {
			return sj
		}
	}
	return nil
}

func (r *Ragdoll) removeRootDrive(boneIdx int) {
	var b *Body
	if boneIdx >= 0 && boneIdx < len(r.Bodies) {
		b = r.Bodies[boneIdx]
	}
	if boneIdx >= 0 && boneIdx < len(r.rootDrives) && r.rootDrives[boneIdx] != nil {
		if r.World != nil {
			r.World.RemoveJoint(r.rootDrives[boneIdx])
		}
		r.rootDrives[boneIdx] = nil
	}
	// Also clean up any restored ragdoll-owned root SixDOFJoint attached to b
	// that was reallocated by World.Restore.
	if r.World != nil && b != nil {
		for {
			adopted := r.findWorldRootDrive(b)
			if adopted == nil {
				break
			}
			r.World.RemoveJoint(adopted)
		}
	}
}

func (r *Ragdoll) disableBoneJointDrive(boneIdx int) {
	if boneIdx >= 0 && boneIdx < len(r.boneJoints) {
		switch j := r.boneJoints[boneIdx].(type) {
		case *HingeJoint:
			j.DriveStiffness = 0
			j.DriveDamping = 0
			j.DriveMaxTorque = 0
		case *SwingTwistJoint:
			j.DriveStiffness = 0
			j.DriveDamping = 0
			j.DriveMaxTorque = 0
		}
	}
	r.removeRootDrive(boneIdx)
}

func (r *Ragdoll) updateBoneJointDrive(boneIdx int) {
	if boneIdx < 0 || boneIdx >= len(r.Bodies) {
		return
	}
	b := r.Bodies[boneIdx]
	if b == nil {
		return
	}

	if boneIdx < len(r.boneJoints) && r.boneJoints[boneIdx] != nil {
		p := r.Skeleton[boneIdx].Parent
		if p < 0 || p >= len(r.animRot) {
			return
		}
		targetRotP := normalizedQuat(r.animRot[p])
		targetRotC := normalizedQuat(r.animRot[boneIdx])
		stiff, damp, maxT := r.effectiveDriveParams(boneIdx)

		switch j := r.boneJoints[boneIdx].(type) {
		case *HingeJoint:
			j.initReference()
			axA, _ := j.localAxes()
			qRel := targetRotP.Conjugate().Mul(targetRotC).Norm()
			curA := j.refPerpA
			curB := qRel.RotateVec(j.refPerpB)
			curBProj := curB.Sub(axA.Scale(curB.Dot(axA)))
			var rawTarget float32
			if curBProj.LenSq() > 1e-10 {
				curBProj = curBProj.Norm()
				sinA := axA.Dot(curA.Cross(curBProj))
				cosA := curA.Dot(curBProj)
				rawTarget = float32(detmath.Atan2(float64(sinA), float64(cosA)))
			}
			j.DriveTargetAngle = resolveHingeTargetAngle(j, rawTarget)
			j.DriveStiffness = stiff
			j.DriveDamping = damp
			j.DriveMaxTorque = maxT
		case *SwingTwistJoint:
			tA, p1A, p2A, tB, p1B, p2B := j.localFrames()
			qBasisA := quatFromBasis(tA, p1A, p2A)
			qBasisB := quatFromBasis(tB, p1B, p2B)
			qRel := targetRotP.Conjugate().Mul(targetRotC).Norm()
			driveTarget := qRel.Mul(qBasisB).Mul(qBasisA.Conjugate()).Norm()
			if driveTarget.W < 0 {
				driveTarget = Quat{X: -driveTarget.X, Y: -driveTarget.Y, Z: -driveTarget.Z, W: -driveTarget.W}
			}
			j.DriveTargetRot = driveTarget
			j.DriveStiffness = stiff
			j.DriveDamping = damp
			j.DriveMaxTorque = maxT
		}
		return
	}

	if !r.isRootBone(boneIdx) {
		return
	}

	linStiff := finiteNonNeg(r.RootLinearStiffness)
	linDamp := finiteNonNeg(r.RootLinearDamping)
	linMax := finiteNonNeg(r.RootLinearMaxForce)
	angStiff := finiteNonNeg(r.RootAngularStiffness)
	angDamp := finiteNonNeg(r.RootAngularDamping)
	angMax := finiteNonNeg(r.RootAngularMaxTorque)

	if linStiff == 0 && linDamp == 0 && angStiff == 0 && angDamp == 0 {
		r.removeRootDrive(boneIdx)
		return
	}

	rd := r.rootDrives[boneIdx]
	if r.World != nil {
		if rd != nil && !r.World.hasJoint(rd) {
			if adopted := r.findWorldRootDrive(b); adopted != nil {
				rd = adopted
				r.rootDrives[boneIdx] = rd
			} else {
				r.World.AddJoint(rd)
			}
		} else if rd == nil {
			if adopted := r.findWorldRootDrive(b); adopted != nil {
				rd = adopted
				r.rootDrives[boneIdx] = rd
			}
		}
	}
	if rd == nil {
		rd = NewSixDOFJoint(nil, b, Vec3{}, Vec3{})
		rd.ragdollRootDrive = true
		r.rootDrives[boneIdx] = rd
		if r.World != nil {
			r.World.AddJoint(rd)
		}
	}
	rd.ragdollRootDrive = true
	rd.BodyA = nil
	rd.BodyB = b
	targetRot := normalizedQuat(r.animRot[boneIdx])
	targetBodyPos := r.animPos[boneIdx]
	if boneIdx < len(r.localCenterOffsets) {
		targetBodyPos = targetBodyPos.Add(targetRot.RotateVec(r.localCenterOffsets[boneIdx]))
	}
	rd.LocalAnchorA = targetBodyPos
	rd.LocalAnchorB = Vec3{}
	rd.LocalFrameA = targetRot
	rd.LocalFrameB = QuatIdentity()
	rd.refInitialized = true
	for k := range 3 {
		if linStiff > 0 || linDamp > 0 {
			rd.Linear[k] = AxisConfig{
				Mode:      AxisFree,
				Drive:     DrivePosition,
				Stiffness: linStiff,
				Damping:   linDamp,
				TargetPos: 0,
				MaxForce:  linMax,
			}
		} else {
			rd.Linear[k] = AxisConfig{Mode: AxisFree}
		}
		if angStiff > 0 || angDamp > 0 {
			rd.Angular[k] = AxisConfig{
				Mode:      AxisFree,
				Drive:     DrivePosition,
				Stiffness: angStiff,
				Damping:   angDamp,
				TargetPos: 0,
				MaxForce:  angMax,
			}
		} else {
			rd.Angular[k] = AxisConfig{Mode: AxisFree}
		}
	}
}

func (r *Ragdoll) applyBoneMode(boneIdx int, mode RagdollMode) {
	b := r.Bodies[boneIdx]
	if b == nil {
		return
	}
	switch mode {
	case RagdollKinematic:
		b.Kinematic = true
		b.Sleeping = false
		b.Vel = Vec3{}
		b.AngVel = Vec3{}
		r.disableBoneJointDrive(boneIdx)
	case RagdollDynamic:
		b.Kinematic = false
		b.Wake()
		r.disableBoneJointDrive(boneIdx)
	case RagdollBlended:
		b.Kinematic = false
		b.Wake()
		r.disableBoneJointDrive(boneIdx)
	case RagdollActive:
		b.Kinematic = false
		b.Wake()
		r.updateBoneJointDrive(boneIdx)
	}
}

// SetMode switches every bone of the ragdoll to RagdollKinematic,
// RagdollDynamic, RagdollBlended, or RagdollActive. Switching away from
// RagdollActive automatically disables all joint angular drives and removes
// any root world-space spring drives.
func (r *Ragdoll) SetMode(mode RagdollMode) {
	if r == nil || !validRagdollMode(mode) {
		return
	}
	r.Mode = mode
	r.ensureBoneState()
	for i := range r.Bodies {
		r.boneModes[i] = mode
		r.applyBoneMode(i, mode)
	}
}

// BoneMode returns the simulation mode currently assigned to boneIdx, or
// RagdollKinematic when r is nil or boneIdx is out of range.
func (r *Ragdoll) BoneMode(boneIdx int) RagdollMode {
	if r == nil || boneIdx < 0 || boneIdx >= len(r.Bodies) {
		return RagdollKinematic
	}
	return r.boneModeAt(boneIdx)
}

// SetBoneMode sets the simulation mode for a single bone, enabling partial-body
// ragdolls (for example, keeping pelvis and legs RagdollKinematic while a hit
// arm or upper torso simulates in RagdollDynamic or RagdollActive). Returns
// false when r is nil, mode is invalid, or boneIdx is out of range.
func (r *Ragdoll) SetBoneMode(boneIdx int, mode RagdollMode) bool {
	if r == nil || !validRagdollMode(mode) || boneIdx < 0 || boneIdx >= len(r.Bodies) {
		return false
	}
	r.ensureBoneState()
	r.boneModes[boneIdx] = mode
	r.applyBoneMode(boneIdx, mode)
	return true
}

// SetSubtreeMode applies mode to rootBoneIdx and every descendant bone in
// deterministic breadth-first order, returning the number of bones updated.
func (r *Ragdoll) SetSubtreeMode(rootBoneIdx int, mode RagdollMode) int {
	if r == nil || !validRagdollMode(mode) || rootBoneIdx < 0 || rootBoneIdx >= len(r.Bodies) {
		return 0
	}
	r.ensureBoneState()
	n := len(r.Bodies)
	visited := make([]bool, n)
	queue := []int{rootBoneIdx}
	visited[rootBoneIdx] = true
	updated := 0
	for len(queue) > 0 {
		idx := queue[0]
		queue = queue[1:]
		r.boneModes[idx] = mode
		r.applyBoneMode(idx, mode)
		updated++
		if idx < len(r.children) {
			for _, child := range r.children[idx] {
				if child >= 0 && child < n && !visited[child] {
					visited[child] = true
					queue = append(queue, child)
				}
			}
		} else {
			for ci := 0; ci < len(r.Skeleton) && ci < n; ci++ {
				if r.Skeleton[ci].Parent == idx && !visited[ci] {
					visited[ci] = true
					queue = append(queue, ci)
				}
			}
		}
	}
	return updated
}

// SetGroupMode applies mode to every bone whose SkeletonJoint.Group equals
// group, returning the number of matching bones updated.
func (r *Ragdoll) SetGroupMode(group string, mode RagdollMode) int {
	if r == nil || !validRagdollMode(mode) || group == "" || len(r.Bodies) == 0 {
		return 0
	}
	r.ensureBoneState()
	limit := min(len(r.Skeleton), len(r.Bodies))
	updated := 0
	for i := 0; i < limit; i++ {
		if r.Skeleton[i].Group == group {
			r.boneModes[i] = mode
			r.applyBoneMode(i, mode)
			updated++
		}
	}
	return updated
}

// BoneIndex returns the index of the first bone in r.Skeleton named name,
// or -1 when r is nil, name is empty, or no bone matches.
func (r *Ragdoll) BoneIndex(name string) int {
	if r == nil || name == "" {
		return -1
	}
	if r.nameToIndex != nil {
		if idx, ok := r.nameToIndex[name]; ok && idx >= 0 && idx < len(r.Skeleton) && r.Skeleton[idx].Name == name {
			return idx
		}
	}
	for i := range r.Skeleton {
		if r.Skeleton[i].Name == name {
			return i
		}
	}
	return -1
}

// BodyByName returns the rigid body for the bone named name, or nil when not found.
func (r *Ragdoll) BodyByName(name string) *Body {
	idx := r.BoneIndex(name)
	if idx < 0 || idx >= len(r.Bodies) {
		return nil
	}
	return r.Bodies[idx]
}

// ApplyBoneImpulse applies a world-space linear impulse at worldPoint to the
// dynamic bone body at boneIdx, waking the bone and its connected island.
// Returns false without modifying state when boneIdx is out of range, the bone
// is nil/static/kinematic, or impulse/worldPoint contains NaN or Inf.
func (r *Ragdoll) ApplyBoneImpulse(boneIdx int, impulse, worldPoint Vec3) bool {
	if r == nil || boneIdx < 0 || boneIdx >= len(r.Bodies) {
		return false
	}
	b := r.Bodies[boneIdx]
	if b == nil || b.Static || b.Kinematic || b.InvMass <= 0 {
		return false
	}
	if !isFiniteVec(impulse) || !isFiniteVec(worldPoint) {
		return false
	}
	b.ApplyImpulseAtPoint(impulse, worldPoint)
	if r.World != nil {
		r.World.allSleepingStable = false
		r.World.wakeIslandsOf([]*Body{b})
	}
	return true
}

// ApplyBoneImpulseByName looks up bone name and delegates to ApplyBoneImpulse.
func (r *Ragdoll) ApplyBoneImpulseByName(name string, impulse, worldPoint Vec3) bool {
	idx := r.BoneIndex(name)
	if idx < 0 {
		return false
	}
	return r.ApplyBoneImpulse(idx, impulse, worldPoint)
}

// IsSettled reports whether r has at least one dynamic bone body and every
// dynamic bone body in r is either sleeping or moving within linThresh (m/s)
// linearly and angThresh (rad/s) angularly. Returns false when r is nil/empty,
// contains no dynamic bones (all kinematic, static, or nil), thresholds are
// negative or non-finite, or any bone body has non-finite position, rotation,
// or velocity.
func (r *Ragdoll) IsSettled(linThresh, angThresh float32) bool {
	if r == nil || len(r.Bodies) == 0 {
		return false
	}
	if !isFinite32(linThresh) || !isFinite32(angThresh) || linThresh < 0 || angThresh < 0 {
		return false
	}
	linSq := float32(linThresh * linThresh)
	angSq := float32(angThresh * angThresh)
	hasDynamic := false
	for _, b := range r.Bodies {
		if b == nil {
			continue
		}
		if !isFiniteVec(b.Pos) || !isFiniteQuat(b.Rot) || !isFiniteVec(b.Vel) || !isFiniteVec(b.AngVel) {
			return false
		}
		if b.Static || b.Kinematic {
			continue
		}
		hasDynamic = true
		if b.Sleeping {
			continue
		}
		if b.Vel.LenSq() > linSq || b.AngVel.LenSq() > angSq {
			return false
		}
	}
	return hasDynamic
}

// SyncFromPose updates bone bodies and active-ragdoll joint drives from an
// animated world-space pose.
//
// Each bone follows its effective mode (from SetMode / SetBoneMode /
// SetSubtreeMode / SetGroupMode):
//   - RagdollKinematic snaps directly to the animated pose.
//   - RagdollBlended blends between the animated pose and simulated physics pose
//     according to BlendWeight in [0, 1] (0 = pure animation, 1 = pure physics).
//   - RagdollActive updates connecting HingeJoint / SwingTwistJoint angular PD
//     spring targets (and root world-space PD springs) to track the animated pose
//     physically.
//   - RagdollDynamic records the animated pose without overriding physics bodies.
func (r *Ragdoll) SyncFromPose(worldPositions []Vec3, worldRotations []Quat) {
	if r == nil || len(r.Bodies) == 0 {
		return
	}
	count := min(len(r.Bodies), min(len(worldPositions), len(worldRotations)))
	if count == 0 {
		return
	}
	r.ensureBoneState()

	w := clamp32(r.BlendWeight, 0, 1)
	r.hasAnimPose = true

	// Pass 1: record all animated target poses first so RagdollActive relative
	// joint targets see updated parent and child rotations regardless of parent
	// index ordering.
	for i := 0; i < count; i++ {
		if isFiniteVec(worldPositions[i]) {
			r.animPos[i] = worldPositions[i]
		}
		if isFiniteQuat(worldRotations[i]) {
			r.animRot[i] = normalizedQuat(worldRotations[i])
		}
	}

	// Pass 2: apply per-bone pose or joint drive updates.
	for i := 0; i < count; i++ {
		b := r.Bodies[i]
		if b == nil {
			continue
		}
		targetRot := r.animRot[i]
		targetJointPos := r.animPos[i]
		var centerOff Vec3
		if i < len(r.localCenterOffsets) {
			centerOff = r.localCenterOffsets[i]
		}
		targetBodyPos := targetJointPos.Add(targetRot.RotateVec(centerOff))

		switch r.boneModeAt(i) {
		case RagdollKinematic:
			moved := b.Pos.DistSq(targetBodyPos) > 1e-10 || b.Rot.AngleTo(targetRot) > 1e-5
			b.Pos = targetBodyPos
			b.Rot = targetRot
			b.Vel = Vec3{}
			b.AngVel = Vec3{}
			if moved && i < len(r.children) {
				for _, ci := range r.children[i] {
					if ci >= 0 && ci < len(r.Bodies) {
						wakeIfDynamic(r.Bodies[ci])
					}
				}
			}
		case RagdollBlended:
			if w <= 0 {
				b.Pos = targetBodyPos
				b.Rot = targetRot
				b.Vel = Vec3{}
				b.AngVel = Vec3{}
			} else if w < 1 {
				curRot := normalizedQuat(b.Rot)
				curJointPos := b.Pos.Sub(curRot.RotateVec(centerOff))
				blendedJointPos := lerpVec3(targetJointPos, curJointPos, w)
				blendedRot := targetRot.Slerp(curRot, w)
				b.Rot = blendedRot
				b.Pos = blendedJointPos.Add(blendedRot.RotateVec(centerOff))
				b.Vel = b.Vel.Scale(w)
				b.AngVel = b.AngVel.Scale(w)
				b.Wake()
			}
		case RagdollActive:
			r.updateBoneJointDrive(i)
		case RagdollDynamic:
			// Full physics: do not override simulated bodies.
		}
	}
}

// WritePose reads back the current world-space joint positions and rotations
// from the ragdoll's bodies for driving skinned-mesh rendering.
func (r *Ragdoll) WritePose() ([]Vec3, []Quat) {
	if r == nil || len(r.Bodies) == 0 {
		return nil, nil
	}
	n := len(r.Bodies)
	positions := make([]Vec3, n)
	rotations := make([]Quat, n)

	w := clamp32(r.BlendWeight, 0, 1)

	for i, b := range r.Bodies {
		if b == nil {
			rotations[i] = QuatIdentity()
			continue
		}
		if r.boneModeAt(i) == RagdollBlended && r.hasAnimPose && w <= 0 && i < len(r.animPos) && i < len(r.animRot) {
			positions[i] = r.animPos[i]
			rotations[i] = r.animRot[i]
			continue
		}
		rot := QuatIdentity()
		if isFiniteQuat(b.Rot) {
			rot = normalizedQuat(b.Rot)
		}
		rotations[i] = rot
		var centerOff Vec3
		if i < len(r.localCenterOffsets) {
			centerOff = r.localCenterOffsets[i]
		}
		if isFiniteVec(b.Pos) {
			positions[i] = b.Pos.Sub(rot.RotateVec(centerOff))
		}
	}
	return positions, rotations
}

// WriteLocalPose converts the ragdoll's current world-space bone poses into
// parent-local math3d.Transform values relative to the world-space character
// root (rootPos, rootRot). The returned slice matches anim3d.Pose.Joints order
// so callers can crossfade directly into an anim3d animation clip without
// importing anim3d from physics3d.
func (r *Ragdoll) WriteLocalPose(rootPos Vec3, rootRot Quat) []math3d.Transform {
	worldPos, worldRot := r.WritePose()
	n := len(worldPos)
	if n == 0 {
		return nil
	}
	if !isFiniteVec(rootPos) {
		rootPos = Vec3{}
	}
	rRot := QuatIdentity()
	if isFiniteQuat(rootRot) {
		rRot = normalizedQuat(rootRot)
	}
	out := make([]math3d.Transform, n)
	for i := range n {
		parentPos := rootPos
		parentRot := rRot
		if i < len(r.Skeleton) {
			p := r.Skeleton[i].Parent
			if p >= 0 && p < n && p != i {
				parentPos = worldPos[p]
				parentRot = worldRot[p]
			}
		}
		pInv := parentRot.Conjugate()
		lPos := pInv.RotateVec(worldPos[i].Sub(parentPos))
		lRot := pInv.Mul(worldRot[i]).Norm()
		out[i] = math3d.Transform{
			Pos:   math3d.Vec3{X: lPos.X, Y: lPos.Y, Z: lPos.Z},
			Rot:   math3d.Quat{X: lRot.X, Y: lRot.Y, Z: lRot.Z, W: lRot.W},
			Scale: math3d.Vec3{X: 1, Y: 1, Z: 1},
		}
	}
	return out
}

// BlendIntoPose blends the ragdoll's current world-space pose (alpha = 0) into
// the target animated world-space pose (alpha = 1) using linear interpolation
// for positions and shortest-arc Slerp for rotations. Non-finite alpha defaults
// to 0; finite alpha is clamped to [0, 1].
func (r *Ragdoll) BlendIntoPose(targetPositions []Vec3, targetRotations []Quat, alpha float32) ([]Vec3, []Quat) {
	ragPos, ragRot := r.WritePose()
	n := len(ragPos)
	if n == 0 {
		return nil, nil
	}
	if !isFinite32(alpha) {
		alpha = 0
	}
	t := clamp32(alpha, 0, 1)
	if t <= 0 {
		return ragPos, ragRot
	}
	outPos := make([]Vec3, n)
	outRot := make([]Quat, n)
	for i := range n {
		p := ragPos[i]
		q := ragRot[i]
		if i < len(targetPositions) && isFiniteVec(targetPositions[i]) {
			if t >= 1 {
				p = targetPositions[i]
			} else {
				p = lerpVec3(p, targetPositions[i], t)
			}
		}
		if i < len(targetRotations) && isFiniteQuat(targetRotations[i]) {
			tq := normalizedQuat(targetRotations[i])
			if t >= 1 {
				q = tq
			} else {
				q = q.Slerp(tq, t)
			}
		}
		outPos[i] = p
		outRot[i] = q
	}
	return outPos, outRot
}

// BlendIntoLocalPose converts the ragdoll's current world-space pose into
// parent-local transforms relative to (rootPos, rootRot) and blends smoothly
// into targetLocal (such as anim3d.Pose.Joints) by alpha in [0, 1].
// At alpha = 0 the returned pose reproduces the exact resting ragdoll pose with
// zero pop; at alpha = 1 it matches targetLocal.
func (r *Ragdoll) BlendIntoLocalPose(targetLocal []math3d.Transform, rootPos Vec3, rootRot Quat, alpha float32) []math3d.Transform {
	ragLocal := r.WriteLocalPose(rootPos, rootRot)
	n := len(ragLocal)
	if n == 0 {
		return nil
	}
	if !isFinite32(alpha) {
		alpha = 0
	}
	t := clamp32(alpha, 0, 1)
	if t <= 0 {
		return ragLocal
	}
	out := make([]math3d.Transform, n)
	for i := range n {
		a := ragLocal[i]
		if i >= len(targetLocal) {
			out[i] = a
			continue
		}
		b := targetLocal[i]
		aPos := Vec3{X: a.Pos.X, Y: a.Pos.Y, Z: a.Pos.Z}
		bPos := Vec3{X: b.Pos.X, Y: b.Pos.Y, Z: b.Pos.Z}
		if !isFiniteVec(bPos) {
			bPos = aPos
		}
		aRot := normalizedQuat(Quat{X: a.Rot.X, Y: a.Rot.Y, Z: a.Rot.Z, W: a.Rot.W})
		bRotRaw := Quat{X: b.Rot.X, Y: b.Rot.Y, Z: b.Rot.Z, W: b.Rot.W}
		bRot := aRot
		if isFiniteQuat(bRotRaw) {
			bRot = normalizedQuat(bRotRaw)
		}
		aScale := Vec3{X: a.Scale.X, Y: a.Scale.Y, Z: a.Scale.Z}
		bScale := Vec3{X: b.Scale.X, Y: b.Scale.Y, Z: b.Scale.Z}
		if !isFiniteVec(bScale) || bScale == (Vec3{}) {
			bScale = aScale
		}
		var pos, scl Vec3
		var rot Quat
		if t >= 1 {
			pos = bPos
			rot = bRot
			scl = bScale
		} else {
			pos = lerpVec3(aPos, bPos, t)
			rot = aRot.Slerp(bRot, t)
			scl = lerpVec3(aScale, bScale, t)
		}
		out[i] = math3d.Transform{
			Pos:   math3d.Vec3{X: pos.X, Y: pos.Y, Z: pos.Z},
			Rot:   math3d.Quat{X: rot.X, Y: rot.Y, Z: rot.Z, W: rot.W},
			Scale: math3d.Vec3{X: scl.X, Y: scl.Y, Z: scl.Z},
		}
	}
	return out
}

// RecoveryRootPose inspects the ragdoll's resting pose to determine whether the
// character is lying face-up (on its back) or face-down (on its belly), computes
// a ground-aligned upright root position (via opts.GroundHeight or a downward
// raycast in r.World that ignores all ragdoll bodies), and aligns the upright
// root yaw with the character's resting orientation so transitioning into a
// matching get-up animation clip does not pop or spin 180 degrees.
func (r *Ragdoll) RecoveryRootPose(opts RagdollRecoveryOptions) RagdollRecoveryPose {
	worldUp := opts.WorldUp
	if !isFiniteVec(worldUp) || worldUp.LenSq() <= 1e-8 {
		worldUp = Vec3{Y: 1}
	} else {
		worldUp = worldUp.Norm()
	}

	if r == nil || len(r.Bodies) == 0 {
		return RagdollRecoveryPose{
			RootRot:      QuatIdentity(),
			Facing:       RagdollFacingUp,
			FaceUp:       true,
			GroundNormal: worldUp,
		}
	}

	rootIdx := 0
	if opts.RootBone != "" {
		if idx := r.BoneIndex(opts.RootBone); idx >= 0 && idx < len(r.Bodies) {
			rootIdx = idx
		}
	}
	facingIdx := rootIdx
	if opts.FacingBone != "" {
		if idx := r.BoneIndex(opts.FacingBone); idx >= 0 && idx < len(r.Bodies) {
			facingIdx = idx
		}
	}
	headIdx := -1
	if opts.HeadBone != "" {
		if idx := r.BoneIndex(opts.HeadBone); idx >= 0 && idx < len(r.Bodies) {
			headIdx = idx
		}
	}

	rootBody := r.Bodies[rootIdx]
	facingBody := r.Bodies[facingIdx]
	if rootBody == nil || !isFiniteVec(rootBody.Pos) || !isFiniteQuat(rootBody.Rot) {
		return RagdollRecoveryPose{
			RootRot:      QuatIdentity(),
			Facing:       RagdollFacingUp,
			FaceUp:       true,
			GroundNormal: worldUp,
		}
	}
	if facingBody == nil || !isFiniteQuat(facingBody.Rot) {
		facingBody = rootBody
	}

	localFwd := opts.LocalForward
	if !isFiniteVec(localFwd) || localFwd.LenSq() <= 1e-8 {
		localFwd = Vec3{Z: -1}
	} else {
		localFwd = localFwd.Norm()
	}
	localUp := opts.LocalUp
	if !isFiniteVec(localUp) || localUp.LenSq() <= 1e-8 {
		localUp = Vec3{Y: 1}
	} else {
		localUp = localUp.Norm()
	}

	rootRot := normalizedQuat(rootBody.Rot)
	var rootCenterOff Vec3
	if rootIdx < len(r.localCenterOffsets) {
		rootCenterOff = r.localCenterOffsets[rootIdx]
	}
	pelvisPos := rootBody.Pos.Sub(rootRot.RotateVec(rootCenterOff))

	facingRot := normalizedQuat(facingBody.Rot)
	worldFacing := facingRot.RotateVec(localFwd)
	faceUp := worldFacing.Dot(worldUp) >= 0
	facing := RagdollFacingDown
	if faceUp {
		facing = RagdollFacingUp
	}

	// Determine the resting spine direction from pelvis toward head.
	var spineDir Vec3
	if headIdx >= 0 && headIdx < len(r.Bodies) && r.Bodies[headIdx] != nil &&
		isFiniteVec(r.Bodies[headIdx].Pos) && isFiniteQuat(r.Bodies[headIdx].Rot) {
		hb := r.Bodies[headIdx]
		hRot := normalizedQuat(hb.Rot)
		var hOff Vec3
		if headIdx < len(r.localCenterOffsets) {
			hOff = r.localCenterOffsets[headIdx]
		}
		headPos := hb.Pos.Sub(hRot.RotateVec(hOff))
		spineDir = headPos.Sub(pelvisPos)
	} else {
		spineDir = facingRot.RotateVec(localUp)
	}

	// Project resting spine and facing onto the ground plane perpendicular to worldUp.
	// When the character is still nearly upright (within ~31 degrees of vertical),
	// keep chest facing direction instead of letting a small sideways head lean
	// rotate yaw by 90 degrees or flip 180 degrees. When lying down, face-down
	// stands toward +spine and face-up stands toward -spine.
	spineLenSq := spineDir.LenSq()
	upright := spineLenSq > 1e-8 && spineDir.Dot(worldUp) > float32(0.85*sqrt32(spineLenSq))
	faceHoriz := worldFacing.Sub(worldUp.Scale(worldFacing.Dot(worldUp)))
	spineHoriz := spineDir.Sub(worldUp.Scale(spineDir.Dot(worldUp)))

	var desiredFwd Vec3
	if upright && faceHoriz.LenSq() > 1e-6 {
		desiredFwd = faceHoriz.Norm()
	} else if spineHoriz.LenSq() > 1e-6 {
		desiredFwd = spineHoriz.Norm()
		if faceUp {
			desiredFwd = desiredFwd.Neg()
		}
	} else if faceHoriz.LenSq() > 1e-6 {
		desiredFwd = faceHoriz.Norm()
	}

	fwdRef := localFwd.Sub(worldUp.Scale(localFwd.Dot(worldUp)))
	if fwdRef.LenSq() <= 1e-8 {
		fwdRef, _ = orthonormalBasis(worldUp)
	} else {
		fwdRef = fwdRef.Norm()
	}

	var yaw float32
	if desiredFwd.LenSq() > 1e-8 {
		sinYaw := worldUp.Dot(fwdRef.Cross(desiredFwd))
		cosYaw := fwdRef.Dot(desiredFwd)
		yaw = float32(detmath.Atan2(float64(sinYaw), float64(cosYaw)))
	}
	recoveredRot := QuatFromAxisAngle(worldUp, yaw)

	heightOff := opts.RootHeightOffset
	if !isFinite32(heightOff) {
		heightOff = 0
	}

	recoveredPos := pelvisPos.Add(worldUp.Scale(heightOff))
	grounded := false
	groundNormal := worldUp

	if opts.GroundHeight != nil && isFinite32(*opts.GroundHeight) {
		pelvisHeight := pelvisPos.Dot(worldUp)
		delta := (*opts.GroundHeight + heightOff) - pelvisHeight
		recoveredPos = pelvisPos.Add(worldUp.Scale(delta))
		grounded = true
	} else if r.World != nil {
		rayUp := opts.RaycastUpOffset
		if !isFinite32(rayUp) || rayUp <= 0 {
			rayUp = 0.5
		}
		rayDist := opts.RaycastDistance
		if !isFinite32(rayDist) || rayDist <= 0 {
			rayDist = 2.0
		}
		from := pelvisPos.Add(worldUp.Scale(rayUp))
		to := pelvisPos.Sub(worldUp.Scale(rayDist))
		mask := opts.GroundMask
		if mask == 0 {
			mask = LayerAll
		}
		hit, ok := r.World.RaycastFirstLayerFilter(from, to, mask, func(h RaycastHit) bool {
			if h.Body != nil {
				if h.Body.IsTrigger {
					return false
				}
				if h.Body.Shape.Kind == ShapeCompound && h.ChildIndex >= 0 &&
					h.ChildIndex < len(h.Body.Shape.Children) && h.Body.Shape.Children[h.ChildIndex].Trigger {
					return false
				}
				for _, rb := range r.Bodies {
					if rb == h.Body {
						return false
					}
				}
			}
			return true
		})
		if ok && isFiniteVec(hit.Point) {
			recoveredPos = hit.Point.Add(worldUp.Scale(heightOff))
			grounded = true
			if isFiniteVec(hit.Normal) && hit.Normal.LenSq() > 1e-8 {
				groundNormal = hit.Normal.Norm()
			}
		}
	}

	return RagdollRecoveryPose{
		RootPos:      recoveredPos,
		RootRot:      recoveredRot,
		Yaw:          yaw,
		Facing:       facing,
		FaceUp:       faceUp,
		Grounded:     grounded,
		GroundNormal: groundNormal,
	}
}

// Destroy removes all ragdoll joints, active root drives, and bone bodies from r.World.
func (r *Ragdoll) Destroy() {
	if r == nil || r.World == nil {
		return
	}
	for i := range r.Bodies {
		r.removeRootDrive(i)
	}
	for _, rd := range r.rootDrives {
		if rd != nil {
			r.World.RemoveJoint(rd)
		}
	}
	for _, j := range r.Joints {
		r.World.RemoveJoint(j)
	}
	for _, b := range r.Bodies {
		if b != nil {
			r.World.RemoveBody(b.ID)
		}
	}
	r.rootDrives = nil
	r.boneJoints = nil
	r.boneModes = nil
	r.Joints = nil
	r.Bodies = nil
}

package physics3d

// AllowedDOFs is a bitmask of world-space degrees of freedom locked on a
// dynamic Body. The zero value (DOFsAll) leaves all three linear and three
// angular world axes unlocked so zero-initialized Body literals remain
// backwards-compatible. Combine LockLinearX..LockAngularZ with bitwise OR to
// constrain motion along specific world axes.
type AllowedDOFs uint8

const (
	// DOFsAll leaves all six world-space degrees of freedom unlocked (zero value).
	DOFsAll AllowedDOFs = 0
	// LockLinearX prevents world-space translation along X.
	LockLinearX AllowedDOFs = 1 << iota
	// LockLinearY prevents world-space translation along Y.
	LockLinearY
	// LockLinearZ prevents world-space translation along Z.
	LockLinearZ
	// LockAngularX prevents world-space rotation about X.
	LockAngularX
	// LockAngularY prevents world-space rotation about Y.
	LockAngularY
	// LockAngularZ prevents world-space rotation about Z.
	LockAngularZ

	// LockLinearAll prevents world-space translation along X, Y, and Z.
	LockLinearAll = LockLinearX | LockLinearY | LockLinearZ
	// LockAngularAll prevents world-space rotation about X, Y, and Z.
	LockAngularAll = LockAngularX | LockAngularY | LockAngularZ
	// LockAll prevents all world-space translation and rotation.
	LockAll = LockLinearAll | LockAngularAll

	// DOFsPlaneXY constrains a body to the world XY plane (2.5D side-view):
	// locks Z translation and X/Y rotation while keeping X/Y translation and Z rotation free.
	DOFsPlaneXY = LockLinearZ | LockAngularX | LockAngularY
	// DOFsPlaneXZ constrains a body to the world XZ plane (top-down planar motion):
	// locks Y translation and X/Z rotation while keeping X/Z translation and Y rotation free.
	DOFsPlaneXZ = LockLinearY | LockAngularX | LockAngularZ
)

func (b *Body) effectiveDOFLocks() AllowedDOFs {
	if b == nil {
		return LockAll
	}
	locks := b.AllowedDOFs & LockAll
	if b.LockRotation {
		locks |= LockAngularAll
	}
	return locks
}

func (b *Body) hasLinearLock() bool {
	return b != nil && (b.AllowedDOFs&LockLinearAll) != 0
}

func (b *Body) hasAngularLock() bool {
	return b != nil && (b.LockRotation || (b.AllowedDOFs&LockAngularAll) != 0)
}

func (b *Body) allLinearLocked() bool {
	return b != nil && (b.AllowedDOFs&LockLinearAll) == LockLinearAll
}

func (b *Body) allAngularLocked() bool {
	return b != nil && (b.LockRotation || (b.AllowedDOFs&LockAngularAll) == LockAngularAll)
}

func maskLinearVec(v Vec3, locks AllowedDOFs) Vec3 {
	lin := locks & LockLinearAll
	if lin == 0 {
		return v
	}
	if lin == LockLinearAll {
		return Vec3{}
	}
	if lin&LockLinearX != 0 {
		v.X = 0
	}
	if lin&LockLinearY != 0 {
		v.Y = 0
	}
	if lin&LockLinearZ != 0 {
		v.Z = 0
	}
	return v
}

func maskAngularVec(v Vec3, locks AllowedDOFs) Vec3 {
	ang := locks & LockAngularAll
	if ang == 0 {
		return v
	}
	if ang == LockAngularAll {
		return Vec3{}
	}
	if ang&LockAngularX != 0 {
		v.X = 0
	}
	if ang&LockAngularY != 0 {
		v.Y = 0
	}
	if ang&LockAngularZ != 0 {
		v.Z = 0
	}
	return v
}

// maskWorldInvInertia zeroes the rows and columns of a world-space symmetric
// inverse inertia tensor corresponding to locked angular world axes.
func maskWorldInvInertia(m SymMat3, locks AllowedDOFs) SymMat3 {
	ang := locks & LockAngularAll
	if ang == 0 {
		return m
	}
	if ang == LockAngularAll {
		return SymMat3{}
	}
	if ang&LockAngularX != 0 {
		m.XX, m.XY, m.XZ = 0, 0, 0
	}
	if ang&LockAngularY != 0 {
		m.XY, m.YY, m.YZ = 0, 0, 0
	}
	if ang&LockAngularZ != 0 {
		m.XZ, m.YZ, m.ZZ = 0, 0, 0
	}
	return m
}

func activeLinearInvMassVec(b *Body) Vec3 {
	if b == nil {
		return Vec3{}
	}
	invM := activeInvMass(b)
	if invM == 0 {
		return Vec3{}
	}
	return maskLinearVec(Vec3{X: invM, Y: invM, Z: invM}, b.AllowedDOFs)
}

// activeLinearInvMassAlong returns d^T * M_inv * d for unit direction d.
// When b has no linear DOF locks it returns activeInvMass(b) directly so
// unconstrained trajectories remain bit-identical.
func activeLinearInvMassAlong(b *Body, d Vec3) float32 {
	if b == nil {
		return 0
	}
	invM := activeInvMass(b)
	if invM == 0 {
		return 0
	}
	locks := b.AllowedDOFs & LockLinearAll
	if locks == 0 {
		return invM
	}
	if locks == LockLinearAll {
		return 0
	}
	md := maskLinearVec(d, locks)
	return float32(invM * md.LenSq())
}

// activeLinearInvMassPairAlong returns the combined linear inverse effective
// mass of a and b along unit direction d, keeping the exact scalar sum when
// neither body has linear DOF locks.
func activeLinearInvMassPairAlong(a, b *Body, d Vec3) float32 {
	if !a.hasLinearLock() && !b.hasLinearLock() {
		var sum float32
		if a != nil {
			sum = activeInvMass(a)
		}
		if b != nil {
			sum += activeInvMass(b)
		}
		return sum
	}
	return activeLinearInvMassAlong(a, d) + activeLinearInvMassAlong(b, d)
}

func finiteVecOrZero(v Vec3) Vec3 {
	if !isFiniteVec(v) {
		return Vec3{}
	}
	return v
}

func (b *Body) hasSurfaceMotion() bool {
	if b == nil {
		return false
	}
	return finiteVecOrZero(b.SurfaceVel) != (Vec3{}) || finiteVecOrZero(b.SurfaceAngularVel) != (Vec3{})
}

func (tm *TriMeshCollider) hasSurfaceMotion() bool {
	if tm == nil {
		return false
	}
	return finiteVecOrZero(tm.SurfaceVel) != (Vec3{}) || finiteVecOrZero(tm.SurfaceAngularVel) != (Vec3{})
}

func bodySurfacePointVel(b *Body, r Vec3) Vec3 {
	if b == nil {
		return Vec3{}
	}
	sv := finiteVecOrZero(b.SurfaceVel)
	sav := finiteVecOrZero(b.SurfaceAngularVel)
	if sav == (Vec3{}) {
		return sv
	}
	return sv.Add(sav.Cross(r))
}

func triMeshSurfacePointVel(tm *TriMeshCollider, worldPoint Vec3) Vec3 {
	if tm == nil {
		return Vec3{}
	}
	sv := finiteVecOrZero(tm.SurfaceVel)
	sav := finiteVecOrZero(tm.SurfaceAngularVel)
	if sav == (Vec3{}) {
		return sv
	}
	return sv.Add(sav.Cross(worldPoint))
}

// contactRelativeFrictionVel returns the relative surface velocity of c.a minus
// c.b at the contact point for Coulomb friction solving, incorporating Body and
// TriMeshCollider SurfaceVel/SurfaceAngularVel and any PreSolve TangentVel bias.
// When none of those are active it executes the exact baseline pointVel subtraction.
func contactRelativeFrictionVel(c *solverContact) Vec3 {
	aHasSurf := c.a.SurfaceVel != (Vec3{}) || c.a.SurfaceAngularVel != (Vec3{})
	bHasSurf := c.b != nil && (c.b.SurfaceVel != (Vec3{}) || c.b.SurfaceAngularVel != (Vec3{}))
	tmHasSurf := c.triMesh != nil && (c.triMesh.SurfaceVel != (Vec3{}) || c.triMesh.SurfaceAngularVel != (Vec3{}))
	if !aHasSurf && !bHasSurf && !tmHasSurf && c.tangentVel == (Vec3{}) {
		return pointVel(c.a, c.rA).Sub(pointVel(c.b, c.rB))
	}
	vA := pointVel(c.a, c.rA)
	if aHasSurf {
		vA = vA.Add(bodySurfacePointVel(c.a, c.rA))
	}
	vB := pointVel(c.b, c.rB)
	if bHasSurf {
		vB = vB.Add(bodySurfacePointVel(c.b, c.rB))
	} else if tmHasSurf {
		vB = vB.Add(triMeshSurfacePointVel(c.triMesh, c.point))
	}
	rv := vA.Sub(vB)
	if c.tangentVel != (Vec3{}) {
		rv = rv.Sub(c.tangentVel)
	}
	return rv
}

// ApplyForce adds a continuous world-space force (in Newtons) to b's force
// accumulator. Accumulated forces are integrated smoothly across every substep
// of World.Step and cleared automatically at the end of World.Step.
// Non-finite inputs, locked linear axes, and calls on nil, static, or kinematic
// bodies are ignored cleanly. Any non-zero effective force wakes a sleeping body.
func (b *Body) ApplyForce(force Vec3) {
	if b == nil || b.Static || b.Kinematic || b.InvMass == 0 || !isFiniteVec(force) {
		return
	}
	f := maskLinearVec(force, b.AllowedDOFs)
	if f == (Vec3{}) {
		return
	}
	next := b.force.Add(f)
	if !isFiniteVec(next) {
		return
	}
	b.force = next
	b.Wake()
}

// ApplyTorque adds a continuous world-space torque (in N*m) to b's torque
// accumulator. Accumulated torques are integrated smoothly across every substep
// of World.Step and cleared automatically at the end of World.Step.
// Non-finite inputs, locked angular axes, and calls on nil, static, kinematic,
// or rotation-locked bodies are ignored cleanly. Any non-zero effective torque
// wakes a sleeping body.
func (b *Body) ApplyTorque(torque Vec3) {
	if b == nil || b.Static || b.Kinematic || b.allAngularLocked() || (b.InvInertia == 0 && b.InvInertiaTensor.IsZero()) || !isFiniteVec(torque) {
		return
	}
	t := maskAngularVec(torque, b.effectiveDOFLocks())
	if t == (Vec3{}) {
		return
	}
	next := b.torque.Add(t)
	if !isFiniteVec(next) {
		return
	}
	b.torque = next
	b.Wake()
}

// ApplyForceAtPoint adds a continuous world-space force (in Newtons) applied at
// worldPoint, accumulating both linear force and torque (r x force) about
// WorldCenterOfMass. Accumulated forces and torques are integrated across every
// substep of World.Step and cleared automatically when World.Step returns.
func (b *Body) ApplyForceAtPoint(force, worldPoint Vec3) {
	if b == nil || b.Static || b.Kinematic || !isFiniteVec(force) || !isFiniteVec(worldPoint) {
		return
	}
	if b.InvMass > 0 {
		b.ApplyForce(force)
	}
	r := worldPoint.Sub(b.WorldCenterOfMass())
	tau := r.Cross(force)
	if isFiniteVec(tau) {
		b.ApplyTorque(tau)
	}
}

// ClearForces zeroes b's accumulated continuous force and torque.
func (b *Body) ClearForces() {
	if b == nil {
		return
	}
	b.force = Vec3{}
	b.torque = Vec3{}
}

// Force returns b's currently accumulated continuous world-space force (in Newtons).
func (b *Body) Force() Vec3 {
	if b == nil {
		return Vec3{}
	}
	return b.force
}

// Torque returns b's currently accumulated continuous world-space torque (in N*m).
func (b *Body) Torque() Vec3 {
	if b == nil {
		return Vec3{}
	}
	return b.torque
}

// PreSolveContact is passed to World.PreSolve once per active solid contact
// manifold before warm-starting and impulse/position resolution.
//
// BodyA and BodyB are presented in canonical ID order (BodyA.ID <= BodyB.ID)
// for body-body contacts. For static TriMeshCollider, HeightfieldCollider, or
// VoxelCollider contacts, BodyA is the dynamic body, BodyB is nil, and the
// matching collider pointer is populated. Normal points from BodyB (or the
// static collider) toward BodyA.
//
// Callbacks may call Disable to suppress impulse and positional resolution for
// this manifold during the current substep, or modify Friction, Restitution,
// and TangentVel (additional target relative tangent velocity of BodyA minus
// BodyB in world space, projected onto the contact plane). Non-finite or
// out-of-range overrides are sanitized before solving.
//
// Friction is the contact's combined dynamic friction. Changing it also replaces the contact's static friction, so the contact slides and holds with the one coefficient the callback chose.
type PreSolveContact struct {
	BodyA       *Body
	BodyB       *Body
	ChildIndexA int
	ChildIndexB int
	TriMesh     *TriMeshCollider
	Heightfield *HeightfieldCollider
	Voxel       *VoxelCollider
	Point       Vec3
	Normal      Vec3
	Depth       float32
	Friction    float32
	Restitution float32
	TangentVel  Vec3

	disabled bool
}

// Disable suppresses this contact from being solved during the current substep.
func (c *PreSolveContact) Disable() {
	if c != nil {
		c.disabled = true
	}
}

// Disabled reports whether Disable has been called on c.
func (c *PreSolveContact) Disabled() bool {
	return c != nil && c.disabled
}

func (w *World) shouldCollidePair(a, b *Body) bool {
	if w.ShouldCollide == nil || a == nil || b == nil {
		return true
	}
	if a.ID > b.ID {
		a, b = b, a
	}
	return w.ShouldCollide(a, b)
}

func sanitizeFriction(v float32) float32 {
	if !isFinite32(v) || v < 0 {
		return 0
	}
	return v
}

func sanitizeRestitution(v float32) float32 {
	if !isFinite32(v) || v < 0 {
		return 0
	}
	if v > 1 {
		return 1
	}
	return v
}

// runPreSolve invokes w.PreSolve once per sorted contiguous contact manifold
// span, filtering out disabled contacts, sanitizing per-contact overrides, and
// recording non-disabled body-body pairs and static-collider contacts into currentPairs.
func (w *World) runPreSolve(contacts []solverContact, currentPairs map[contactKey]activeContactRecord) []solverContact {
	if w.PreSolve == nil || len(contacts) == 0 {
		return contacts
	}
	dst := contacts[:0]
	for start := 0; start < len(contacts); {
		end := manifoldGroupEnd(contacts, start)
		c0 := &contacts[start]

		swapped := c0.b != nil && c0.a.ID > c0.b.ID
		bodyA, bodyB := c0.a, c0.b
		childA, childB := c0.childA, c0.childB
		norm := c0.normal
		if swapped {
			bodyA, bodyB = c0.b, c0.a
			childA, childB = c0.childB, c0.childA
			norm = norm.Neg()
		}
		maxDepth := c0.depth
		for i := start + 1; i < end; i++ {
			if contacts[i].depth > maxDepth {
				maxDepth = contacts[i].depth
			}
		}

		psc := PreSolveContact{
			BodyA:       bodyA,
			BodyB:       bodyB,
			ChildIndexA: childA,
			ChildIndexB: childB,
			TriMesh:     c0.triMesh,
			Heightfield: c0.heightfield,
			Voxel:       c0.voxel,
			Point:       c0.pairPoint,
			Normal:      norm,
			Depth:       maxDepth,
			Friction:    c0.friction,
			Restitution: c0.restitution,
		}
		w.PreSolve(&psc)
		if psc.disabled {
			start = end
			continue
		}

		fric := sanitizeFriction(psc.Friction)
		rest := sanitizeRestitution(psc.Restitution)
		tvel := finiteVecOrZero(psc.TangentVel)
		if swapped && tvel != (Vec3{}) {
			tvel = tvel.Neg()
		}
		restChanged := rest != c0.restitution
		for i := start; i < end; i++ {
			sc := contacts[i]
			if fric != c0.friction {
				// A hook that rewrites the friction coefficient sets static friction too, so a resting contact never holds harder than the hook asked.
				sc.staticFriction = fric
			}
			sc.friction = fric
			sc.restitution = rest
			sc.tangentVel = tvel
			if fric == 0 {
				sc.tangentImpulse = Vec3{}
			} else if fric < c0.friction {
				maxT := fric * sc.normalImpulse
				if maxT <= 0 {
					sc.tangentImpulse = Vec3{}
				} else if tLenSq := sc.tangentImpulse.LenSq(); tLenSq > float32(maxT*maxT) {
					sc.tangentImpulse = sc.tangentImpulse.Scale(maxT / sqrt32(tLenSq))
				}
			}
			if restChanged {
				vn := pointVel(sc.a, sc.rA).Sub(pointVel(sc.b, sc.rB)).Dot(sc.normal)
				if vn < -restitutionVelThreshold {
					sc.bias = -rest * vn
				} else {
					sc.bias = 0
				}
			}
			dst = append(dst, sc)
		}
		if c0.b != nil && currentPairs != nil {
			key, evSwapped := canonicalContactKey(c0.a.ID, c0.childA, c0.b.ID, c0.childB)
			evA, evB, evChildA, evChildB, evNorm := c0.a, c0.b, c0.childA, c0.childB, c0.normal
			if evSwapped {
				evA, evB, evChildA, evChildB, evNorm = c0.b, c0.a, c0.childB, c0.childA, c0.normal.Neg()
			}
			// Within a substepped Step the record already holds the impulses of earlier substeps.
			prev := currentPairs[key]
			currentPairs[key] = activeContactRecord{
				a:              evA,
				b:              evB,
				childA:         evChildA,
				childB:         evChildB,
				point:          c0.pairPoint,
				normal:         evNorm,
				depth:          c0.pairDepth,
				normalImpulse:  prev.normalImpulse,
				tangentImpulse: prev.tangentImpulse,
				isTrigger:      false,
			}
		} else if c0.b == nil && currentPairs != nil {
			w.keepStaticCandidate(c0, currentPairs)
		}
		start = end
	}
	clear(contacts[len(dst):])
	return dst
}

// keepStaticCandidate moves the static-collider contact that the enabled manifold c belongs to from w.staticCandidates into currentPairs, so a static contact whose every manifold PreSolve disables emits no events.
func (w *World) keepStaticCandidate(c *solverContact, currentPairs map[contactKey]activeContactRecord) {
	var k contactKey
	switch {
	case c.triMesh != nil:
		k = staticContactKey(c.a.ID, c.childA, staticTriMesh, c.triMesh.ID)
	case c.heightfield != nil:
		k = staticContactKey(c.a.ID, c.childA, staticHeightfield, c.heightfield.ID)
	case c.voxel != nil:
		k = staticContactKey(c.a.ID, c.childA, staticVoxel, c.voxel.ID)
	default:
		return
	}
	if rec, ok := w.staticCandidates[k]; ok {
		currentPairs[k] = rec
		delete(w.staticCandidates, k)
	}
}

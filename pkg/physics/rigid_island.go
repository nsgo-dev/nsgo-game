package physics

import (
	"math"
)

// Sleep defaults for RigidWorld, in NSGo's pixel units.
const (
	// DefaultSleepLinearThreshold is the speed, in pixels per second, below which a rigid body counts as resting.
	DefaultSleepLinearThreshold = 2
	// DefaultSleepAngularThreshold is the angular speed, in radians per second, below which a rigid body counts as resting (2 degrees per second, as in Box2D).
	DefaultSleepAngularThreshold = 2 * math.Pi / 180
	// DefaultTimeToSleep is how many seconds every body of an island must rest before the island sleeps.
	DefaultTimeToSleep = 0.5
)

// rigidPose is a body's position, angle, and solver pivot (world center of mass for dynamic bodies).
type rigidPose struct {
	x, y, angle float32
	comX, comY  float64
}

// rigidBodyDelta tracks a body's displacement, rotation and per-substep push-out pseudo-velocity across substeps.
type rigidBodyDelta struct {
	dx, dy        float64
	sinDA, cosDA  float64
	pvx, pvy, pav float64
	rev           uint32
}

// rigidPairKey names one contact manifold across steps: the pair of bodies, in the order the broadphase reports them, the compound child indices (0 for non-compound bodies), and the manifold's index within the pair.
type rigidPairKey struct {
	a, b   *RigidBody
	sub    int
	childA int
	childB int
}

// rigidCachedPoint is the accumulated normal and friction impulse of one contact point, named by its feature id.
type rigidCachedPoint struct {
	id     uint32
	pn, pt float64
}

// rigidCachedManifold holds the impulses a manifold ended its step with.
type rigidCachedManifold struct {
	key    rigidPairKey
	count  int
	points [2]rigidCachedPoint
}

// rigidScratch holds buffers Step reuses so a world in steady state allocates nothing per step. None of it is simulation state.
type rigidScratch struct {
	pairs            []uint64
	manifolds        []rigidManifold
	pairManifolds    []rigidManifold
	starts           []rigidPose
	deltas           []rigidBodyDelta
	pinchBest        []int
	pinchSecond      []int
	pinchPairs       [][3]int // {m0, m1, sharedBodyIndex}
	jointTree        jointTree2D
	parallel         rigidParallelScratch
	jointIgnored     map[[2]*RigidBody]struct{}
	statics          []int
	movers           []int
	ccdContacts      []ccdContact
	ccdCandidates    []ccdCandidate
	ccdSupports      []ccdSupport
	ccdPoints        []ccdImpactPoint
	ccdManifolds     []hullManifold
	joints           []Joint
	contacts         []rigidCachedManifold
	contactIndex     map[rigidPairKey]int
	parent           []int
	islandRest       []float64
	tileManifolds    []hullManifold
	touchIndex       map[rigidTouchKey]int
	touchMatched     []bool
	touching         []rigidTouch
	sensing          []rigidSense
	senseIndex       map[rigidSense]int
	senseMatched     []bool
	preSolveDisabled map[rigidTouchKey]struct{}
	nextOneWayPass   map[[2]*RigidBody]struct{}
}

// awakeDynamic reports whether b is in the current step and is a dynamic body that is awake.
func (b *RigidBody) awakeDynamic() bool {
	return b != nil && !b.Static && !b.Kinematic && !b.sleeping
}

// fixed reports whether the solver gives b infinite mass: it is static or kinematic.
func (b *RigidBody) fixed() bool {
	return b.Static || b.Kinematic
}

// movingKinematic reports whether b is a kinematic body with a velocity, which keeps the bodies it touches awake.
func (b *RigidBody) movingKinematic() bool {
	return b != nil && b.Kinematic && !b.Static && (b.VX != 0 || b.VY != 0 || b.AngularVel != 0)
}

// movedKinematic reports whether b is a kinematic body whose pose differs from the one it ended its last step with, as after assigning X, Y or Angle.
func (b *RigidBody) movedKinematic() bool {
	return b != nil && b.Kinematic && !b.Static && b.movedSinceStep()
}

// wakeIfSleeping wakes b when it is non-nil and asleep.
func (b *RigidBody) wakeIfSleeping() {
	if b != nil && b.sleeping {
		b.Wake()
	}
}

// wakePartners wakes every sleeping body partnered with b in the contact cache or in a joint.
func (w *RigidWorld) wakePartners(b *RigidBody) {
	for i := range w.contacts {
		a, c := w.contacts[i].key.a, w.contacts[i].key.b
		if a == b {
			c.wakeIfSleeping()
		} else if c == b {
			a.wakeIfSleeping()
		}
	}
	for _, j := range w.Joints {
		if j == nil {
			continue
		}
		matched := false
		visitJointBodies(j, func(c *RigidBody) {
			if c == b {
				matched = true
			}
		})
		if matched {
			visitJointBodies(j, func(c *RigidBody) {
				if c != b {
					c.wakeIfSleeping()
				}
			})
		}
	}
}

// movedSinceStep reports whether b's pose differs from the one it ended its last step with.
func (b *RigidBody) movedSinceStep() bool {
	return b.restValid && (b.X != b.restX || b.Y != b.restY || b.Angle != b.restAngle)
}

// inWorld reports whether b is one of the bodies the current Step of w visits, or a sentinel body that stands for w's tiles.
func (w *RigidWorld) inWorld(b *RigidBody) bool {
	if w.isTileBody(b) {
		return true
	}
	return b != nil && b.stamp == w.stamp && b.index < len(w.Bodies) && w.Bodies[b.index] == b
}

// broadphase returns, as i<<32 | j sorted ascending, every pair i < j of w.Bodies whose bounding boxes overlap, with at least one active (awake dynamic, kinematic, or sensor) body, and which may collide or be sensed (rigidPairCandidate) with layers that interact, neither shape empty. Static and sleeping non-sensor bodies reside in a separate persistent AABB tree and are never tested against each other. A body whose box has a NaN coordinate is tested against every other body with the double loop's box test.
func (w *RigidWorld) broadphase() []uint64 {
	w.scratch.pairs = w.bp.collectPairs(w, w.scratch.pairs)
	return w.scratch.pairs
}

// rigidPairCandidate reports whether a and b may touch: a sensor and a body that is not one, which the sensor may detect whatever the kinds, or two bodies that are not sensors and not both static or kinematic.
func rigidPairCandidate(a, b *RigidBody) bool {
	if a.Sensor || b.Sensor {
		return a.Sensor != b.Sensor
	}
	return !(a.fixed() && b.fixed())
}

// unionFind resets the island forest over len(w.Bodies) bodies.
func (w *RigidWorld) unionFind() []int {
	parent := w.scratch.parent[:0]
	for i := range w.Bodies {
		parent = append(parent, i)
	}
	w.scratch.parent = parent
	return parent
}

func findRoot(parent []int, i int) int {
	for parent[i] != i {
		parent[i] = parent[parent[i]]
		i = parent[i]
	}
	return i
}

// union joins the islands of two bodies of the current step when both are dynamic; static and kinematic bodies never link islands.
func (w *RigidWorld) union(parent []int, a, b *RigidBody) {
	if !w.inWorld(a) || !w.inWorld(b) || a.fixed() || b.fixed() {
		return
	}
	ra, rb := findRoot(parent, a.index), findRoot(parent, b.index)
	// The smaller index becomes the root, so the forest is the same however the links arrive.
	if ra < rb {
		parent[rb] = ra
	} else if rb < ra {
		parent[ra] = rb
	}
}

// wakeDisturbed wakes every sleeping body that something changed since the last step, then the islands they belong to. A sleeping body is disturbed when it was moved, given a velocity or a pending force, when the gravity, damping or fluid of the areas it is in changed, or its gravity scale did, when a body it touched left the world, when a static or kinematic body it touched moved or a kinematic one has a velocity, or when a tile it touched changed (tileContactChanged). With DisableSleep set, every body wakes.
func (w *RigidWorld) wakeDisturbed(areas []activeAreaEntry) {
	anySleeping := false
	for _, b := range w.Bodies {
		if b == nil || !b.sleeping {
			continue
		}
		if w.DisableSleep || !b.allowsSleep() ||
			(b.LockRotation && b.InvInertia != 0) ||
			(!b.LockRotation && b.InvInertia == 0 && b.Mass > 0) ||
			b.CenterOfMass != b.derivedCOM ||
			b.movedSinceStep() || b.VX != 0 || b.VY != 0 || b.AngularVel != 0 || b.forceX != 0 || b.forceY != 0 || b.torque != 0 || w.restEnvironment(b, areas) != b.sleepEnv {
			b.Wake()
			continue
		}
		anySleeping = true
	}
	if !anySleeping {
		return
	}
	for i := range w.contacts {
		a, b := w.contacts[i].key.a, w.contacts[i].key.b
		inA, inB := w.inWorld(a), w.inWorld(b)
		switch {
		case !inA && inB:
			b.wakeIfSleeping()
		case inA && !inB:
			a.wakeIfSleeping()
		case inA && inB:
			if w.isTileBody(b) {
				if a.sleeping && w.tileContactChangedFor(b, w.contacts[i].key.sub) {
					a.Wake()
				}
				continue
			}
			if w.isPairIgnored(a, b, nil) || !w.shouldCollidePair(a, b) {
				a.wakeIfSleeping()
				b.wakeIfSleeping()
				continue
			}
			if a.fixed() && (a.movedSinceStep() || a.movingKinematic() || rigidHasSurfaceVel(a)) {
				b.wakeIfSleeping()
			}
			if b.fixed() && (b.movedSinceStep() || b.movingKinematic() || rigidHasSurfaceVel(b)) {
				a.wakeIfSleeping()
			}
		}
	}
	for _, j := range w.Joints {
		if !w.jointActiveInStep(j) {
			continue
		}
		var bodies [4]*RigidBody
		n := collectJointBodies(j, &bodies)
		if n < 2 {
			continue
		}
		disturbed := false
		for i := range n {
			b := bodies[i]
			if !w.inWorld(b) {
				if b.restValid {
					disturbed = true
					break
				}
			} else if b.fixed() && (b.movedSinceStep() || b.movingKinematic()) {
				disturbed = true
				break
			}
		}
		if disturbed {
			for i := range n {
				if w.inWorld(bodies[i]) {
					bodies[i].wakeIfSleeping()
				}
			}
		}
	}
	w.wakeIslands()
}

// wakeIslands wakes the bodies of every joint that drives them (drivenJoint) and every sleeping body linked to an awake dynamic body through last step's contacts or a joint. Those links are the islands the bodies fell asleep in, so waking one body wakes its whole island.
func (w *RigidWorld) wakeIslands() {
	for _, j := range w.Joints {
		if w.jointActiveInStep(j) && drivenJoint(j) {
			visitJointBodies(j, func(d *RigidBody) {
				d.wakeIfSleeping()
			})
		}
	}
	parent := w.unionFind()
	for i := range w.contacts {
		w.union(parent, w.contacts[i].key.a, w.contacts[i].key.b)
	}
	for i := range w.touching {
		w.union(parent, w.touching[i].a, w.touching[i].b)
	}
	for _, j := range w.Joints {
		if w.jointActiveInStep(j) {
			w.unionJointBodies(parent, j)
		}
	}
	awake := w.scratch.islandRest[:0]
	for range w.Bodies {
		awake = append(awake, 0)
	}
	w.scratch.islandRest = awake
	for i, b := range w.Bodies {
		if b.awakeDynamic() {
			awake[findRoot(parent, i)] = 1
		}
	}
	for i, b := range w.Bodies {
		if b != nil && b.sleeping && awake[findRoot(parent, i)] == 1 {
			b.Wake()
		}
	}
}

// wakeTouched wakes every sleeping body that an awake dynamic body, a moving kinematic one or a kinematic one moved since the last step (by a teleport, or by the target that last step landed it on) touches among the candidate pairs, and the islands of those bodies, refreshing candidate pairs when newly woken bodies migrate into the active broadphase tree, repeating until no more wake. Sensors wake nothing.
func (w *RigidWorld) wakeTouched(pairs []uint64, ignoredPairs map[[2]*RigidBody]struct{}) []uint64 {
	if !w.bp.anySleeping {
		return pairs
	}
	buf := w.scratch.pairManifolds[:0]
	for {
		woke := false
		for _, key := range pairs {
			a, b := w.Bodies[int(key>>32)], w.Bodies[int(uint32(key))]
			if a.Sensor || b.Sensor {
				continue
			}
			var sleeper *RigidBody
			switch {
			case a.sleeping && (b.awakeDynamic() || b.movingKinematic() || b.movedKinematic()):
				sleeper = a
			case b.sleeping && (a.awakeDynamic() || a.movingKinematic() || a.movedKinematic()):
				sleeper = b
			default:
				continue
			}
			if w.isPairIgnored(a, b, ignoredPairs) || !w.shouldCollidePair(a, b) || w.isOneWayPassThrough(a, b) {
				continue
			}
			buf = collideRigidPair(a, b, buf[:0])
			if plat, _, platIsA := oneWayBodyOf(a, b); plat != nil && len(buf) > 0 {
				ux, uy := rigidOneWayNormal(plat)
				front := false
				for k := range buf {
					nFromPX, nFromPY := -buf[k].nx, -buf[k].ny
					if platIsA {
						nFromPX, nFromPY = buf[k].nx, buf[k].ny
					}
					if float64(nFromPX*ux)+float64(nFromPY*uy) >= oneWayRigidNormalMinDot {
						front = true
						break
					}
				}
				if !front {
					buf = buf[:0]
				}
			}
			if len(buf) > 0 {
				sleeper.Wake()
				woke = true
			}
		}
		if !woke {
			break
		}
		w.wakeIslands()
		pairs = w.broadphase()
	}
	w.scratch.pairManifolds = buf
	return pairs
}

// jointPair returns the bodies joint j connects; a joint holding one body, like a MouseJoint, returns nil for the other.
func jointPair(j Joint) (a, b *RigidBody) {
	if jb, ok := j.(jointBodies); ok {
		return jb.jointBodyPair()
	}
	return nil, nil
}

// collectJointBodies fills buf with the distinct non-nil bodies connected by j and returns the count (0..4).
func collectJointBodies(j Joint, buf *[4]*RigidBody) int {
	if mj, ok := j.(multiBodyJoint); ok {
		return mj.jointBodiesList(buf)
	}
	a, b := jointPair(j)
	n := 0
	if a != nil {
		buf[n] = a
		n++
	}
	if b != nil && b != a {
		buf[n] = b
		n++
	}
	return n
}

// visitJointBodies calls fn for each distinct non-nil body connected by j.
func visitJointBodies(j Joint, fn func(*RigidBody)) {
	var buf [4]*RigidBody
	n := collectJointBodies(j, &buf)
	for i := range n {
		fn(buf[i])
	}
}

// unionJointBodies joins the islands of all dynamic bodies connected by j.
func (w *RigidWorld) unionJointBodies(parent []int, j Joint) {
	var buf [4]*RigidBody
	n := collectJointBodies(j, &buf)
	var firstDyn *RigidBody
	for i := range n {
		b := buf[i]
		if !w.inWorld(b) || b.fixed() {
			continue
		}
		if firstDyn == nil {
			firstDyn = b
		} else {
			w.union(parent, firstDyn, b)
		}
	}
}

// jointInWorld reports whether j is in w.Joints during the current Step.
func (w *RigidWorld) jointInWorld(j Joint) bool {
	if sj, ok := j.(stampedJoint); ok {
		stamp, idx := sj.jointWorldStamp()
		return w.stamp != 0 && stamp == w.stamp && idx >= 0 && idx < len(w.Joints) && w.Joints[idx] == j
	}
	return false
}

// gearJointValid reports whether a GearJoint's two sub-joints are distinct, active
// in w.Joints, unbroken, non-static-only, and have all bodies present in w.Bodies.
func (w *RigidWorld) gearJointValid(g *GearJoint) bool {
	if g == nil || g.Joint1 == nil || g.Joint2 == nil || g.Joint1 == g.Joint2 || !isFinite32(g.Ratio) || g.Ratio == 0 || !isFinite32(g.Constant) {
		return false
	}
	if !w.jointInWorld(g.Joint1) || !w.jointInWorld(g.Joint2) {
		return false
	}
	a1, b1, ok1 := gearSubJointBodies(g.Joint1)
	a2, b2, ok2 := gearSubJointBodies(g.Joint2)
	if !ok1 || !ok2 {
		return false
	}
	if !w.inWorld(a1) || !w.inWorld(b1) || !w.inWorld(a2) || !w.inWorld(b2) {
		return false
	}
	return !a1.fixed() || !b1.fixed() || !a2.fixed() || !b2.fixed()
}

// jointActiveInStep reports whether j is non-nil and, for composite joints like GearJoint,
// has valid live sub-joints and bodies in w during the current Step.
func (w *RigidWorld) jointActiveInStep(j Joint) bool {
	if j == nil {
		return false
	}
	if g, ok := j.(*GearJoint); ok {
		return w.gearJointValid(g)
	}
	return true
}

// drivenJoint reports whether j drives its bodies however still they are: a MouseJoint or MotorJoint that pulls with force/torque, or a RevoluteJoint, PrismaticJoint or WheelJoint whose motor or position drive is on. Their targets are fields a game may change on any step without telling the world, so the bodies they drive stay awake while the drive is on.
func drivenJoint(j Joint) bool {
	switch j := j.(type) {
	case *MouseJoint:
		return j != nil && j.MaxForce > 0
	case *MotorJoint:
		return j != nil && isFinitePoint(j.LinearOffset) && isFinite32(j.AngularOffset) &&
			isFinite32(j.MaxForce) && isFinite32(j.MaxTorque) && (j.MaxForce > 0 || j.MaxTorque > 0)
	case *RevoluteJoint:
		return j != nil && ((j.EnableMotor && isFinite32(j.MaxMotorTorque) && j.MaxMotorTorque > 0) ||
			(j.EnableDrive && validDriveParams(j.DriveTarget, j.DriveStiffness, j.DriveDamping, j.DriveMax)))
	case *PrismaticJoint:
		return j != nil && ((j.EnableMotor && isFinite32(j.MaxMotorForce) && j.MaxMotorForce > 0) ||
			(j.EnableDrive && validDriveParams(j.DriveTarget, j.DriveStiffness, j.DriveDamping, j.DriveMax)))
	case *WheelJoint:
		return j != nil && j.EnableMotor && j.MaxMotorTorque > 0
	}
	return false
}

// awakeJoints returns the joints with at least one awake dynamic body, the ones Step solves.
func (w *RigidWorld) awakeJoints() []Joint {
	joints := w.scratch.joints[:0]
	for _, j := range w.Joints {
		if !w.jointActiveInStep(j) {
			continue
		}
		var buf [4]*RigidBody
		n := collectJointBodies(j, &buf)
		awake := false
		for i := range n {
			if buf[i].awakeDynamic() {
				awake = true
				break
			}
		}
		if awake {
			joints = append(joints, j)
		}
	}
	w.scratch.joints = joints
	return joints
}

// warmStart starts each contact point from the impulses the same pair of features ended the last step with, scaled to the substep length subH, and applies them to the bodies, so resting stacks keep their support from one step to the next instead of rebuilding it from zero.
func (w *RigidWorld) warmStart(manifolds []rigidManifold, subH float64) {
	if len(w.contacts) == 0 || w.lastDt <= 0 {
		return
	}
	w.indexContacts()
	index := w.scratch.contactIndex
	ratio := subH / w.lastDt
	for mi := range manifolds {
		m := &manifolds[mi]
		ci, ok := index[rigidPairKey{a: m.a, b: m.b, sub: m.sub, childA: m.childA, childB: m.childB}]
		if !ok {
			continue
		}
		cached := &w.contacts[ci]
		tx, ty := -m.ny, m.nx
		var px, py [2]float64
		for i := range m.count {
			cp := &m.points[i]
			for _, old := range cached.points[:cached.count] {
				if old.id != cp.id {
					continue
				}
				cp.pn = old.pn * ratio
				cp.pt = old.pt * ratio
				px[i] = float64(cp.pn*m.nx) + float64(cp.pt*tx)
				py[i] = float64(cp.pn*m.ny) + float64(cp.pt*ty)
				break
			}
		}
		if m.count == 2 {
			cp0, cp1 := &m.points[0], &m.points[1]
			m.a.applyImpulsePairRaw(-px[0], -py[0], cp0.rAx, cp0.rAy, -px[1], -py[1], cp1.rAx, cp1.rAy)
			m.b.applyImpulsePairRaw(px[0], py[0], cp0.rBx, cp0.rBy, px[1], py[1], cp1.rBx, cp1.rBy)
		} else if m.count == 1 {
			cp0 := &m.points[0]
			m.a.applyImpulseRaw(-px[0], -py[0], cp0.rAx, cp0.rAy)
			m.b.applyImpulseRaw(px[0], py[0], cp0.rBx, cp0.rBy)
		}
	}
}

// storeContacts replaces the contact cache with this step's manifolds and their full-step warm-start impulses, keeping the entries of pairs that are both asleep or static, which this step did not solve.
func (w *RigidWorld) storeContacts(manifolds []rigidManifold, h float64) {
	next := w.scratch.contacts[:0]
	for mi := range manifolds {
		m := &manifolds[mi]
		c := rigidCachedManifold{key: rigidPairKey{a: m.a, b: m.b, sub: m.sub, childA: m.childA, childB: m.childB}, count: m.count}
		for i := range m.count {
			c.points[i] = rigidCachedPoint{id: m.points[i].id, pn: m.points[i].cachePn, pt: m.points[i].cachePt}
		}
		next = append(next, c)
	}
	for _, c := range w.contacts {
		a, b := c.key.a, c.key.b
		if w.inWorld(a) && w.inWorld(b) && !a.awakeDynamic() && !b.awakeDynamic() {
			next = append(next, c)
		}
	}
	w.scratch.contacts = w.contacts
	w.contacts = next
	w.lastDt = h
}

// wakePostStep wakes any sleeping body overlapped at the end of a step by an awake dynamic body or a kinematic body that moved during the step, then wakes their islands.
func (w *RigidWorld) wakePostStep(starts []rigidPose, ignoredPairs map[[2]*RigidBody]struct{}) {
	if !w.bp.anySleeping || len(w.bp.movableList) == 0 {
		return
	}
	w.bp.sync(w)
	if !w.bp.anySleeping || len(w.bp.movableList) == 0 {
		return
	}
	w.bp.ensureStaticTree()
	buf := w.scratch.pairManifolds[:0]
	woke := false
	entries := w.bp.entries
	bodies := w.Bodies
	checkPair := func(ia, ib int) {
		a, b := bodies[ia], bodies[ib]
		if a.Sensor || b.Sensor || !bodiesMayCollide(a, b) {
			return
		}
		var sleeper *RigidBody
		if a.sleeping {
			sleeper = a
		} else if b.sleeping {
			sleeper = b
		} else {
			return
		}
		if ia > ib {
			a, b = b, a
		}
		if w.isPairIgnored(a, b, ignoredPairs) || !w.shouldCollidePair(a, b) || w.isOneWayPassThrough(a, b) {
			return
		}
		buf = collideRigidPair(a, b, buf[:0])
		if plat, _, platIsA := oneWayBodyOf(a, b); plat != nil && len(buf) > 0 {
			ux, uy := rigidOneWayNormal(plat)
			front := false
			for k := range buf {
				nFromPX, nFromPY := -buf[k].nx, -buf[k].ny
				if platIsA {
					nFromPX, nFromPY = buf[k].nx, buf[k].ny
				}
				if float64(nFromPX*ux)+float64(nFromPY*uy) >= oneWayRigidNormalMinDot {
					front = true
					break
				}
			}
			if !front {
				return
			}
		}
		if len(buf) > 0 {
			sleeper.Wake()
			woke = true
		}
	}
	for _, mi := range w.bp.movableList {
		mb := bodies[mi]
		if mb.Sensor || (!mb.awakeDynamic() && !kinematicMovedFrom(mb, starts[mi])) {
			continue
		}
		em := &entries[mi]
		if em.tree == bpTreeWild {
			mMinX, mMinY, mMaxX, mMaxY := mb.worldAABB()
			for j, sb := range bodies {
				if sb == nil || !sb.sleeping || sb.Sensor || sb.Shape.Empty() {
					continue
				}
				sMinX, sMinY, sMaxX, sMaxY := sb.worldAABB()
				if !(mMaxX <= sMinX || sMaxX <= mMinX || mMaxY <= sMinY || sMaxY <= mMinY) {
					checkPair(mi, j)
				}
			}
			continue
		}
		if em.tree != bpTreeActive {
			continue
		}
		w.bp.staticTree.query(em.tight, &w.bp.queryStack, func(other int32) {
			si := int(other)
			if !bodies[si].sleeping {
				return
			}
			if aabbOverlapStrict2D(em.tight, entries[si].tight) {
				checkPair(mi, si)
			}
		})
		if len(w.bp.wildList) > 0 {
			for _, wi := range w.bp.wildList {
				sb := bodies[wi]
				if !sb.sleeping || sb.Sensor {
					continue
				}
				sMinX, sMinY, sMaxX, sMaxY := sb.worldAABB()
				if !(em.tight.maxX <= sMinX || sMaxX <= em.tight.minX || em.tight.maxY <= sMinY || sMaxY <= em.tight.minY) {
					checkPair(mi, wi)
				}
			}
		}
		// Sleeping dynamic compound bodies that carry a sensor child stay in
		// activeTree (and sensorList) so their sensor keeps firing while asleep.
		if len(w.bp.sensorList) > 0 {
			for _, si := range w.bp.sensorList {
				if si == mi {
					continue
				}
				sb := bodies[si]
				if !sb.sleeping || sb.Sensor || entries[si].tree != bpTreeActive {
					continue
				}
				if aabbOverlapStrict2D(em.tight, entries[si].tight) {
					checkPair(mi, si)
				}
			}
		}
	}
	w.scratch.pairManifolds = buf
	if woke {
		w.wakeIslands()
	}
}

// updateSleep advances each awake body's rest time and puts to sleep every island, linked by this step's contacts and joints, whose bodies have all rested for TimeToSleep.
func (w *RigidWorld) updateSleep(manifolds []rigidManifold, joints []Joint, areas []activeAreaEntry, h float64) {
	if w.DisableSleep {
		return
	}
	linTol := float64(w.SleepLinearThreshold)
	if !(linTol > 0) || math.IsInf(linTol, 0) {
		linTol = DefaultSleepLinearThreshold
	}
	angTol := float64(w.SleepAngularThreshold)
	if !(angTol > 0) || math.IsInf(angTol, 0) {
		angTol = DefaultSleepAngularThreshold
	}
	timeToSleep := float64(w.TimeToSleep)
	if !(timeToSleep > 0) || math.IsInf(timeToSleep, 0) {
		timeToSleep = DefaultTimeToSleep
	}
	linTolSq := float64(linTol * linTol)
	angTolSq := float64(angTol * angTol)
	candidate := false
	const pushSleepTolSq = 0.04 // 0.2 px/s: do not freeze an island while soft push-out is still separating overlap
	for i, b := range w.Bodies {
		if !b.awakeDynamic() {
			continue
		}
		if !b.allowsSleep() {
			b.sleepTime = 0
			continue
		}
		vx, vy, av := float64(b.VX), float64(b.VY), float64(b.AngularVel)
		d := &w.scratch.deltas[i]
		px, py, pa := d.dx/h, d.dy/h, d.pav
		if !(float64(vx*vx)+float64(vy*vy) <= linTolSq) || !(float64(av*av) <= angTolSq) ||
			!(float64(px*px)+float64(py*py) <= linTolSq) || !(float64(pa*pa) <= angTolSq) ||
			float64(d.pvx*d.pvx)+float64(d.pvy*d.pvy) > pushSleepTolSq {
			b.sleepTime = 0
			continue
		}
		b.sleepTime += h
		if b.sleepTime >= timeToSleep {
			candidate = true
		}
	}
	// A body a joint drives never counts as resting: the drive's target can change at any time.
	for _, j := range joints {
		if drivenJoint(j) {
			visitJointBodies(j, func(d *RigidBody) {
				if d.awakeDynamic() {
					d.sleepTime = 0
				}
			})
		}
	}
	// A body touching a moving kinematic body or a conveyor surface never counts as resting either: it rides or is pushed.
	for mi := range manifolds {
		a, b := manifolds[mi].a, manifolds[mi].b
		if (a.movingKinematic() || manifolds[mi].hasSurfaceVel) && b.awakeDynamic() {
			b.sleepTime = 0
		}
		if (b.movingKinematic() || manifolds[mi].hasSurfaceVel) && a.awakeDynamic() {
			a.sleepTime = 0
		}
	}
	if !candidate {
		return
	}

	parent := w.unionFind()
	for mi := range manifolds {
		w.union(parent, manifolds[mi].a, manifolds[mi].b)
	}
	for i := range w.touching {
		w.union(parent, w.touching[i].a, w.touching[i].b)
	}
	for _, j := range joints {
		w.unionJointBodies(parent, j)
	}
	// islandRest[root] is the shortest rest time in the island, the time the whole island has rested.
	islandRest := w.scratch.islandRest[:0]
	for range w.Bodies {
		islandRest = append(islandRest, math.Inf(1))
	}
	w.scratch.islandRest = islandRest
	for i, b := range w.Bodies {
		if b.awakeDynamic() {
			r := findRoot(parent, i)
			islandRest[r] = min(islandRest[r], b.sleepTime)
		}
	}
	for i, b := range w.Bodies {
		if b.awakeDynamic() && islandRest[findRoot(parent, i)] >= timeToSleep {
			b.sleeping = true
			b.VX, b.VY, b.AngularVel = 0, 0, 0
			b.sleepEnv = w.restEnvironment(b, areas)
		}
	}
}

// restEnvironment returns the gravity, damping and fluid that the world and its areas apply to b at its current pose, with gravity scaled by b's gravity scale. A sleeping body keeps the one it fell asleep in, and wakes when it changes.
func (w *RigidWorld) restEnvironment(b *RigidBody, areas []activeAreaEntry) AreaEffect {
	eff := w.evaluateRigidBodyAreas(b, areas)
	scale := b.EffectiveGravityScale()
	eff.GravityX *= scale
	eff.GravityY *= scale
	eff.BuoyancyAccelX *= scale
	eff.BuoyancyAccelY *= scale
	return eff
}

package physics

import (
	"runtime"

	"github.com/nsgo-dev/nsgo-game/internal/workpool"
)

type rigidWorkerState struct {
	tree      jointTreeWorkerScratch
	manifolds []rigidManifold
	_         [64]byte // cache-line padding to prevent false sharing between worker states
}

type rigidIslandSpan struct {
	bodyStart, bodyEnd           int
	manifoldStart, manifoldEnd   int
	pinchStart, pinchEnd         int
	jointStart, jointEnd         int
	velTreeStart, velTreeEnd     int
	rigidTreeStart, rigidTreeEnd int
}

type rigidParallelMode uint8

const (
	rigidParallelAllSubsteps rigidParallelMode = iota
	rigidParallelPreRelax
	rigidParallelRelax
)

type rigidParallelCtx struct {
	manifolds   []rigidManifold
	pinchPairs  [][3]int
	joints      []Joint
	activeAreas []activeAreaEntry
	starts      []rigidPose
	deltas      []rigidBodyDelta
	gx, gy      float64
	subH        float64
	invSubH     float64
	subScale    float64
	warmRatio   float64
	hasWarm     bool
	substeps    int
	sub         int
	velIters    int
	jointIters  int
	pushIters   int
	relaxIters  int
	mode        rigidParallelMode
}

// rigidParallelScratch holds reusable buffers for partitioning awake bodies,
// manifolds, pinch pairs, and joints into independent solver islands and
// running them on worker goroutines with zero steady-state allocations.
type rigidParallelScratch struct {
	rootToIsland   []int
	hasConstraint  []bool
	bodyCounts     []int
	manifoldCounts []int
	pinchCounts    []int
	jointCounts    []int
	velTreeCounts  []int
	rigidCounts    []int

	bodyPool      []int
	manifoldPool  []int
	pinchPool     []int
	jointPool     []int
	velTreePool   []jointTreeOrder2D
	rigidTreePool []jointTreeOrder2D
	freeBodies    []int

	islands      []rigidIslandSpan
	workerStates []rigidWorkerState
	workerRanges []rigidIslandRange
	dispatch     rigidWorkerDispatch
	ctx          rigidParallelCtx
}

type rigidIslandRange struct {
	lo, hi int
}

type rigidWorkerDispatch struct {
	w *RigidWorld
}

func (d *rigidWorkerDispatch) RunTask(wid int) {
	r := d.w.scratch.parallel.workerRanges[wid]
	d.w.runIslandWorkerRange(wid, r.lo, r.hi)
}

func resetIntSlice(s []int, n, fill int) []int {
	if cap(s) < n {
		s = make([]int, n)
	} else {
		s = s[:n]
	}
	if fill == 0 {
		clear(s)
	} else {
		for i := range s {
			s[i] = fill
		}
	}
	return s
}

func resetBoolSlice(s []bool, n int) []bool {
	if cap(s) < n {
		s = make([]bool, n)
	} else {
		s = s[:n]
		clear(s)
	}
	return s
}

func ensureIntCap(s []int, n int) []int {
	if cap(s) < n {
		return make([]int, n)
	}
	return s[:n]
}

func ensureTreeOrderCap(s []jointTreeOrder2D, n int) []jointTreeOrder2D {
	if cap(s) < n {
		return make([]jointTreeOrder2D, n)
	}
	return s[:n]
}

// integrateBodyVelocity2D integrates gravity, areas, external forces, torques
// and damping for one awake dynamic body over subH. Shared by sequential and
// parallel island solvers so both produce bit-identical results.
func (w *RigidWorld) integrateBodyVelocity2D(b *RigidBody, activeAreas []activeAreaEntry, gx, gy, subH float64) {
	invM := float64(b.InvMass)
	invI := float64(b.InvInertia)
	gScale := float64(b.EffectiveGravityScale())

	var vx, vy, av float64
	if len(activeAreas) == 0 {
		ax := float64(gx*gScale) + float64(b.forceX*invM)
		ay := float64(gy*gScale) + float64(b.forceY*invM)
		vx = float64(b.VX) + float64(ax*subH)
		vy = float64(b.VY) + float64(ay*subH)
		av = float64(b.AngularVel) + float64(float64(b.torque*invI)*subH)

		if b.LinearDamping > 0 {
			factor := 1.0 / (1.0 + float64(float64(b.LinearDamping)*subH))
			vx *= factor
			vy *= factor
		}
		if b.AngularDamping > 0 {
			factor := 1.0 / (1.0 + float64(float64(b.AngularDamping)*subH))
			av *= factor
		}
	} else {
		eff := w.evaluateRigidBodyAreas(b, activeAreas)
		effGX := float64((float64(eff.GravityX) + float64(eff.BuoyancyAccelX)) * gScale)
		effGY := float64((float64(eff.GravityY) + float64(eff.BuoyancyAccelY)) * gScale)
		ax := effGX + float64(b.forceX*invM)
		ay := effGY + float64(b.forceY*invM)
		vx = float64(b.VX) + float64(ax*subH)
		vy = float64(b.VY) + float64(ay*subH)
		av = float64(b.AngularVel) + float64(float64(b.torque*invI)*subH)

		if eff.FluidLinearDrag > 0 {
			fvx, fvy := float64(eff.FluidVelX), float64(eff.FluidVelY)
			factor := 1.0 / (1.0 + float64(float64(eff.FluidLinearDrag)*subH))
			vx = fvx + float64((vx-fvx)*factor)
			vy = fvy + float64((vy-fvy)*factor)
		}
		if eff.LinearDamping > 0 {
			factor := 1.0 / (1.0 + float64(float64(eff.LinearDamping)*subH))
			vx *= factor
			vy *= factor
		}
		angDamp := float64(eff.AngularDamping) + float64(eff.FluidAngularDrag)
		if angDamp > 0 {
			factor := 1.0 / (1.0 + float64(angDamp*subH))
			av *= factor
		}
	}

	b.VX = float32(vx)
	b.VY = float32(vy)
	b.AngularVel = float32(av)
}

func (w *RigidWorld) warmStartSingleManifold(m *rigidManifold, ratio float64) {
	if len(w.contacts) == 0 || w.lastDt <= 0 {
		return
	}
	ci, ok := w.scratch.contactIndex[rigidPairKey{a: m.a, b: m.b, sub: m.sub, childA: m.childA, childB: m.childB}]
	if !ok {
		return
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

// buildSolverIslands partitions awake dynamic bodies, manifolds, pinch pairs,
// joints, and joint-tree edges into independent connected components. Static
// and kinematic bodies never link islands. Returns the number of constrained
// islands; if <= 1, the caller runs the sequential solver directly.
func (w *RigidWorld) buildSolverIslands(manifolds []rigidManifold, pinchPairs [][3]int, joints []Joint) int {
	ps := &w.scratch.parallel
	nBodies := len(w.Bodies)
	parent := w.unionFind()

	hasC := resetBoolSlice(ps.hasConstraint, nBodies)
	for mi := range manifolds {
		m := &manifolds[mi]
		if m.a.awakeDynamic() {
			hasC[m.a.index] = true
		}
		if m.b.awakeDynamic() {
			hasC[m.b.index] = true
		}
		w.union(parent, m.a, m.b)
	}
	for _, j := range joints {
		var buf [4]*RigidBody
		n := collectJointBodies(j, &buf)
		var firstDyn *RigidBody
		for i := range n {
			b := buf[i]
			if !w.inWorld(b) || !b.awakeDynamic() {
				continue
			}
			hasC[b.index] = true
			if firstDyn == nil {
				firstDyn = b
			} else {
				w.union(parent, firstDyn, b)
			}
		}
	}
	ps.hasConstraint = hasC

	rootToIsl := resetIntSlice(ps.rootToIsland, nBodies, -1)
	freeBodies := ps.freeBodies[:0]
	numIslands := 0
	for _, bi := range w.bp.awakeDynList {
		if !hasC[bi] {
			freeBodies = append(freeBodies, bi)
			continue
		}
		r := findRoot(parent, bi)
		if rootToIsl[r] < 0 {
			rootToIsl[r] = numIslands
			numIslands++
		}
	}
	ps.rootToIsland = rootToIsl
	ps.freeBodies = freeBodies
	if numIslands <= 1 {
		return numIslands
	}

	bodyCounts := resetIntSlice(ps.bodyCounts, numIslands, 0)
	manifoldCounts := resetIntSlice(ps.manifoldCounts, numIslands, 0)
	pinchCounts := resetIntSlice(ps.pinchCounts, numIslands, 0)
	jointCounts := resetIntSlice(ps.jointCounts, numIslands, 0)
	velTreeCounts := resetIntSlice(ps.velTreeCounts, numIslands, 0)
	rigidCounts := resetIntSlice(ps.rigidCounts, numIslands, 0)

	totalConstrainedBodies := 0
	for _, bi := range w.bp.awakeDynList {
		if !hasC[bi] {
			continue
		}
		isl := rootToIsl[findRoot(parent, bi)]
		bodyCounts[isl]++
		totalConstrainedBodies++
	}
	manifoldOwner := func(m *rigidManifold) int {
		if m.a.awakeDynamic() {
			return rootToIsl[findRoot(parent, m.a.index)]
		}
		return rootToIsl[findRoot(parent, m.b.index)]
	}
	for mi := range manifolds {
		manifoldCounts[manifoldOwner(&manifolds[mi])]++
	}
	for _, pp := range pinchPairs {
		pinchCounts[rootToIsl[findRoot(parent, pp[2])]]++
	}
	jointOwner := func(j Joint) int {
		var buf [4]*RigidBody
		n := collectJointBodies(j, &buf)
		for i := range n {
			if w.inWorld(buf[i]) && buf[i].awakeDynamic() {
				return rootToIsl[findRoot(parent, buf[i].index)]
			}
		}
		return 0
	}
	for _, j := range joints {
		jointCounts[jointOwner(j)]++
	}
	jt := &w.scratch.jointTree
	for _, ord := range jt.velOrder {
		velTreeCounts[rootToIsl[findRoot(parent, ord.childNode-1)]]++
	}
	if jt.hasSoft {
		for _, ord := range jt.rigidOrder {
			rigidCounts[rootToIsl[findRoot(parent, ord.childNode-1)]]++
		}
	}

	if cap(ps.islands) < numIslands {
		ps.islands = make([]rigidIslandSpan, numIslands)
	} else {
		ps.islands = ps.islands[:numIslands]
	}
	bOff, mOff, pOff, jOff, vtOff, rtOff := 0, 0, 0, 0, 0, 0
	for k := range numIslands {
		ps.islands[k] = rigidIslandSpan{
			bodyStart:      bOff,
			bodyEnd:        bOff,
			manifoldStart:  mOff,
			manifoldEnd:    mOff,
			pinchStart:     pOff,
			pinchEnd:       pOff,
			jointStart:     jOff,
			jointEnd:       jOff,
			velTreeStart:   vtOff,
			velTreeEnd:     vtOff,
			rigidTreeStart: rtOff,
			rigidTreeEnd:   rtOff,
		}
		bOff += bodyCounts[k]
		mOff += manifoldCounts[k]
		pOff += pinchCounts[k]
		jOff += jointCounts[k]
		vtOff += velTreeCounts[k]
		rtOff += rigidCounts[k]
	}

	ps.bodyPool = ensureIntCap(ps.bodyPool, totalConstrainedBodies)
	ps.manifoldPool = ensureIntCap(ps.manifoldPool, len(manifolds))
	ps.pinchPool = ensureIntCap(ps.pinchPool, len(pinchPairs))
	ps.jointPool = ensureIntCap(ps.jointPool, len(joints))
	ps.velTreePool = ensureTreeOrderCap(ps.velTreePool, len(jt.velOrder))
	if jt.hasSoft {
		ps.rigidTreePool = ensureTreeOrderCap(ps.rigidTreePool, len(jt.rigidOrder))
	} else {
		ps.rigidTreePool = ps.rigidTreePool[:0]
	}

	for _, bi := range w.bp.awakeDynList {
		if !hasC[bi] {
			continue
		}
		sp := &ps.islands[rootToIsl[findRoot(parent, bi)]]
		ps.bodyPool[sp.bodyEnd] = bi
		sp.bodyEnd++
	}
	for mi := range manifolds {
		sp := &ps.islands[manifoldOwner(&manifolds[mi])]
		ps.manifoldPool[sp.manifoldEnd] = mi
		sp.manifoldEnd++
	}
	for pi, pp := range pinchPairs {
		sp := &ps.islands[rootToIsl[findRoot(parent, pp[2])]]
		ps.pinchPool[sp.pinchEnd] = pi
		sp.pinchEnd++
	}
	for ji, j := range joints {
		sp := &ps.islands[jointOwner(j)]
		ps.jointPool[sp.jointEnd] = ji
		sp.jointEnd++
	}
	for _, ord := range jt.velOrder {
		sp := &ps.islands[rootToIsl[findRoot(parent, ord.childNode-1)]]
		ps.velTreePool[sp.velTreeEnd] = ord
		sp.velTreeEnd++
	}
	if jt.hasSoft {
		for _, ord := range jt.rigidOrder {
			sp := &ps.islands[rootToIsl[findRoot(parent, ord.childNode-1)]]
			ps.rigidTreePool[sp.rigidTreeEnd] = ord
			sp.rigidTreeEnd++
		}
	}

	ps.bodyCounts = bodyCounts
	ps.manifoldCounts = manifoldCounts
	ps.pinchCounts = pinchCounts
	ps.jointCounts = jointCounts
	ps.velTreeCounts = velTreeCounts
	ps.rigidCounts = rigidCounts
	return numIslands
}

func (w *RigidWorld) solveIslandAllSubstepsLocal(sp *rigidIslandSpan, ws *rigidWorkerState) {
	ps := &w.scratch.parallel
	jt := &w.scratch.jointTree
	c := &ps.ctx
	manifolds := c.manifolds
	pinchPairs := c.pinchPairs
	joints := c.joints
	activeAreas := c.activeAreas
	starts := c.starts
	deltas := c.deltas
	gx, gy, subH, invSubH := c.gx, c.gy, c.subH, c.invSubH
	substeps, velIters, jointIters, pushIters, relaxIters := c.substeps, c.velIters, c.jointIters, c.pushIters, c.relaxIters
	hasWarm, warmRatio, subScale := c.hasWarm, c.warmRatio, c.subScale

	islBodies := ps.bodyPool[sp.bodyStart:sp.bodyEnd]
	islManifolds := ps.manifoldPool[sp.manifoldStart:sp.manifoldEnd]
	islPinches := ps.pinchPool[sp.pinchStart:sp.pinchEnd]
	islJoints := ps.jointPool[sp.jointStart:sp.jointEnd]
	velOrder := ps.velTreePool[sp.velTreeStart:sp.velTreeEnd]
	rigidOrder := velOrder
	if jt.hasSoft {
		rigidOrder = ps.rigidTreePool[sp.rigidTreeStart:sp.rigidTreeEnd]
	}
	// Copy the island's manifolds into a contiguous worker-local slice when
	// there are no pinch pairs (which reference global manifold indices),
	// keeping all hot manifold reads/writes in worker-private L1 cache with
	// zero cross-core cache-line sharing.
	useLocal := len(islPinches) == 0 && len(islManifolds) > 0
	var localM []rigidManifold
	if useLocal {
		if cap(ws.manifolds) < len(islManifolds) {
			ws.manifolds = make([]rigidManifold, len(islManifolds))
		} else {
			ws.manifolds = ws.manifolds[:len(islManifolds)]
		}
		localM = ws.manifolds
		for k, mi := range islManifolds {
			localM[k] = manifolds[mi]
		}
	}

	for sub := range substeps {
		for _, bi := range islBodies {
			w.integrateBodyVelocity2D(w.Bodies[bi], activeAreas, gx, gy, subH)
		}
		if sub == 0 {
			if useLocal {
				if hasWarm {
					for k := range localM {
						w.warmStartSingleManifold(&localM[k], warmRatio)
					}
				}
				for k := range localM {
					m := &localM[k]
					for p := range m.count {
						m.points[p].warmPn = m.points[p].pn
						m.points[p].warmPt = m.points[p].pt
					}
				}
			} else {
				if hasWarm {
					for _, mi := range islManifolds {
						w.warmStartSingleManifold(&manifolds[mi], warmRatio)
					}
				}
				for _, mi := range islManifolds {
					m := &manifolds[mi]
					for p := range m.count {
						m.points[p].warmPn = m.points[p].pn
						m.points[p].warmPt = m.points[p].pt
					}
				}
			}
		} else if useLocal {
			for k := range localM {
				applyManifoldWarmStart(&localM[k], deltas)
			}
		} else {
			for _, mi := range islManifolds {
				applyManifoldWarmStart(&manifolds[mi], deltas)
			}
		}
		for _, ji := range islJoints {
			joints[ji].preStep(subH)
		}
		for iter := range velIters {
			if useLocal {
				if (sub+iter)&1 == 0 {
					for k := range localM {
						solveManifoldVelocitySubstep(&localM[k], deltas, invSubH)
					}
				} else {
					for k := len(localM) - 1; k >= 0; k-- {
						solveManifoldVelocitySubstep(&localM[k], deltas, invSubH)
					}
				}
			} else {
				if (sub+iter)&1 == 0 {
					for _, mi := range islManifolds {
						solveManifoldVelocitySubstep(&manifolds[mi], deltas, invSubH)
					}
				} else {
					for idx := len(islManifolds) - 1; idx >= 0; idx-- {
						solveManifoldVelocitySubstep(&manifolds[islManifolds[idx]], deltas, invSubH)
					}
				}
				for _, pi := range islPinches {
					pp := pinchPairs[pi]
					solvePinchPairVelocity(&manifolds[pp[0]], &manifolds[pp[1]], w.Bodies[pp[2]], deltas, invSubH)
				}
			}
			if iter < jointIters {
				if len(velOrder) > 0 {
					jt.solveOrder(w, deltas, jointTreeVelocity, subH, velOrder, &ws.tree)
				}
				if (sub+iter)&1 == 0 {
					for _, ji := range islJoints {
						j := joints[ji]
						skipAnchor := jt.inTree[ji]
						if sj, ok := j.(substepJoint2D); ok {
							sj.solveVelocitySubstep(skipAnchor)
						} else {
							j.solveVelocity()
						}
					}
				} else {
					for idx := len(islJoints) - 1; idx >= 0; idx-- {
						ji := islJoints[idx]
						j := joints[ji]
						skipAnchor := jt.inTree[ji]
						if sj, ok := j.(substepJoint2D); ok {
							sj.solveVelocitySubstep(skipAnchor)
						} else {
							j.solveVelocity()
						}
					}
				}
			}
		}
		for iter := velIters; iter < jointIters; iter++ {
			if len(velOrder) > 0 {
				jt.solveOrder(w, deltas, jointTreeVelocity, subH, velOrder, &ws.tree)
			}
			for _, ji := range islJoints {
				j := joints[ji]
				skipAnchor := jt.inTree[ji]
				if sj, ok := j.(substepJoint2D); ok {
					sj.solveVelocitySubstep(skipAnchor)
				} else {
					j.solveVelocity()
				}
			}
		}

		for _, bi := range islBodies {
			deltas[bi].pvx = 0
			deltas[bi].pvy = 0
			deltas[bi].pav = 0
		}
		if useLocal {
			for k := range localM {
				localM[k].points[0].pushPn = 0
				localM[k].points[1].pushPn = 0
			}
		} else {
			for _, mi := range islManifolds {
				manifolds[mi].points[0].pushPn = 0
				manifolds[mi].points[1].pushPn = 0
			}
		}
		for iter := range pushIters {
			if useLocal {
				if (sub+iter)&1 == 0 {
					for k := range localM {
						solveManifoldPushOut(&localM[k], deltas)
					}
				} else {
					for k := len(localM) - 1; k >= 0; k-- {
						solveManifoldPushOut(&localM[k], deltas)
					}
				}
			} else {
				if (sub+iter)&1 == 0 {
					for _, mi := range islManifolds {
						solveManifoldPushOut(&manifolds[mi], deltas)
					}
				} else {
					for idx := len(islManifolds) - 1; idx >= 0; idx-- {
						solveManifoldPushOut(&manifolds[islManifolds[idx]], deltas)
					}
				}
				for _, pi := range islPinches {
					pp := pinchPairs[pi]
					solvePinchPairPushOut(&manifolds[pp[0]], &manifolds[pp[1]], w.Bodies[pp[2]], deltas)
				}
			}
			if len(rigidOrder) > 0 {
				jt.solveOrder(w, deltas, jointTreePushOut, subH, rigidOrder, &ws.tree)
			}
			for _, ji := range islJoints {
				skipAnchor := jt.inTree[ji]
				if sj, ok := joints[ji].(substepJoint2D); ok {
					sj.solvePushOut(deltas, skipAnchor)
				}
			}
		}

		for _, bi := range islBodies {
			b := w.Bodies[bi]
			d := &deltas[bi]
			b.X = float32(float64(b.X) + float64((float64(b.VX)+d.pvx)*subH))
			b.Y = float32(float64(b.Y) + float64((float64(b.VY)+d.pvy)*subH))
			b.Angle = float32(float64(b.Angle) + float64((float64(b.AngularVel)+d.pav)*subH))
			updateBodyDelta(d, b, starts[bi])
		}

		for iter := range relaxIters {
			if useLocal {
				if (sub+iter)&1 == 0 {
					for k := len(localM) - 1; k >= 0; k-- {
						solveManifoldVelocitySubstep(&localM[k], deltas, invSubH)
					}
				} else {
					for k := range localM {
						solveManifoldVelocitySubstep(&localM[k], deltas, invSubH)
					}
				}
			} else {
				if (sub+iter)&1 == 0 {
					for idx := len(islManifolds) - 1; idx >= 0; idx-- {
						solveManifoldVelocitySubstep(&manifolds[islManifolds[idx]], deltas, invSubH)
					}
				} else {
					for _, mi := range islManifolds {
						solveManifoldVelocitySubstep(&manifolds[mi], deltas, invSubH)
					}
				}
				for _, pi := range islPinches {
					pp := pinchPairs[pi]
					solvePinchPairVelocity(&manifolds[pp[0]], &manifolds[pp[1]], w.Bodies[pp[2]], deltas, invSubH)
				}
			}
			if len(rigidOrder) > 0 {
				jt.solveOrder(w, deltas, jointTreeRelax, subH, rigidOrder, &ws.tree)
			}
			for _, ji := range islJoints {
				skipAnchor := jt.inTree[ji]
				if sj, ok := joints[ji].(substepJoint2D); ok {
					sj.solveRelax(skipAnchor)
				}
			}
		}

		if useLocal {
			for k := range localM {
				m := &localM[k]
				for p := range m.count {
					m.points[p].totalPn += m.points[p].pn
					if sub > 0 {
						m.points[p].warmPn = m.points[p].pn
						m.points[p].warmPt = m.points[p].pt
					}
				}
			}
		} else {
			for _, mi := range islManifolds {
				m := &manifolds[mi]
				for p := range m.count {
					m.points[p].totalPn += m.points[p].pn
					if sub > 0 {
						m.points[p].warmPn = m.points[p].pn
						m.points[p].warmPt = m.points[p].pt
					}
				}
			}
		}
	}

	for _, bi := range islBodies {
		b := w.Bodies[bi]
		b.forceX = 0
		b.forceY = 0
		b.torque = 0
	}
	if useLocal {
		for k, mi := range islManifolds {
			m := &localM[k]
			for p := range m.count {
				m.points[p].cachePn = m.points[p].pn * subScale
				m.points[p].cachePt = m.points[p].pt * subScale
			}
			manifolds[mi] = *m
		}
	} else {
		for _, mi := range islManifolds {
			m := &manifolds[mi]
			for p := range m.count {
				m.points[p].cachePn = m.points[p].pn * subScale
				m.points[p].cachePt = m.points[p].pt * subScale
			}
		}
	}
}

func (w *RigidWorld) solveIslandPreRelax(sp *rigidIslandSpan, sub int, ws *jointTreeWorkerScratch) {
	ps := &w.scratch.parallel
	jt := &w.scratch.jointTree
	c := &ps.ctx
	manifolds := c.manifolds
	pinchPairs := c.pinchPairs
	joints := c.joints
	activeAreas := c.activeAreas
	starts := c.starts
	deltas := c.deltas
	gx, gy, subH, invSubH := c.gx, c.gy, c.subH, c.invSubH
	velIters, jointIters, pushIters := c.velIters, c.jointIters, c.pushIters
	hasWarm, warmRatio := c.hasWarm, c.warmRatio

	islBodies := ps.bodyPool[sp.bodyStart:sp.bodyEnd]
	islManifolds := ps.manifoldPool[sp.manifoldStart:sp.manifoldEnd]
	islPinches := ps.pinchPool[sp.pinchStart:sp.pinchEnd]
	islJoints := ps.jointPool[sp.jointStart:sp.jointEnd]
	velOrder := ps.velTreePool[sp.velTreeStart:sp.velTreeEnd]
	rigidOrder := velOrder
	if jt.hasSoft {
		rigidOrder = ps.rigidTreePool[sp.rigidTreeStart:sp.rigidTreeEnd]
	}

	for _, bi := range islBodies {
		w.integrateBodyVelocity2D(w.Bodies[bi], activeAreas, gx, gy, subH)
	}
	if sub == 0 {
		if hasWarm {
			for _, mi := range islManifolds {
				w.warmStartSingleManifold(&manifolds[mi], warmRatio)
			}
		}
		for _, mi := range islManifolds {
			m := &manifolds[mi]
			for k := range m.count {
				m.points[k].warmPn = m.points[k].pn
				m.points[k].warmPt = m.points[k].pt
			}
		}
	} else {
		for _, mi := range islManifolds {
			applyManifoldWarmStart(&manifolds[mi], deltas)
		}
	}
	for _, ji := range islJoints {
		joints[ji].preStep(subH)
	}
	for iter := range velIters {
		if (sub+iter)&1 == 0 {
			for _, mi := range islManifolds {
				solveManifoldVelocitySubstep(&manifolds[mi], deltas, invSubH)
			}
		} else {
			for idx := len(islManifolds) - 1; idx >= 0; idx-- {
				solveManifoldVelocitySubstep(&manifolds[islManifolds[idx]], deltas, invSubH)
			}
		}
		for _, pi := range islPinches {
			pp := pinchPairs[pi]
			solvePinchPairVelocity(&manifolds[pp[0]], &manifolds[pp[1]], w.Bodies[pp[2]], deltas, invSubH)
		}
		if iter < jointIters {
			if len(velOrder) > 0 {
				jt.solveOrder(w, deltas, jointTreeVelocity, subH, velOrder, ws)
			}
			if (sub+iter)&1 == 0 {
				for _, ji := range islJoints {
					j := joints[ji]
					skipAnchor := jt.inTree[ji]
					if sj, ok := j.(substepJoint2D); ok {
						sj.solveVelocitySubstep(skipAnchor)
					} else {
						j.solveVelocity()
					}
				}
			} else {
				for idx := len(islJoints) - 1; idx >= 0; idx-- {
					ji := islJoints[idx]
					j := joints[ji]
					skipAnchor := jt.inTree[ji]
					if sj, ok := j.(substepJoint2D); ok {
						sj.solveVelocitySubstep(skipAnchor)
					} else {
						j.solveVelocity()
					}
				}
			}
		}
	}
	for iter := velIters; iter < jointIters; iter++ {
		if len(velOrder) > 0 {
			jt.solveOrder(w, deltas, jointTreeVelocity, subH, velOrder, ws)
		}
		for _, ji := range islJoints {
			j := joints[ji]
			skipAnchor := jt.inTree[ji]
			if sj, ok := j.(substepJoint2D); ok {
				sj.solveVelocitySubstep(skipAnchor)
			} else {
				j.solveVelocity()
			}
		}
	}

	for _, bi := range islBodies {
		deltas[bi].pvx = 0
		deltas[bi].pvy = 0
		deltas[bi].pav = 0
	}
	for _, mi := range islManifolds {
		m := &manifolds[mi]
		m.points[0].pushPn = 0
		m.points[1].pushPn = 0
	}
	for iter := range pushIters {
		if (sub+iter)&1 == 0 {
			for _, mi := range islManifolds {
				solveManifoldPushOut(&manifolds[mi], deltas)
			}
		} else {
			for idx := len(islManifolds) - 1; idx >= 0; idx-- {
				solveManifoldPushOut(&manifolds[islManifolds[idx]], deltas)
			}
		}
		for _, pi := range islPinches {
			pp := pinchPairs[pi]
			solvePinchPairPushOut(&manifolds[pp[0]], &manifolds[pp[1]], w.Bodies[pp[2]], deltas)
		}
		if len(rigidOrder) > 0 {
			jt.solveOrder(w, deltas, jointTreePushOut, subH, rigidOrder, ws)
		}
		for _, ji := range islJoints {
			skipAnchor := jt.inTree[ji]
			if sj, ok := joints[ji].(substepJoint2D); ok {
				sj.solvePushOut(deltas, skipAnchor)
			}
		}
	}

	for _, bi := range islBodies {
		b := w.Bodies[bi]
		d := &deltas[bi]
		b.X = float32(float64(b.X) + float64((float64(b.VX)+d.pvx)*subH))
		b.Y = float32(float64(b.Y) + float64((float64(b.VY)+d.pvy)*subH))
		b.Angle = float32(float64(b.Angle) + float64((float64(b.AngularVel)+d.pav)*subH))
		updateBodyDelta(d, b, starts[bi])
	}
}

func (w *RigidWorld) solveIslandRelax(sp *rigidIslandSpan, sub int, ws *jointTreeWorkerScratch) {
	ps := &w.scratch.parallel
	jt := &w.scratch.jointTree
	c := &ps.ctx
	manifolds := c.manifolds
	pinchPairs := c.pinchPairs
	joints := c.joints
	deltas := c.deltas
	subH, invSubH, relaxIters := c.subH, c.invSubH, c.relaxIters

	islManifolds := ps.manifoldPool[sp.manifoldStart:sp.manifoldEnd]
	islPinches := ps.pinchPool[sp.pinchStart:sp.pinchEnd]
	islJoints := ps.jointPool[sp.jointStart:sp.jointEnd]
	rigidOrder := ps.velTreePool[sp.velTreeStart:sp.velTreeEnd]
	if jt.hasSoft {
		rigidOrder = ps.rigidTreePool[sp.rigidTreeStart:sp.rigidTreeEnd]
	}
	for iter := range relaxIters {
		if (sub+iter)&1 == 0 {
			for idx := len(islManifolds) - 1; idx >= 0; idx-- {
				solveManifoldVelocitySubstep(&manifolds[islManifolds[idx]], deltas, invSubH)
			}
		} else {
			for _, mi := range islManifolds {
				solveManifoldVelocitySubstep(&manifolds[mi], deltas, invSubH)
			}
		}
		for _, pi := range islPinches {
			pp := pinchPairs[pi]
			solvePinchPairVelocity(&manifolds[pp[0]], &manifolds[pp[1]], w.Bodies[pp[2]], deltas, invSubH)
		}
		if len(rigidOrder) > 0 {
			jt.solveOrder(w, deltas, jointTreeRelax, subH, rigidOrder, ws)
		}
		for _, ji := range islJoints {
			skipAnchor := jt.inTree[ji]
			if sj, ok := joints[ji].(substepJoint2D); ok {
				sj.solveRelax(skipAnchor)
			}
		}
	}
	for _, mi := range islManifolds {
		m := &manifolds[mi]
		for k := range m.count {
			m.points[k].totalPn += m.points[k].pn
			if sub > 0 {
				m.points[k].warmPn = m.points[k].pn
				m.points[k].warmPt = m.points[k].pt
			}
		}
	}
}

func (w *RigidWorld) runIslandWorkerRange(wid, lo, hi int) {
	ps := &w.scratch.parallel
	ws := &ps.workerStates[wid]
	switch ps.ctx.mode {
	case rigidParallelAllSubsteps:
		for k := lo; k < hi; k++ {
			w.solveIslandAllSubstepsLocal(&ps.islands[k], ws)
		}
	case rigidParallelPreRelax:
		sub := ps.ctx.sub
		for k := lo; k < hi; k++ {
			w.solveIslandPreRelax(&ps.islands[k], sub, &ws.tree)
		}
	case rigidParallelRelax:
		sub := ps.ctx.sub
		for k := lo; k < hi; k++ {
			w.solveIslandRelax(&ps.islands[k], sub, &ws.tree)
		}
	}
}

func (w *RigidWorld) dispatchIslands2D(numIslands, numWorkers int, mode rigidParallelMode, sub int) {
	ps := &w.scratch.parallel
	ps.ctx.mode = mode
	ps.ctx.sub = sub
	totalWeight := 0
	for k := range numIslands {
		is := &ps.islands[k]
		totalWeight += max(1, (is.manifoldEnd-is.manifoldStart)+(is.jointEnd-is.jointStart))
	}
	if cap(ps.workerRanges) < numWorkers {
		ps.workerRanges = make([]rigidIslandRange, numWorkers)
	} else {
		ps.workerRanges = ps.workerRanges[:numWorkers]
	}
	start := 0
	for wid := range numWorkers {
		end := numIslands
		if wid < numWorkers-1 {
			remWorkers := numWorkers - wid
			target := max(1, totalWeight/remWorkers)
			acc := 0
			end = start
			for end < numIslands-(remWorkers-1) && acc < target {
				is := &ps.islands[end]
				acc += max(1, (is.manifoldEnd-is.manifoldStart)+(is.jointEnd-is.jointStart))
				end++
			}
			totalWeight -= acc
		}
		ps.workerRanges[wid] = rigidIslandRange{lo: start, hi: end}
		start = end
	}
	ps.dispatch.w = w
	workpool.Run(numWorkers, numWorkers, &ps.dispatch)
}

// solveSubstepsParallel solves independent islands in parallel across up to
// w.Workers goroutines, producing bit-identical results to the sequential
// substep loop. Returns true if solved in parallel, false if the caller should
// run the sequential loop (e.g. Workers <= 1 or <= 1 constrained island).
func (w *RigidWorld) solveSubstepsParallel(
	manifolds []rigidManifold,
	pinchPairs [][3]int,
	joints []Joint,
	activeAreas []activeAreaEntry,
	starts []rigidPose,
	deltas []rigidBodyDelta,
	gx, gy, h, subH, invSubH float64,
	substeps, velIters, jointIters, pushIters, relaxIters int,
) bool {
	if w.Workers <= 1 || runtime.GOARCH == "wasm" || (len(manifolds) == 0 && len(joints) == 0) {
		return false
	}
	numIslands := w.buildSolverIslands(manifolds, pinchPairs, joints)
	if numIslands <= 1 {
		return false
	}

	ps := &w.scratch.parallel
	jt := &w.scratch.jointTree
	if len(jt.edges) > 0 {
		jt.prepareBodyBuffers(len(w.Bodies))
	}

	hasWarm := len(w.contacts) > 0 && w.lastDt > 0
	var warmRatio float64
	if hasWarm {
		w.indexContacts()
		warmRatio = subH / w.lastDt
	}

	maxWorkers := max(64, runtime.GOMAXPROCS(0)*2)
	numWorkers := min(w.Workers, min(numIslands, maxWorkers))
	if cap(ps.workerStates) < numWorkers {
		ps.workerStates = make([]rigidWorkerState, numWorkers)
	} else {
		ps.workerStates = ps.workerStates[:numWorkers]
	}

	subScale := float64(substeps)
	ps.ctx = rigidParallelCtx{
		manifolds:   manifolds,
		pinchPairs:  pinchPairs,
		joints:      joints,
		activeAreas: activeAreas,
		starts:      starts,
		deltas:      deltas,
		gx:          gx,
		gy:          gy,
		subH:        subH,
		invSubH:     invSubH,
		subScale:    subScale,
		warmRatio:   warmRatio,
		hasWarm:     hasWarm,
		substeps:    substeps,
		velIters:    velIters,
		jointIters:  jointIters,
		pushIters:   pushIters,
		relaxIters:  relaxIters,
	}

	// Integrate unconstrained free awake dynamic bodies (zero contacts/joints).
	for _, bi := range ps.freeBodies {
		b := w.Bodies[bi]
		d := &deltas[bi]
		for range substeps {
			w.integrateBodyVelocity2D(b, activeAreas, gx, gy, subH)
			d.pvx, d.pvy, d.pav = 0, 0, 0
			b.X = float32(float64(b.X) + float64((float64(b.VX)+d.pvx)*subH))
			b.Y = float32(float64(b.Y) + float64((float64(b.VY)+d.pvy)*subH))
			b.Angle = float32(float64(b.Angle) + float64((float64(b.AngularVel)+d.pav)*subH))
			updateBodyDelta(d, b, starts[bi])
		}
		b.forceX = 0
		b.forceY = 0
		b.torque = 0
	}

	hasKinematic := len(w.bp.movableList) > len(w.bp.awakeDynList)
	if !hasKinematic {
		// Fast path: no kinematic bodies in the world, so all substeps of each
		// island execute inside a single fork-join barrier with worker-local
		// manifold buffers.
		w.dispatchIslands2D(numIslands, numWorkers, rigidParallelAllSubsteps, 0)
		ps.ctx = rigidParallelCtx{}
		return true
	}

	// Kinematic bodies share read-only poses/deltas across islands within a
	// substep and advance once per substep between position integration and
	// relaxation.
	for sub := range substeps {
		lastSub := sub == substeps-1
		w.dispatchIslands2D(numIslands, numWorkers, rigidParallelPreRelax, sub)
		for _, bi := range w.bp.movableList {
			b := w.Bodies[bi]
			if !b.Kinematic {
				continue
			}
			d := &deltas[bi]
			d.pvx, d.pvy, d.pav = 0, 0, 0
			if b.targetPending && lastSub {
				b.X, b.Y, b.Angle = b.target.x, b.target.y, b.target.angle
				b.targetPending = false
			} else {
				b.X = float32(float64(b.X) + float64((float64(b.VX)+d.pvx)*subH))
				b.Y = float32(float64(b.Y) + float64((float64(b.VY)+d.pvy)*subH))
				b.Angle = float32(float64(b.Angle) + float64((float64(b.AngularVel)+d.pav)*subH))
			}
			updateBodyDelta(d, b, starts[bi])
		}
		w.dispatchIslands2D(numIslands, numWorkers, rigidParallelRelax, sub)
	}
	for k := range numIslands {
		sp := &ps.islands[k]
		for _, bi := range ps.bodyPool[sp.bodyStart:sp.bodyEnd] {
			b := w.Bodies[bi]
			b.forceX = 0
			b.forceY = 0
			b.torque = 0
		}
		for _, mi := range ps.manifoldPool[sp.manifoldStart:sp.manifoldEnd] {
			m := &manifolds[mi]
			for p := range m.count {
				m.points[p].cachePn = m.points[p].pn * subScale
				m.points[p].cachePt = m.points[p].pt * subScale
			}
		}
	}
	ps.ctx = rigidParallelCtx{}
	return true
}

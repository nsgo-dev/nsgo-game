package physics3d

// ShiftOrigin translates the entire physics world in place by delta (additive
// shift: newPos = oldPos + delta) for floating-origin rebasing.
//
// All dynamic, kinematic, static, and trigger rigid bodies, world-anchored
// joints, static TriMeshCollider/HeightfieldCollider/VoxelCollider origins and
// bounds, broadphase AABB proxies, active contact records, and cached contact
// events are updated in place while keeping sleeping bodies and sleeping
// islands asleep and preserving warm-start contact impulses.
//
// Zero or non-finite deltas are ignored without modifying w.
func (w *World) ShiftOrigin(delta Vec3) {
	if w == nil || delta == (Vec3{}) || !isFiniteVec(delta) {
		return
	}

	// 1. Translate rigid bodies in place while preserving lastPos consistency
	// so movedSinceStep() stays false and sleeping islands remain asleep.
	for _, b := range w.bodies {
		if b == nil {
			continue
		}
		b.Pos = b.Pos.Add(delta)
		if b.havePose {
			b.lastPos = b.lastPos.Add(delta)
		}
		if b.Area.PointGravity {
			b.Area.GravityPoint = b.Area.GravityPoint.Add(delta)
		}
	}
	for i := range w.stepStartPos {
		w.stepStartPos[i] = w.stepStartPos[i].Add(delta)
	}

	// 2. Translate world-anchored joints and world-space joint reference state
	// without disturbing body-relative anchors or accumulated warm-start impulses.
	for _, j := range w.joints {
		shiftJointOrigin(j, delta)
	}

	// 3. Translate static world-space colliders (TriMesh, Heightfield, Voxel)
	// in place without waking sleeping bodies.
	if len(w.triMeshes) > 0 {
		var seen map[*TriMeshCollider]struct{}
		if len(w.triMeshes) > 1 {
			seen = make(map[*TriMeshCollider]struct{}, len(w.triMeshes))
		}
		for _, tm := range w.triMeshes {
			if tm == nil {
				continue
			}
			if seen != nil {
				if _, dup := seen[tm]; dup {
					continue
				}
				seen[tm] = struct{}{}
			}
			tm.shiftOriginInPlace(delta)
		}
	}
	if len(w.heightfields) > 0 {
		var seen map[*HeightfieldCollider]struct{}
		if len(w.heightfields) > 1 {
			seen = make(map[*HeightfieldCollider]struct{}, len(w.heightfields))
		}
		for _, hf := range w.heightfields {
			if hf == nil {
				continue
			}
			if seen != nil {
				if _, dup := seen[hf]; dup {
					continue
				}
				seen[hf] = struct{}{}
			}
			hf.shiftOriginInPlace(delta)
		}
	}
	if len(w.voxels) > 0 {
		var seen map[*VoxelCollider]struct{}
		if len(w.voxels) > 1 {
			seen = make(map[*VoxelCollider]struct{}, len(w.voxels))
		}
		for _, vc := range w.voxels {
			if vc == nil {
				continue
			}
			if seen != nil {
				if _, dup := seen[vc]; dup {
					continue
				}
				seen[vc] = struct{}{}
			}
			vc.Origin = vc.Origin.Add(delta)
		}
	}

	// 4. Update broadphase proxies and AABB trees in place without churning tree
	// topology or marking bodies changed.
	if w.bp.initialized {
		w.bp.shiftOrigin(w, delta)
	}

	// 5. Translate cached world-space contact points on active contact records
	// and cached ContactStay events (warm-start cache w.cache stores body-local
	// points localA/localB and normals/impulses, which are translation-invariant).
	for k, rec := range w.activeContacts {
		rec.point = rec.point.Add(delta)
		w.activeContacts[k] = rec
	}
	for k, rec := range w.nextActiveContacts {
		rec.point = rec.point.Add(delta)
		w.nextActiveContacts[k] = rec
	}
	for i := range w.contactEvents {
		w.contactEvents[i].Point = w.contactEvents[i].Point.Add(delta)
	}
}

type jointOriginShifter interface {
	ShiftOrigin(delta Vec3)
}

func shiftJointOrigin(j Joint3D, delta Vec3) {
	if j == nil {
		return
	}
	switch jt := j.(type) {
	case *DistanceJoint:
		if jt.BodyA == nil {
			jt.LocalAnchorA = jt.LocalAnchorA.Add(delta)
		}
		if jt.BodyB == nil {
			jt.LocalAnchorB = jt.LocalAnchorB.Add(delta)
		}
	case *BallJoint:
		if jt.BodyA == nil {
			jt.LocalAnchorA = jt.LocalAnchorA.Add(delta)
		}
		if jt.BodyB == nil {
			jt.LocalAnchorB = jt.LocalAnchorB.Add(delta)
		}
	case *HingeJoint:
		if jt.BodyA == nil {
			jt.LocalAnchorA = jt.LocalAnchorA.Add(delta)
		}
		if jt.BodyB == nil {
			jt.LocalAnchorB = jt.LocalAnchorB.Add(delta)
		}
	case *SliderJoint:
		if jt.BodyA == nil {
			jt.LocalAnchorA = jt.LocalAnchorA.Add(delta)
		}
		if jt.BodyB == nil {
			jt.LocalAnchorB = jt.LocalAnchorB.Add(delta)
		}
	case *FixedJoint:
		if jt.BodyA == nil {
			jt.LocalAnchorA = jt.LocalAnchorA.Add(delta)
		}
		if jt.BodyB == nil {
			jt.LocalAnchorB = jt.LocalAnchorB.Add(delta)
		}
	case *SwingTwistJoint:
		if jt.BodyA == nil {
			jt.LocalAnchorA = jt.LocalAnchorA.Add(delta)
		}
		if jt.BodyB == nil {
			jt.LocalAnchorB = jt.LocalAnchorB.Add(delta)
		}
	case *SixDOFJoint:
		if jt.BodyA == nil {
			jt.LocalAnchorA = jt.LocalAnchorA.Add(delta)
		}
		if jt.BodyB == nil {
			jt.LocalAnchorB = jt.LocalAnchorB.Add(delta)
		}
	case *GearJoint:
		// Pure rotational coupling; translation-invariant.
	case *RackAndPinionJoint:
		if jt.refInitialized {
			jt.refPosB = jt.refPosB.Add(delta)
		}
	case *PulleyJoint:
		jt.WorldAnchorA = jt.WorldAnchorA.Add(delta)
		jt.WorldAnchorB = jt.WorldAnchorB.Add(delta)
	case *PathJoint:
		if jt.BodyA == nil {
			if len(jt.Points) > 0 {
				for i := range jt.Points {
					jt.Points[i] = jt.Points[i].Add(delta)
				}
			} else {
				jt.LocalAnchorA = jt.LocalAnchorA.Add(delta)
			}
		}
	default:
		if s, ok := j.(jointOriginShifter); ok {
			s.ShiftOrigin(delta)
		}
	}
}

func (tm *TriMeshCollider) shiftOriginInPlace(delta Vec3) {
	if tm == nil {
		return
	}
	for i := range tm.Triangles {
		tri := &tm.Triangles[i]
		tri.A = tri.A.Add(delta)
		tri.B = tri.B.Add(delta)
		tri.C = tri.C.Add(delta)
	}
	switch {
	case len(tm.Triangles) == 0:
		tm.nodes = nil
		tm.triOrder = nil
		tm.Bounds = Box{}
	case len(tm.nodes) == 0 || len(tm.triOrder) != len(tm.Triangles):
		tm.rebuildBVH()
	default:
		tm.refitNodes()
	}
}

func (hf *HeightfieldCollider) shiftOriginInPlace(delta Vec3) {
	if hf == nil {
		return
	}
	hf.Origin = hf.Origin.Add(delta)
	if !hf.valid() {
		hf.Bounds = Box{}
		return
	}
	if len(hf.rowMinY) != hf.Rows || len(hf.rowMaxY) != hf.Rows {
		hf.initRowBounds()
	}
	hf.recomputeBoundsFromRows()
}

func (bp *broadphase3D) shiftOrigin(w *World, delta Vec3) {
	if len(bp.bodyProxies) != len(w.bodies) ||
		len(bp.triMeshProxies) != len(w.triMeshes) ||
		len(bp.hfProxies) != len(w.heightfields) {
		bp.rebuild(w)
		return
	}

	for _, pid := range bp.bodyProxies {
		p := &bp.proxies[pid]
		b := p.body
		if b == nil {
			continue
		}
		p.cachedPos = p.cachedPos.Add(delta)
		p.prevPos = p.prevPos.Add(delta)
		ws := b.WorldShape()
		wb := ws.Bounds()
		p.worldShape = ws
		p.worldBounds = wb
		if p.nodeID == aabbNullNode {
			continue
		}
		if !boxIsFinite(wb) {
			if p.inDynamic {
				bp.dynamicTree.destroyProxy(p.nodeID)
			} else if !bp.staticDirty {
				bp.staticTree.destroyProxy(p.nodeID)
			}
			p.nodeID = aabbNullNode
			continue
		}
		if p.inDynamic {
			bp.dynamicTree.nodes[p.nodeID].bounds = aabbBoundsFromBox(wb, broadphaseDynamicMargin)
		} else if !bp.staticDirty {
			bp.staticTree.nodes[p.nodeID].bounds = aabbBoundsFromBox(wb, 0)
		}
	}

	if !bp.staticDirty {
		for _, pid := range bp.triMeshProxies {
			p := &bp.proxies[pid]
			if p.nodeID == aabbNullNode {
				continue
			}
			if !p.triMesh.hasValidBVH() {
				bp.staticTree.destroyProxy(p.nodeID)
				p.nodeID = aabbNullNode
				continue
			}
			bp.staticTree.nodes[p.nodeID].bounds = aabbBoundsFromBox(p.triMesh.Bounds, 0)
		}
		for _, pid := range bp.hfProxies {
			p := &bp.proxies[pid]
			if p.nodeID == aabbNullNode {
				continue
			}
			if p.heightfield == nil || !p.heightfield.valid() || !boxIsFinite(p.heightfield.Bounds) {
				bp.staticTree.destroyProxy(p.nodeID)
				p.nodeID = aabbNullNode
				continue
			}
			bp.staticTree.nodes[p.nodeID].bounds = aabbBoundsFromBox(p.heightfield.Bounds, 0)
		}
		bp.staticTree.refitInternalBounds()
	}

	bp.dynamicTree.refitInternalBounds()
}

func (t *aabbTree) refitInternalBounds() {
	if len(t.nodes) == 0 || t.root == aabbNullNode {
		return
	}
	t.refitSubtree(t.root)
}

func (t *aabbTree) refitSubtree(id int32) aabbBounds {
	n := &t.nodes[id]
	if n.child1 == aabbNullNode {
		return n.bounds
	}
	b1 := t.refitSubtree(n.child1)
	b2 := t.refitSubtree(n.child2)
	u := unionAABB(b1, b2)
	t.nodes[id].bounds = u
	return u
}

// ShiftOrigin translates all XPBD particles, anchors and cached rigid-body pose history
// in sw by delta (additive shift: newPos = oldPos + delta) for floating-origin
// rebasing. Does not shift sw.World; call sw.World.ShiftOrigin(delta)
// separately to avoid double-shifting shared rigid worlds.
//
// Zero or non-finite deltas are ignored without modifying sw.
func (sw *SoftWorld) ShiftOrigin(delta Vec3) {
	if sw == nil || delta == (Vec3{}) || !isFiniteVec(delta) {
		return
	}
	for i := range sw.Particles {
		sw.Particles[i].Pos = sw.Particles[i].Pos.Add(delta)
		sw.Particles[i].PrevPos = sw.Particles[i].PrevPos.Add(delta)
	}
	d64 := toVec3d(delta)
	for b, h := range sw.bodyHistory {
		h.pos = h.pos.add(d64)
		sw.bodyHistory[b] = h
	}
	for i := range sw.Attachments {
		if sw.Attachments[i].Body == nil {
			sw.Attachments[i].LocalAnchor = sw.Attachments[i].LocalAnchor.Add(delta)
		}
	}
	for i := range sw.Anchors {
		a := &sw.Anchors[i]
		a.Anchor = a.Anchor.Add(delta)
		a.from = a.from.Add(delta)
	}
}

// ShiftOrigin translates c's world-space position and cached moving-platform,
// ground-weight, push, and slide-collision coordinates by delta (additive
// shift: newPos = oldPos + delta) for floating-origin rebasing so moving
// platform carry and resting ground loads remain continuous across rebases.
//
// Zero or non-finite deltas are ignored without modifying c.
func (c *CharacterController) ShiftOrigin(delta Vec3) {
	if c == nil || delta == (Vec3{}) || !isFiniteVec(delta) {
		return
	}
	c.Pos = c.Pos.Add(delta)
	if c.hasGroundPose {
		c.groundBodyPos = c.groundBodyPos.Add(delta)
	}
	for id, kp := range c.kinematicPoses {
		kp.pos = kp.pos.Add(delta)
		c.kinematicPoses[id] = kp
	}
	if c.weightBody != nil {
		c.weightPoint = c.weightPoint.Add(delta)
	}
	for i := range c.pushes {
		c.pushes[i].point = c.pushes[i].point.Add(delta)
	}
	for i := range c.slideCols {
		c.slideCols[i].Point = c.slideCols[i].Point.Add(delta)
	}
}

// ShiftOrigin translates r's cached world-space animation target bone
// positions by delta (additive shift: newPos = oldPos + delta) for
// floating-origin rebasing. Call r.World.ShiftOrigin(delta) to shift the
// ragdoll's rigid bodies and joints (including root drive joints).
//
// Zero or non-finite deltas are ignored without modifying r.
func (r *Ragdoll) ShiftOrigin(delta Vec3) {
	if r == nil || delta == (Vec3{}) || !isFiniteVec(delta) {
		return
	}
	if r.hasAnimPose {
		for i := range r.animPos {
			r.animPos[i] = r.animPos[i].Add(delta)
		}
	}
}

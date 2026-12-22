package scene3d

import "github.com/nsgo-dev/nsgo-game/pkg/math3d"

// ShiftOrigin translates all top-level nodes under s.Root() by delta (additive
// shift: newPos = oldPos + delta) for floating-origin rebasing, keeping
// s.Root() at the local origin and leaving descendant local transforms intact.
//
// Cached world transforms, world matrices, world bounds, and the dynamic BVH
// spatial index are updated in place without tearing down node IDs, BVH
// handles, tree topology, or scene attachments. Zero or non-finite deltas are
// ignored without modifying s.
func (s *Scene) ShiftOrigin(delta math3d.Vec3) {
	if s == nil || delta == (math3d.Vec3{}) || !delta.IsFinite() {
		return
	}
	root := s.Root()

	// Express the world-space shift in root's local frame (equals delta whenever
	// root has identity rotation and unit scale, the standard case).
	localDelta := delta
	if root.Local.Rot != math3d.QuatIdentity() && root.Local.Rot != (math3d.Quat{}) ||
		root.Local.Scale != (math3d.Vec3{X: 1, Y: 1, Z: 1}) && root.Local.Scale != (math3d.Vec3{}) {
		if invRoot, ok := root.WorldMatrix().Inverse(); ok && finiteMat4(invRoot) {
			if d := invRoot.TransformDir(delta); d.IsFinite() {
				localDelta = d
			}
		}
	}

	for _, c := range root.children {
		c.Local.Pos = c.Local.Pos.Add(localDelta)
		c.MarkDirty()
	}

	// Recompute exact full-precision world transforms and matrices in the
	// rebased coordinate frame.
	s.UpdateTransforms()

	// Update existing BVH leaves in place (preserving handles and tree
	// topology), refit internal BVH bounds bottom-up in O(N), and only then
	// insert any newly queued nodes so inserts see valid refitted ancestors.
	bvh := s.bvh
	needRefit := false
	var pending []*Node
	s.Walk(func(n *Node) bool {
		if n.hasBVH && bvh != nil {
			n.bvhQueued = false
			bounds := n.WorldBounds()
			if bounds.Empty() || !bounds.IsFinite() {
				bvh.Remove(n.bvhHandle)
				n.bvhHandle = BVHHandle{}
				n.hasBVH = false
				return true
			}
			if leaf, _ := bvh.lookupLeaf(n.bvhHandle); leaf != nil {
				leaf.tight = bounds
				fatMin, fatMax := fattenAABB(bounds, math3d.Vec3{})
				bvh.nodes[leaf.nodeIdx].fatMin = fatMin
				bvh.nodes[leaf.nodeIdx].fatMax = fatMax
				needRefit = true
				return true
			}
			n.bvhHandle = BVHHandle{}
			n.hasBVH = false
		}
		if n.bvhQueued {
			n.bvhQueued = false
			pending = append(pending, n)
		}
		return true
	})
	for i := range s.dirtyBVH {
		if n := s.dirtyBVH[i]; n != nil {
			n.bvhQueued = false
		}
		s.dirtyBVH[i] = nil
	}
	s.dirtyBVH = s.dirtyBVH[:0]

	if needRefit && bvh != nil {
		bvh.refitInternalBounds()
	}
	for _, n := range pending {
		s.syncNodeBVH(n)
	}
}

// ShiftOrigin translates all live leaf tight bounds and tree node fat bounds
// in b by delta in place without altering tree topology or invalidating any
// BVHHandle. Zero or non-finite deltas are ignored.
func (b *BVH) ShiftOrigin(delta math3d.Vec3) {
	if b == nil || b.count == 0 || delta == (math3d.Vec3{}) || !delta.IsFinite() {
		return
	}
	for i := range b.leaves {
		leaf := &b.leaves[i]
		if !leaf.alive {
			continue
		}
		tight := math3d.AABB{
			Min: leaf.tight.Min.Add(delta),
			Max: leaf.tight.Max.Add(delta),
		}
		if !tight.IsFinite() {
			continue
		}
		leaf.tight = tight
		if leaf.nodeIdx != bvhNull {
			fatMin, fatMax := fattenAABB(tight, math3d.Vec3{})
			b.nodes[leaf.nodeIdx].fatMin = fatMin
			b.nodes[leaf.nodeIdx].fatMax = fatMax
		}
	}
	b.refitInternalBounds()
}

func (b *BVH) refitInternalBounds() {
	if b == nil || b.root == bvhNull || len(b.nodes) == 0 {
		return
	}
	b.refitSubtree(b.root)
}

func (b *BVH) refitSubtree(idx int32) (math3d.Vec3, math3d.Vec3) {
	n := &b.nodes[idx]
	if n.left == bvhNull {
		return n.fatMin, n.fatMax
	}
	lMin, lMax := b.refitSubtree(n.left)
	rMin, rMax := b.refitSubtree(n.right)
	uMin, uMax := aabbUnion(lMin, lMax, rMin, rMax)
	b.nodes[idx].fatMin = uMin
	b.nodes[idx].fatMax = uMax
	return uMin, uMax
}

// ShiftOrigin translates c.Pos by delta for floating-origin rebasing.
// Zero or non-finite deltas are ignored.
func (c *Camera) ShiftOrigin(delta math3d.Vec3) {
	if c == nil || delta == (math3d.Vec3{}) || !delta.IsFinite() {
		return
	}
	c.Pos = c.Pos.Add(delta)
}

// ShiftOrigin translates c.Target and its damped desired target by delta for
// floating-origin rebasing. Zero or non-finite deltas are ignored.
func (c *OrbitController) ShiftOrigin(delta math3d.Vec3) {
	if c == nil || delta == (math3d.Vec3{}) || !delta.IsFinite() {
		return
	}
	c.Target = c.Target.Add(delta)
	if c.initialized {
		c.desiredTarget = c.desiredTarget.Add(delta)
	}
}

// ShiftOrigin translates c.Target and its damped desired target by delta for
// floating-origin rebasing. Zero or non-finite deltas are ignored.
func (c *ArcballController) ShiftOrigin(delta math3d.Vec3) {
	if c == nil || delta == (math3d.Vec3{}) || !delta.IsFinite() {
		return
	}
	c.Target = c.Target.Add(delta)
	if c.initialized {
		c.desiredTarget = c.desiredTarget.Add(delta)
	}
}

// ShiftOrigin translates c.Pos by delta for floating-origin rebasing.
// Zero or non-finite deltas are ignored.
func (c *FPSController) ShiftOrigin(delta math3d.Vec3) {
	if c == nil || delta == (math3d.Vec3{}) || !delta.IsFinite() {
		return
	}
	c.Pos = c.Pos.Add(delta)
}

// ShiftOrigin translates c.Pos and its damped desired position by delta for
// floating-origin rebasing. Zero or non-finite deltas are ignored.
func (c *FlyController) ShiftOrigin(delta math3d.Vec3) {
	if c == nil || delta == (math3d.Vec3{}) || !delta.IsFinite() {
		return
	}
	c.Pos = c.Pos.Add(delta)
	if c.initialized {
		c.desiredPos = c.desiredPos.Add(delta)
	}
}

// ShiftOrigin translates c.Pos and c.LookTarget by delta for floating-origin
// rebasing without triggering smoothing lag across the rebase.
// Zero or non-finite deltas are ignored.
func (c *ThirdPersonController) ShiftOrigin(delta math3d.Vec3) {
	if c == nil || delta == (math3d.Vec3{}) || !delta.IsFinite() {
		return
	}
	c.Pos = c.Pos.Add(delta)
	c.LookTarget = c.LookTarget.Add(delta)
}

// ShiftOrigin translates d.Transform.Pos by delta for floating-origin rebasing.
// Zero or non-finite deltas are ignored.
func (d *Decal) ShiftOrigin(delta math3d.Vec3) {
	if d == nil || delta == (math3d.Vec3{}) || !delta.IsFinite() {
		return
	}
	d.Transform.Pos = d.Transform.Pos.Add(delta)
}

// ShiftOrigin translates every live decal in p by delta for floating-origin
// rebasing. Zero or non-finite deltas are ignored.
func (p *DecalPool) ShiftOrigin(delta math3d.Vec3) {
	if p == nil || delta == (math3d.Vec3{}) || !delta.IsFinite() {
		return
	}
	for i := range p.slots {
		if p.slots[i].alive {
			p.slots[i].decal.Transform.Pos = p.slots[i].decal.Transform.Pos.Add(delta)
		}
	}
}

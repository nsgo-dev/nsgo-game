package physics3d

import (
	"cmp"
	"slices"
)

// LayerMask is a 32-bit collision layer bitmask.
type LayerMask uint32

// LayerAll matches every collision layer.
const LayerAll LayerMask = ^LayerMask(0)

// LayerBit returns a LayerMask with only bit i set (0 <= i < 32).
// Values >= 32 return 0.
func LayerBit(i uint) LayerMask {
	if i >= 32 {
		return 0
	}
	return LayerMask(1) << i
}

func effectiveLayer(m LayerMask) LayerMask {
	if m == 0 {
		return LayerAll
	}
	return m
}

func canCollideMasks(aLayer, aMask, bLayer, bMask LayerMask) bool {
	al := effectiveLayer(aLayer)
	am := effectiveLayer(aMask)
	bl := effectiveLayer(bLayer)
	bm := effectiveLayer(bMask)
	return (al&bm) != 0 && (bl&am) != 0
}

// CanCollide reports whether bodies a and b are permitted to collide or overlap
// based on their Layer and Mask bitmasks. Zero Layer or Mask fields default to
// LayerAll for backwards compatibility.
func CanCollide(a, b *Body) bool {
	if a == nil || b == nil {
		return false
	}
	return canCollideMasks(a.Layer, a.Mask, b.Layer, b.Mask)
}

// ContactEventKind identifies the lifecycle transition of a contact or trigger pair.
type ContactEventKind int

const (
	// ContactEnter fires once on the first step two bodies begin overlapping.
	ContactEnter ContactEventKind = iota
	// ContactStay fires on each subsequent step the two bodies remain overlapping.
	ContactStay
	// ContactExit fires once when two previously overlapping bodies separate or
	// either body is removed from the World.
	ContactExit
)

// ContactEvent describes a deterministic contact or trigger transition between BodyA and BodyB (canonicalized so BodyA.ID <= BodyB.ID), or between BodyA and a static collider.
//
// Normal points from BodyB, or from the static collider, toward BodyA (matching TestShapes(BodyA, BodyB)). ChildIndexA and ChildIndexB report the zero-based compound child indices on BodyA and BodyB, or -1 for non-compound bodies and static colliders.
//
// NormalImpulse (N*s) is the normal impulse the solver applied to the pair over the whole Step: the sum over every manifold point and every substep, including restitution and continuous-collision impacts. BodyA received Normal*NormalImpulse and BodyB its negation. TangentImpulse (N*s) is the friction impulse BodyA received over the same Step; BodyB received its negation. Both are set on solid ContactEnter and ContactStay events and are zero on ContactExit, on trigger events, and when the solver did not run for the pair during the Step (both bodies static, kinematic or sleeping, or a static collider touched by a kinematic or sleeping body).
//
// BodyB is nil when BodyA touches a static collider: exactly one of TriMesh, Heightfield and Voxel then names it, and Feature locates the deepest touched part of it. Each body (or compound child) and static collider pair is one contact however many triangles, cells or voxels it touches, so it emits one ContactEnter, a ContactStay every step it persists (also while the body sleeps on it), and one ContactExit when it ends or the static collider is removed (on the next Step). As for body pairs, a step in which World.PreSolve disables every manifold of the contact does not count as touching.
type ContactEvent struct {
	Kind           ContactEventKind
	BodyA          *Body
	BodyB          *Body
	ChildIndexA    int
	ChildIndexB    int
	Point          Vec3
	Normal         Vec3
	Depth          float32
	NormalImpulse  float32
	TangentImpulse Vec3
	IsTrigger      bool
	TriMesh        *TriMeshCollider
	Heightfield    *HeightfieldCollider
	Voxel          *VoxelCollider
	Feature        StaticFeature
}

// StaticFeature locates the touched part of the static collider in a ContactEvent.
type StaticFeature struct {
	// Triangle is the index into TriMeshCollider.Triangles, or 0 or 1 for the first or second triangle of heightfield cell (X, Z).
	Triangle int `json:"triangle,omitempty"`
	// X, Y and Z are the heightfield cell column (X) and row (Z), or the voxel's grid coordinate.
	X int `json:"x,omitempty"`
	Y int `json:"y,omitempty"`
	Z int `json:"z,omitempty"`
}

// staticKind identifies the static collider kind on the B side of a contactKey; staticNone means BodyB is a Body.
type staticKind uint8

const (
	staticNone staticKind = iota
	staticTriMesh
	staticHeightfield
	staticVoxel
)

type activeContactRecord struct {
	a, b           *Body
	childA, childB int
	point          Vec3
	normal         Vec3
	depth          float32
	// normalImpulse and tangentImpulse accumulate the solver impulses of the current Step in event orientation (tangentImpulse is the impulse on a).
	normalImpulse  float32
	tangentImpulse Vec3
	isTrigger      bool
	// collider is the *TriMeshCollider, *HeightfieldCollider or *VoxelCollider that a touches, nil for a body pair; one interface instead of three pointers keeps the record within Go's 128-byte inline map value size, so refilling the per-step contact maps does not allocate.
	collider any
	feature  StaticFeature
}

// event returns the ContactEvent of kind for rec; exits report zero depth and impulses.
func (rec *activeContactRecord) event(kind ContactEventKind) ContactEvent {
	ev := ContactEvent{
		Kind:           kind,
		BodyA:          rec.a,
		BodyB:          rec.b,
		ChildIndexA:    rec.childA,
		ChildIndexB:    rec.childB,
		Point:          rec.point,
		Normal:         rec.normal,
		Depth:          rec.depth,
		NormalImpulse:  rec.normalImpulse,
		TangentImpulse: rec.tangentImpulse,
		IsTrigger:      rec.isTrigger,
		Feature:        rec.feature,
	}
	switch c := rec.collider.(type) {
	case *TriMeshCollider:
		ev.TriMesh = c
	case *HeightfieldCollider:
		ev.Heightfield = c
	case *VoxelCollider:
		ev.Voxel = c
	}
	if kind == ContactExit {
		ev.Depth, ev.NormalImpulse, ev.TangentImpulse = 0, 0, Vec3{}
	}
	return ev
}

// colliderKind reports which static collider rec names, or staticNone for a body pair.
func (rec *activeContactRecord) colliderKind() staticKind {
	switch rec.collider.(type) {
	case *TriMeshCollider:
		return staticTriMesh
	case *HeightfieldCollider:
		return staticHeightfield
	case *VoxelCollider:
		return staticVoxel
	}
	return staticNone
}

// colliderID returns the ID of the static collider rec names, or 0 for a body pair.
func (rec *activeContactRecord) colliderID() int {
	switch c := rec.collider.(type) {
	case *TriMeshCollider:
		return c.ID
	case *HeightfieldCollider:
		return c.ID
	case *VoxelCollider:
		return c.ID
	}
	return 0
}

// contactKey identifies a tracked contact: bodies a and b with their compound child indices, or, when bKind is not staticNone, body a and the static collider with ID b (childB is then -1).
type contactKey struct {
	a, b           int
	childA, childB int
	bKind          staticKind
}

// staticContactKey returns the contactKey of body bodyID (compound child, or -1) touching the static collider of kind with ID id.
func staticContactKey(bodyID, child int, kind staticKind, id int) contactKey {
	return contactKey{a: bodyID, b: id, childA: child, childB: -1, bKind: kind}
}

// staticSolverContactKey returns the contactKey of the static-collider contact that solver contact c belongs to, or false when c is a body pair.
func staticSolverContactKey(c *solverContact) (contactKey, bool) {
	switch {
	case c.triMesh != nil:
		return staticContactKey(c.a.ID, c.childA, staticTriMesh, c.triMesh.ID), true
	case c.heightfield != nil:
		return staticContactKey(c.a.ID, c.childA, staticHeightfield, c.heightfield.ID), true
	case c.voxel != nil:
		return staticContactKey(c.a.ID, c.childA, staticVoxel, c.voxel.ID), true
	}
	return contactKey{}, false
}

// involvesBody reports whether k names body id on either side.
func (k contactKey) involvesBody(id int) bool {
	return k.a == id || (k.bKind == staticNone && k.b == id)
}

// eventContactKey returns the contactKey ev was dispatched for, or false when ev names no body.
func eventContactKey(ev *ContactEvent) (contactKey, bool) {
	if ev.BodyA == nil {
		return contactKey{}, false
	}
	switch {
	case ev.TriMesh != nil:
		return staticContactKey(ev.BodyA.ID, ev.ChildIndexA, staticTriMesh, ev.TriMesh.ID), true
	case ev.Heightfield != nil:
		return staticContactKey(ev.BodyA.ID, ev.ChildIndexA, staticHeightfield, ev.Heightfield.ID), true
	case ev.Voxel != nil:
		return staticContactKey(ev.BodyA.ID, ev.ChildIndexA, staticVoxel, ev.Voxel.ID), true
	case ev.BodyB != nil:
		k, _ := canonicalContactKey(ev.BodyA.ID, ev.ChildIndexA, ev.BodyB.ID, ev.ChildIndexB)
		return k, true
	}
	return contactKey{}, false
}

type pendingContactEvent struct {
	key contactKey
	rec activeContactRecord
	ev  ContactEvent
}

func canonicalPairKey(idA, idB int) (pairKey, bool) {
	if idA <= idB {
		return pairKey{a: idA, b: idB}, false
	}
	return pairKey{a: idB, b: idA}, true
}

func canonicalContactKey(idA, childA, idB, childB int) (contactKey, bool) {
	if idA < idB || (idA == idB && childA <= childB) {
		return contactKey{a: idA, b: idB, childA: childA, childB: childB}, false
	}
	return contactKey{a: idB, b: idA, childA: childB, childB: childA}, true
}

func comparePairKeys(x, y pairKey) int {
	if c := cmp.Compare(x.a, y.a); c != 0 {
		return c
	}
	return cmp.Compare(x.b, y.b)
}

func compareContactKeys(x, y contactKey) int {
	if c := cmp.Compare(x.a, y.a); c != 0 {
		return c
	}
	if c := cmp.Compare(x.bKind, y.bKind); c != 0 {
		return c
	}
	if c := cmp.Compare(x.b, y.b); c != 0 {
		return c
	}
	if c := cmp.Compare(x.childA, y.childA); c != 0 {
		return c
	}
	return cmp.Compare(x.childB, y.childB)
}

func hitTieOrder(h RaycastHit) (int, int) {
	if h.Body != nil {
		return 0, h.Body.ID
	}
	if h.TriMesh != nil {
		return 1, h.TriMesh.ID
	}
	if h.Heightfield != nil {
		return 2, h.Heightfield.ID
	}
	if h.Voxel != nil {
		return 3, h.Voxel.ID
	}
	return 4, 0
}

func compareRaycastHits(a, b RaycastHit) int {
	if c := cmp.Compare(a.T, b.T); c != 0 {
		return c
	}
	ak, aid := hitTieOrder(a)
	bk, bid := hitTieOrder(b)
	if c := cmp.Compare(ak, bk); c != 0 {
		return c
	}
	if c := cmp.Compare(aid, bid); c != 0 {
		return c
	}
	return cmp.Compare(a.ChildIndex, b.ChildIndex)
}

// RaycastLayer casts a segment from from to to against all bodies, triangle
// meshes, heightfields, and voxel colliders whose Layer matches mask, returning
// hits sorted by ascending T in [0, 1] with deterministic tie-breaking.
// For compound bodies, every child matching mask is tested and reported with
// its zero-based ChildIndex.
func (w *World) RaycastLayer(from, to Vec3, mask LayerMask) []RaycastHit {
	if w == nil || mask == 0 {
		return nil
	}
	return w.raycastAllOpt(from, to, mask, RaycastOptions{HitFromInside: true})
}

// RaycastWith casts a segment from from to to against all bodies, triangle
// meshes, heightfields, and voxel colliders matching opts, returning all hits
// sorted by ascending T in [0, 1] with deterministic tie-breaking.
// A zero opts.LayerMask defaults to LayerAll; HitFromInside defaults to false
// and BackfaceCulling defaults to false.
func (w *World) RaycastWith(from, to Vec3, opts RaycastOptions) []RaycastHit {
	if w == nil {
		return nil
	}
	return w.raycastAllOpt(from, to, effectiveLayer(opts.LayerMask), opts)
}

func (w *World) raycastAllOpt(from, to Vec3, mask LayerMask, opts RaycastOptions) []RaycastHit {
	if !isFiniteVec(from) || !isFiniteVec(to) || mask == 0 {
		return nil
	}
	delta := to.Sub(from)
	if !isFiniteVec(delta) {
		return nil
	}
	maxDist := delta.Len()
	if !isFinite32(maxDist) || maxDist <= 0 {
		return nil
	}
	ray := Ray{Origin: from, Dir: delta, MaxDist: maxDist}
	slab, ok := newRaySlab(from, delta)
	if !ok {
		return nil
	}
	w.bp.ensureInit(w)

	var hits []RaycastHit
	limit := maxDist + max(float32(1e-4), float32(maxDist*1e-5))
	w.bp.raycastOrdered(&slab, limit, func(p *bpProxy, curMax float32) (float32, bool) {
		switch p.kind {
		case bpKindBody:
			b := p.body
			if bodyExcluded(b, opts.IgnoreBody, opts.IgnoreBodyID, opts.ExcludeBodies) {
				return curMax, true
			}
			if opts.IgnoreTriggers && b.IsTrigger {
				return curMax, true
			}
			if b.Shape.Kind == ShapeCompound {
				ws := p.worldShape
				for ci, c := range ws.Children {
					if opts.IgnoreTriggers && c.Trigger {
						continue
					}
					if (c.EffectiveLayer(b.Layer) & mask) == 0 {
						continue
					}
					if h, hit := raycastShapeOpt(ray, c.LocalShape(), opts.HitFromInside, opts.IgnoreTriggers); hit {
						h.Body = b
						h.ChildIndex = ci
						hits = append(hits, h)
					}
				}
				return curMax, true
			}
			if (effectiveLayer(b.Layer) & mask) == 0 {
				return curMax, true
			}
			if h, hit := raycastShapeOpt(ray, p.worldShape, opts.HitFromInside, opts.IgnoreTriggers); hit {
				h.Body = b
				h.ChildIndex = -1
				hits = append(hits, h)
			}
		case bpKindTriMesh:
			tm := p.triMesh
			if tm == nil || (effectiveLayer(tm.Layer)&mask) == 0 {
				return curMax, true
			}
			if h, hit := tm.raycastOpt(ray, opts.BackfaceCulling); hit {
				h.TriMesh = tm
				h.ChildIndex = -1
				hits = append(hits, h)
			}
		case bpKindHeightfield:
			hf := p.heightfield
			if hf == nil || (effectiveLayer(hf.Layer)&mask) == 0 {
				return curMax, true
			}
			if h, hit := hf.raycastOpt(ray, opts.BackfaceCulling); hit {
				h.Heightfield = hf
				h.ChildIndex = -1
				hits = append(hits, h)
			}
		}
		return curMax, true
	})
	for _, vc := range w.voxels {
		if vc == nil || (effectiveLayer(vc.Layer)&mask) == 0 {
			continue
		}
		if h, hit := vc.raycastOpt(ray, opts.HitFromInside); hit {
			h.Voxel = vc
			h.ChildIndex = -1
			hits = append(hits, h)
		}
	}
	if len(hits) > 1 {
		slices.SortStableFunc(hits, compareRaycastHits)
	}
	return hits
}

// RaycastFirstLayer casts a segment from from to to against all bodies, triangle
// meshes, heightfields, and voxel colliders whose Layer matches mask, returning
// the closest hit. For compound bodies, ChildIndex reports the struck child.
func (w *World) RaycastFirstLayer(from, to Vec3, mask LayerMask) (RaycastHit, bool) {
	return w.RaycastFirstLayerFilter(from, to, mask, nil)
}

// RaycastFirstWith casts a segment from from to to against all bodies, triangle
// meshes, heightfields, and voxel colliders matching opts, returning the closest
// hit with deterministic tie-breaking. A zero opts.LayerMask defaults to LayerAll;
// HitFromInside defaults to false and BackfaceCulling defaults to false.
func (w *World) RaycastFirstWith(from, to Vec3, opts RaycastOptions) (RaycastHit, bool) {
	if w == nil {
		return RaycastHit{}, false
	}
	return w.raycastFirstOpt(from, to, effectiveLayer(opts.LayerMask), opts, nil)
}

// RaycastFirstLayerFilter casts a segment from from to to against all bodies,
// triangle meshes, heightfields, and voxel colliders whose Layer matches mask,
// returning the closest hit for which accept returns true (or every hit when
// accept is nil). For compound bodies, ChildIndex reports the struck child.
func (w *World) RaycastFirstLayerFilter(from, to Vec3, mask LayerMask, accept func(RaycastHit) bool) (RaycastHit, bool) {
	if w == nil || mask == 0 {
		return RaycastHit{}, false
	}
	return w.raycastFirstOpt(from, to, mask, RaycastOptions{HitFromInside: true}, accept)
}

func (w *World) raycastFirstOpt(from, to Vec3, mask LayerMask, opts RaycastOptions, accept func(RaycastHit) bool) (RaycastHit, bool) {
	if !isFiniteVec(from) || !isFiniteVec(to) || mask == 0 {
		return RaycastHit{}, false
	}
	delta := to.Sub(from)
	if !isFiniteVec(delta) {
		return RaycastHit{}, false
	}
	maxDist := delta.Len()
	if !isFinite32(maxDist) || maxDist <= 0 {
		return RaycastHit{}, false
	}
	ray := Ray{Origin: from, Dir: delta, MaxDist: maxDist}
	slab, ok := newRaySlab(from, delta)
	if !ok {
		return RaycastHit{}, false
	}
	w.bp.ensureInit(w)

	var best RaycastHit
	found := false

	limit := maxDist + max(float32(1e-4), float32(maxDist*1e-5))
	w.bp.raycastOrdered(&slab, limit, func(p *bpProxy, curMax float32) (float32, bool) {
		switch p.kind {
		case bpKindBody:
			b := p.body
			if bodyExcluded(b, opts.IgnoreBody, opts.IgnoreBodyID, opts.ExcludeBodies) {
				return curMax, true
			}
			if opts.IgnoreTriggers && b.IsTrigger {
				return curMax, true
			}
			if b.Shape.Kind == ShapeCompound {
				ws := p.worldShape
				for ci, c := range ws.Children {
					if opts.IgnoreTriggers && c.Trigger {
						continue
					}
					if (c.EffectiveLayer(b.Layer) & mask) == 0 {
						continue
					}
					if h, hit := raycastShapeOpt(ray, c.LocalShape(), opts.HitFromInside, opts.IgnoreTriggers); hit {
						h.Body = b
						h.ChildIndex = ci
						if accept != nil && !accept(h) {
							continue
						}
						if !found || compareRaycastHits(h, best) < 0 {
							best = h
							found = true
						}
						next := best.Distance + max(float32(1e-5), float32(best.Distance*1e-6))
						if next < curMax {
							curMax = next
						}
					}
				}
				return curMax, true
			}
			if (effectiveLayer(b.Layer) & mask) == 0 {
				return curMax, true
			}
			if h, hit := raycastShapeOpt(ray, p.worldShape, opts.HitFromInside, opts.IgnoreTriggers); hit {
				h.Body = b
				h.ChildIndex = -1
				if accept != nil && !accept(h) {
					return curMax, true
				}
				if !found || compareRaycastHits(h, best) < 0 {
					best = h
					found = true
				}
				next := best.Distance + max(float32(1e-5), float32(best.Distance*1e-6))
				if next < curMax {
					curMax = next
				}
			}
		case bpKindTriMesh:
			tm := p.triMesh
			if tm == nil || (effectiveLayer(tm.Layer)&mask) == 0 {
				return curMax, true
			}
			if h, hit := tm.raycastOpt(ray, opts.BackfaceCulling); hit {
				h.TriMesh = tm
				h.ChildIndex = -1
				if accept != nil && !accept(h) {
					return curMax, true
				}
				if !found || compareRaycastHits(h, best) < 0 {
					best = h
					found = true
				}
				next := best.Distance + max(float32(1e-5), float32(best.Distance*1e-6))
				if next < curMax {
					curMax = next
				}
			}
		case bpKindHeightfield:
			hf := p.heightfield
			if hf == nil || (effectiveLayer(hf.Layer)&mask) == 0 {
				return curMax, true
			}
			if h, hit := hf.raycastOpt(ray, opts.BackfaceCulling); hit {
				h.Heightfield = hf
				h.ChildIndex = -1
				if accept != nil && !accept(h) {
					return curMax, true
				}
				if !found || compareRaycastHits(h, best) < 0 {
					best = h
					found = true
				}
				next := best.Distance + max(float32(1e-5), float32(best.Distance*1e-6))
				if next < curMax {
					curMax = next
				}
			}
		}
		return curMax, true
	})
	for _, vc := range w.voxels {
		if vc == nil || (effectiveLayer(vc.Layer)&mask) == 0 {
			continue
		}
		if h, hit := vc.raycastOpt(ray, opts.HitFromInside); hit {
			h.Voxel = vc
			h.ChildIndex = -1
			if accept != nil && !accept(h) {
				continue
			}
			if !found || compareRaycastHits(h, best) < 0 {
				best = h
				found = true
			}
		}
	}
	return best, found
}

// OverlapLayer returns every body, triangle mesh, heightfield, and voxel
// collider in w whose Layer matches mask and overlaps shape, in deterministic
// insertion order. Each hit's Contact.Normal points from the collider toward shape.
// For compound bodies, every overlapping child matching mask is reported in
// ascending child-index order with its zero-based ChildIndex.
func (w *World) OverlapLayer(shape Shape, mask LayerMask) []OverlapHit {
	if mask == 0 {
		return nil
	}
	w.bp.ensureInit(w)
	queryBounds := shape.Bounds()
	type orderedHit struct {
		kind  bpKind
		order int32
		child int
		hit   OverlapHit
	}
	var ordered []orderedHit
	w.bp.queryAABB(queryBounds, func(p *bpProxy) bool {
		switch p.kind {
		case bpKindBody:
			b := p.body
			if !aabbOverlap(queryBounds, p.worldBounds) {
				return true
			}
			if b.Shape.Kind == ShapeCompound {
				ws := p.worldShape
				for ci, c := range ws.Children {
					if (c.EffectiveLayer(b.Layer) & mask) == 0 {
						continue
					}
					cs := c.LocalShape()
					if !aabbOverlap(queryBounds, cs.Bounds()) {
						continue
					}
					if ct := TestShapes(shape, cs); ct.Hit {
						ordered = append(ordered, orderedHit{
							kind:  bpKindBody,
							order: p.order,
							child: ci,
							hit:   OverlapHit{Body: b, ChildIndex: ci, MaterialIndex: -1, Contact: ct},
						})
					}
				}
				return true
			}
			if (effectiveLayer(b.Layer) & mask) == 0 {
				return true
			}
			if c := TestShapes(shape, p.worldShape); c.Hit {
				ordered = append(ordered, orderedHit{
					kind:  bpKindBody,
					order: p.order,
					child: -1,
					hit:   OverlapHit{Body: b, ChildIndex: -1, MaterialIndex: -1, Contact: c},
				})
			}
		case bpKindTriMesh:
			tm := p.triMesh
			if (effectiveLayer(tm.Layer) & mask) == 0 {
				return true
			}
			if !aabbOverlap(queryBounds, tm.Bounds) {
				return true
			}
			if c, matIdx := tm.testShapeWithMaterial(shape); c.Hit {
				ordered = append(ordered, orderedHit{
					kind:  bpKindTriMesh,
					order: p.order,
					child: -1,
					hit:   OverlapHit{TriMesh: tm, ChildIndex: -1, MaterialIndex: matIdx, Contact: c},
				})
			}
		case bpKindHeightfield:
			hf := p.heightfield
			if (effectiveLayer(hf.Layer) & mask) == 0 {
				return true
			}
			if !aabbOverlap(queryBounds, hf.Bounds) {
				return true
			}
			if c, matIdx := hf.testShapeWithMaterial(shape); c.Hit {
				ordered = append(ordered, orderedHit{
					kind:  bpKindHeightfield,
					order: p.order,
					child: -1,
					hit:   OverlapHit{Heightfield: hf, ChildIndex: -1, MaterialIndex: matIdx, Contact: c},
				})
			}
		}
		return true
	})
	if len(ordered) > 1 {
		slices.SortFunc(ordered, func(a, b orderedHit) int {
			if a.kind != b.kind {
				return cmp.Compare(a.kind, b.kind)
			}
			if a.order != b.order {
				return cmp.Compare(a.order, b.order)
			}
			return cmp.Compare(a.child, b.child)
		})
	}
	var hits []OverlapHit
	if len(ordered) > 0 {
		hits = make([]OverlapHit, len(ordered))
		for i, oh := range ordered {
			hits[i] = oh.hit
		}
	}
	for _, vc := range w.voxels {
		if (effectiveLayer(vc.Layer) & mask) == 0 {
			continue
		}
		if c := vc.TestShape(shape); c.Hit {
			hits = append(hits, OverlapHit{Voxel: vc, ChildIndex: -1, MaterialIndex: -1, Contact: c})
		}
	}
	return hits
}

// ContactEvents returns the deterministic slice of ContactEvents produced by
// the most recent World.Step (and any subsequent RemoveBody exit events), in
// the exact order delivered to OnContact and OnTrigger.
func (w *World) ContactEvents() []ContactEvent {
	return w.contactEvents
}

// ActiveContacts returns a deterministic snapshot of every currently active solid and trigger contact pair tracked by w, including contacts with static colliders, ordered by BodyA ID, then body pairs before triangle-mesh, heightfield and voxel contacts, then BodyB or collider ID and compound child indices. Each entry carries Kind ContactStay and the impulses the solver applied to the contact during the most recent Step.
func (w *World) ActiveContacts() []ContactEvent {
	if w == nil || len(w.activeContacts) == 0 {
		return nil
	}
	keys := make([]contactKey, 0, len(w.activeContacts))
	for k := range w.activeContacts {
		keys = append(keys, k)
	}
	slices.SortFunc(keys, compareContactKeys)
	out := make([]ContactEvent, 0, len(keys))
	for _, k := range keys {
		rec := w.activeContacts[k]
		out = append(out, rec.event(ContactStay))
	}
	return out
}

// IgnoreCollision disables collision and trigger detection between bodies a and b.
func (w *World) IgnoreCollision(a, b *Body) {
	if a == nil || b == nil || a.ID == b.ID {
		return
	}
	if w.ignoredPairs == nil {
		w.ignoredPairs = make(map[pairKey]struct{})
	}
	key, _ := canonicalPairKey(a.ID, b.ID)
	w.ignoredPairs[key] = struct{}{}
	w.allSleepingStable = false
}

// AllowCollision re-enables collision and trigger detection between bodies a and b
// if previously disabled with IgnoreCollision.
func (w *World) AllowCollision(a, b *Body) {
	if a == nil || b == nil || w.ignoredPairs == nil {
		return
	}
	key, _ := canonicalPairKey(a.ID, b.ID)
	delete(w.ignoredPairs, key)
	w.allSleepingStable = false
	w.bp.markBodyChanged(w, a)
	w.bp.markBodyChanged(w, b)
}

// IgnoreStaticCollision disables collision between body b and the static TriMeshCollider, HeightfieldCollider or VoxelCollider whose ID is colliderID, such as a door and the static frame mesh it is hinged to. Removing either side forgets the pair.
func (w *World) IgnoreStaticCollision(b *Body, colliderID int) {
	if b == nil || colliderID <= 0 {
		return
	}
	if w.ignoredStatic == nil {
		w.ignoredStatic = make(map[pairKey]struct{})
	}
	w.ignoredStatic[pairKey{a: b.ID, b: colliderID}] = struct{}{}
	w.allSleepingStable = false
}

// AllowStaticCollision re-enables collision between body b and the static collider colliderID if IgnoreStaticCollision disabled it.
func (w *World) AllowStaticCollision(b *Body, colliderID int) {
	if b == nil || w.ignoredStatic == nil {
		return
	}
	key := pairKey{a: b.ID, b: colliderID}
	if _, ok := w.ignoredStatic[key]; !ok {
		return
	}
	delete(w.ignoredStatic, key)
	w.allSleepingStable = false
	wakeIfDynamic(b)
}

// IsStaticCollisionIgnored reports whether IgnoreStaticCollision disabled collision between body b and the static collider colliderID.
func (w *World) IsStaticCollisionIgnored(b *Body, colliderID int) bool {
	return b != nil && w.isStaticIgnored(b.ID, colliderID)
}

func (w *World) isStaticIgnored(bodyID, colliderID int) bool {
	if len(w.ignoredStatic) == 0 {
		return false
	}
	_, ok := w.ignoredStatic[pairKey{a: bodyID, b: colliderID}]
	return ok
}

func (w *World) forgetStaticCollider(colliderID int) {
	for k := range w.ignoredStatic {
		if k.b == colliderID {
			delete(w.ignoredStatic, k)
		}
	}
}

func (w *World) isPairIgnored(idA, idB int) bool {
	if len(w.ignoredPairs) == 0 {
		return false
	}
	key, _ := canonicalPairKey(idA, idB)
	_, ok := w.ignoredPairs[key]
	return ok
}

func (w *World) emitContactEvent(ev ContactEvent) {
	if ev.IsTrigger {
		if w.OnTrigger != nil {
			w.OnTrigger(ev)
		}
	} else {
		if w.OnContact != nil {
			w.OnContact(ev)
		}
	}
}

func (w *World) bodyRemovedDuringDispatch(key contactKey) bool {
	if len(w.removedDuringDispatch) == 0 {
		return false
	}
	if _, ok := w.removedDuringDispatch[key.a]; ok {
		return true
	}
	if key.bKind == staticNone {
		if _, ok := w.removedDuringDispatch[key.b]; ok {
			return true
		}
	}
	return false
}

func (w *World) reconcileContactEvents(current map[contactKey]activeContactRecord) {
	if w.activeContacts == nil {
		w.activeContacts = make(map[contactKey]activeContactRecord)
	}

	curKeys := w.curKeysBuf[:0]
	for k := range current {
		curKeys = append(curKeys, k)
	}
	slices.SortFunc(curKeys, compareContactKeys)
	w.curKeysBuf = curKeys

	exitKeys := w.exitKeysBuf[:0]
	for k := range w.activeContacts {
		if _, still := current[k]; !still {
			exitKeys = append(exitKeys, k)
		}
	}
	slices.SortFunc(exitKeys, compareContactKeys)
	w.exitKeysBuf = exitKeys

	pending := w.pendingEventsBuf[:0]
	for _, k := range curKeys {
		cur := current[k]
		if prev, existed := w.activeContacts[k]; existed {
			if prev.isTrigger != cur.isTrigger {
				pending = append(pending, pendingContactEvent{key: k, ev: prev.event(ContactExit)})
				pending = append(pending, pendingContactEvent{key: k, rec: cur, ev: cur.event(ContactEnter)})
			} else {
				pending = append(pending, pendingContactEvent{key: k, rec: cur, ev: cur.event(ContactStay)})
			}
		} else {
			pending = append(pending, pendingContactEvent{key: k, rec: cur, ev: cur.event(ContactEnter)})
		}
	}

	for _, k := range exitKeys {
		prev := w.activeContacts[k]
		pending = append(pending, pendingContactEvent{key: k, ev: prev.event(ContactExit)})
	}

	// current is w.nextActiveContacts; clear it now that pending holds this
	// step's contact records so stale Body pointers are not retained.
	clear(current)

	clear(w.contactEvents)
	w.contactEvents = w.contactEvents[:0]

	w.dispatchingContacts = true
	if len(w.removedDuringDispatch) > 0 {
		clear(w.removedDuringDispatch)
	}
	defer func() {
		w.dispatchingContacts = false
		if len(w.removedDuringDispatch) > 0 {
			clear(w.removedDuringDispatch)
		}
		clear(pending)
		w.pendingEventsBuf = pending[:0]
	}()

	allStay := len(exitKeys) == 0
	for _, item := range pending {
		if w.bodyRemovedDuringDispatch(item.key) {
			allStay = false
			continue
		}
		switch item.ev.Kind {
		case ContactEnter:
			allStay = false
			w.activeContacts[item.key] = item.rec
		case ContactStay:
			w.activeContacts[item.key] = item.rec
		case ContactExit:
			allStay = false
			delete(w.activeContacts, item.key)
		}
		w.contactEvents = append(w.contactEvents, item.ev)
		w.emitContactEvent(item.ev)
	}
	w.lastReconcileAllStay = allStay && len(w.removedDuringDispatch) == 0
}

func (w *World) emitRemovedBodyExits(removedID int) {
	if len(w.activeContacts) == 0 {
		return
	}
	var exitKeys []contactKey
	for k := range w.activeContacts {
		if k.involvesBody(removedID) {
			exitKeys = append(exitKeys, k)
		}
	}
	if len(exitKeys) == 0 {
		return
	}
	slices.SortFunc(exitKeys, compareContactKeys)

	for _, k := range exitKeys {
		prev, ok := w.activeContacts[k]
		if !ok {
			// A nested RemoveBody inside an earlier Exit callback already
			// emitted and removed this pair.
			continue
		}
		delete(w.activeContacts, k)
		ev := prev.event(ContactExit)
		w.contactEvents = append(w.contactEvents, ev)
		w.emitContactEvent(ev)
	}
}

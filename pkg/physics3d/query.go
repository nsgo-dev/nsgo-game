package physics3d

import (
	"cmp"
	"math"
)

// TestMotionOptions configures filtering, skin margin, and depenetration
// recovery for World.TestMotion.
type TestMotionOptions struct {
	// LayerMask filters bodies and static colliders by their Layer bitmask.
	// Zero defaults to LayerAll.
	LayerMask LayerMask
	// IgnoreBody optionally excludes one body from the test.
	IgnoreBody *Body
	// IgnoreBodyID optionally excludes the body with this ID.
	IgnoreBodyID int
	// ExcludeBodies optionally excludes additional bodies from the test.
	ExcludeBodies []*Body
	// IgnoreTriggers excludes target trigger bodies, target compound trigger
	// children, and any Trigger children on a compound cast shape when set.
	IgnoreTriggers bool
	// Margin is an optional non-negative skin separation distance kept between
	// the swept shape and blocking obstacles so SafeFraction stops short of
	// grazing contact. Zero keeps only a tiny clearance (1e-4) when backing
	// SafeFraction off from UnsafeFraction.
	Margin float32
	// Recovery, when true, resolves any initial overlap at the starting pose
	// before sweeping along delta and reports the depenetration offset in
	// TestMotionResult.Recovery.
	Recovery bool
	// MaxRecoveryIterations caps depenetration iterations when Recovery is true.
	// Values <= 0 default to 4 (capped at 32).
	MaxRecoveryIterations int
}

// TestMotionResult describes the outcome of a non-mutating World.TestMotion query.
type TestMotionResult struct {
	// Hit reports whether the swept motion encountered a blocking collider
	// (or remained overlapping at the starting pose).
	Hit bool
	// SafeFraction is the largest fraction in [0, 1] along delta at which the
	// shape (starting from from + Recovery) does not penetrate any matching
	// collider. Equals 1 when Hit is false (0 for invalid inputs).
	SafeFraction float32
	// UnsafeFraction is the earliest fraction in [0, 1] along delta at which
	// the shape contacts the blocking collider. Equals 1 when Hit is false
	// (0 for invalid inputs).
	UnsafeFraction float32
	// Travel is the safe displacement along delta (delta.Scale(SafeFraction)).
	Travel Vec3
	// Remainder is the blocked portion of delta (delta.Sub(Travel)).
	Remainder Vec3
	// Recovery is the depenetration offset applied at the starting pose when
	// TestMotionOptions.Recovery is true (zero when disabled or not overlapping).
	Recovery Vec3
	// Recovered reports whether Recovery applied at least one depenetration
	// offset at the starting pose (true even if residual overlap remains when
	// squeezed between opposing colliders).
	Recovered bool
	// Body is the blocking body when Hit is true and a body was struck.
	Body *Body
	// ChildIndex is the zero-based compound child index when Body is a
	// ShapeCompound, or -1 otherwise.
	ChildIndex int
	// TriMesh is the blocking triangle-mesh collider when Hit is true.
	TriMesh *TriMeshCollider
	// Heightfield is the blocking heightfield collider when Hit is true.
	Heightfield *HeightfieldCollider
	// Voxel is the blocking voxel collider when Hit is true.
	Voxel *VoxelCollider
	// MaterialIndex is the zero-based per-triangle or per-cell material index
	// when Hit is true and a TriMeshCollider or HeightfieldCollider with a
	// material table was struck, or -1 otherwise.
	MaterialIndex int
	// Point is the world-space contact point on the blocking collider.
	Point Vec3
	// Normal is the outward unit surface normal pointing from the blocking
	// collider toward the tested shape.
	Normal Vec3
	// Depth is the penetration depth at the rest contact when overlapping (0 for
	// first-contact sweep hits from a separated start).
	Depth float32
}

// TestMotion performs a non-mutating motion sweep of shape placed at (from, rot)
// along displacement delta against bodies, triangle meshes, heightfields, and
// voxel colliders matching opts. It never modifies w or any body in w.
//
// When opts.Recovery is true, any initial overlap at (from, rot) is resolved
// iteratively before sweeping from (from + Recovery) along delta. When a
// blocking contact occurs, SafeFraction stops clear of the obstacle by at least
// opts.Margin while UnsafeFraction reports the exact time of impact and
// Body/TriMesh/Heightfield/Voxel, Point, Normal, and Depth describe the rest
// contact.
func (w *World) TestMotion(shape Shape, from Vec3, rot Quat, delta Vec3, opts TestMotionOptions) TestMotionResult {
	invalid := TestMotionResult{ChildIndex: -1, MaterialIndex: -1}
	if w == nil || !isFiniteVec(from) || !isFiniteQuat(rot) || !isFiniteVec(delta) || !isFinite32(delta.Len()) || !isFinite32(opts.Margin) || opts.Margin < 0 {
		return invalid
	}
	effectiveShape := shape
	if opts.IgnoreTriggers {
		effectiveShape = stripTriggerChildren(effectiveShape)
	}
	ws0 := effectiveShape.Transformed(from, rot)
	if !shapeValid(ws0) {
		return invalid
	}
	mask := effectiveLayer(opts.LayerMask)
	w.bp.ensureInit(w)

	curOrigin := from
	recovered := false
	if opts.Recovery {
		maxIter := opts.MaxRecoveryIterations
		if maxIter <= 0 {
			maxIter = 4
		} else if maxIter > 32 {
			maxIter = 32
		}
		recoverySkin := max(opts.Margin, float32(1e-4))
		var prevNormal Vec3
		hasPrevNormal := false
		for range maxIter {
			ov, ok := w.deepestOverlapFiltered(effectiveShape.Transformed(curOrigin, rot), mask, opts.IgnoreBody, opts.IgnoreBodyID, opts.ExcludeBodies, opts.IgnoreTriggers)
			if !ok || ov.Contact.Depth <= 0 {
				break
			}
			n := ov.Contact.Normal
			if n.LenSq() <= 1e-12 {
				break
			}
			push := n.Scale(ov.Contact.Depth + recoverySkin)
			if hasPrevNormal {
				dot := n.Dot(prevNormal)
				if dot < -0.1 && dot > -0.9 {
					t := n.Sub(prevNormal.Scale(dot))
					if tLenSq := t.LenSq(); tLenSq > 0.15 {
						push = t.Scale((ov.Contact.Depth + recoverySkin) / tLenSq)
					}
				}
			}
			nextOrigin := curOrigin.Add(push)
			if !isFiniteVec(push) || !isFiniteVec(nextOrigin) {
				break
			}
			curOrigin = nextOrigin
			prevNormal = n
			hasPrevNormal = true
			recovered = true
		}
	}
	recovery := curOrigin.Sub(from)

	// Check for remaining overlap at the starting (post-recovery) pose.
	if ov, hasOverlap := w.deepestOverlapFiltered(effectiveShape.Transformed(curOrigin, rot), mask, opts.IgnoreBody, opts.IgnoreBodyID, opts.ExcludeBodies, opts.IgnoreTriggers); hasOverlap {
		return TestMotionResult{
			Hit:            true,
			SafeFraction:   0,
			UnsafeFraction: 0,
			Travel:         Vec3{},
			Remainder:      delta,
			Recovery:       recovery,
			Recovered:      recovered,
			Body:           ov.Body,
			ChildIndex:     ov.ChildIndex,
			TriMesh:        ov.TriMesh,
			Heightfield:    ov.Heightfield,
			Voxel:          ov.Voxel,
			MaterialIndex:  ov.MaterialIndex,
			Point:          ov.Contact.Point,
			Normal:         ov.Contact.Normal,
			Depth:          ov.Contact.Depth,
		}
	}

	dist := delta.Len()
	if !isFinite32(dist) {
		return invalid
	}
	if dist <= 1e-7 {
		return TestMotionResult{
			Hit:            false,
			SafeFraction:   1,
			UnsafeFraction: 1,
			Travel:         delta,
			Remainder:      Vec3{},
			Recovery:       recovery,
			Recovered:      recovered,
			ChildIndex:     -1,
			MaterialIndex:  -1,
		}
	}

	hit, ok := w.shapeCastFirst(effectiveShape, curOrigin, rot, delta, mask, opts.IgnoreBody, opts.IgnoreBodyID, opts.ExcludeBodies, opts.IgnoreTriggers)
	if !ok {
		return TestMotionResult{
			Hit:            false,
			SafeFraction:   1,
			UnsafeFraction: 1,
			Travel:         delta,
			Remainder:      Vec3{},
			Recovery:       recovery,
			Recovered:      recovered,
			ChildIndex:     -1,
			MaterialIndex:  -1,
		}
	}

	unsafeFrac := clamp32(hit.T, 0, 1)
	sep := max(opts.Margin, float32(1e-4))
	approach := -delta.Dot(hit.Normal)
	var dtBack float32
	if approach > 1e-6 {
		dtBack = sep / approach
	} else {
		dtBack = sep / dist
	}
	safeFrac := clamp32(unsafeFrac-dtBack, 0, unsafeFrac)
	if safeFrac > 0 {
		if _, overlaps := w.deepestOverlapFiltered(effectiveShape.Transformed(curOrigin.Add(delta.Scale(safeFrac)), rot), mask, opts.IgnoreBody, opts.IgnoreBodyID, opts.ExcludeBodies, opts.IgnoreTriggers); overlaps {
			lo, hi := float32(0), safeFrac
			for range 10 {
				mid := (lo + hi) * 0.5
				if _, ov := w.deepestOverlapFiltered(effectiveShape.Transformed(curOrigin.Add(delta.Scale(mid)), rot), mask, opts.IgnoreBody, opts.IgnoreBodyID, opts.ExcludeBodies, opts.IgnoreTriggers); ov {
					hi = mid
				} else {
					lo = mid
				}
			}
			safeFrac = lo
		}
	}

	travel := delta.Scale(safeFrac)
	remainder := delta.Sub(travel)
	return TestMotionResult{
		Hit:            true,
		SafeFraction:   safeFrac,
		UnsafeFraction: unsafeFrac,
		Travel:         travel,
		Remainder:      remainder,
		Recovery:       recovery,
		Recovered:      recovered,
		Body:           hit.Body,
		ChildIndex:     hit.ChildIndex,
		TriMesh:        hit.TriMesh,
		Heightfield:    hit.Heightfield,
		Voxel:          hit.Voxel,
		MaterialIndex:  hit.MaterialIndex,
		Point:          hit.Point,
		Normal:         hit.Normal,
		Depth:          0,
	}
}

func overlapTieOrder(h OverlapHit) (int, int) {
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

func overlapBetter(a, b OverlapHit) bool {
	if a.Contact.Depth != b.Contact.Depth {
		return a.Contact.Depth > b.Contact.Depth
	}
	ak, aid := overlapTieOrder(a)
	bk, bid := overlapTieOrder(b)
	if ak != bk {
		return ak < bk
	}
	if aid != bid {
		return aid < bid
	}
	return a.ChildIndex < b.ChildIndex
}

func (w *World) deepestOverlapFiltered(ws Shape, mask LayerMask, ignore *Body, ignoreID int, exclude []*Body, ignoreTriggers bool) (OverlapHit, bool) {
	bounds := ws.Bounds()
	if !boxIsFinite(bounds) {
		return OverlapHit{}, false
	}
	var best OverlapHit
	found := false
	consider := func(h OverlapHit) {
		if !h.Contact.Hit {
			return
		}
		if !found || overlapBetter(h, best) {
			best = h
			found = true
		}
	}

	testPair := func(a, b Shape) Contact {
		if ignoreTriggers {
			return testShapesSolid(a, b)
		}
		return TestShapes(a, b)
	}

	w.bp.queryAABB(bounds, func(p *bpProxy) bool {
		switch p.kind {
		case bpKindBody:
			b := p.body
			if bodyExcluded(b, ignore, ignoreID, exclude) {
				return true
			}
			if ignoreTriggers && b.IsTrigger {
				return true
			}
			if !aabbOverlap(bounds, p.worldBounds) {
				return true
			}
			if b.Shape.Kind == ShapeCompound {
				target := p.worldShape
				for ci, c := range target.Children {
					if ignoreTriggers && c.Trigger {
						continue
					}
					if (c.EffectiveLayer(b.Layer) & mask) == 0 {
						continue
					}
					cs := c.LocalShape()
					if !shapeValid(cs) || !aabbOverlap(bounds, cs.Bounds()) {
						continue
					}
					if ct := testPair(ws, cs); ct.Hit {
						consider(OverlapHit{Body: b, ChildIndex: ci, MaterialIndex: -1, Contact: ct})
					}
				}
				return true
			}
			if (effectiveLayer(b.Layer) & mask) == 0 {
				return true
			}
			if !shapeValid(p.worldShape) {
				return true
			}
			if ct := testPair(ws, p.worldShape); ct.Hit {
				consider(OverlapHit{Body: b, ChildIndex: -1, MaterialIndex: -1, Contact: ct})
			}
		case bpKindTriMesh:
			tm := p.triMesh
			if tm == nil || (effectiveLayer(tm.Layer)&mask) == 0 || !aabbOverlap(bounds, tm.Bounds) {
				return true
			}
			if ct, matIdx := tm.testShapeWithMaterial(ws); ct.Hit {
				consider(OverlapHit{TriMesh: tm, ChildIndex: -1, MaterialIndex: matIdx, Contact: ct})
			}
		case bpKindHeightfield:
			hf := p.heightfield
			if hf == nil || (effectiveLayer(hf.Layer)&mask) == 0 || !aabbOverlap(bounds, hf.Bounds) {
				return true
			}
			if ct, matIdx := hf.testShapeWithMaterial(ws); ct.Hit {
				consider(OverlapHit{Heightfield: hf, ChildIndex: -1, MaterialIndex: matIdx, Contact: ct})
			}
		}
		return true
	})

	for _, vc := range w.voxels {
		if vc == nil || (effectiveLayer(vc.Layer)&mask) == 0 {
			continue
		}
		if ct := testVoxelOverlapAllChildren(vc, ws, ignoreTriggers); ct.Hit {
			consider(OverlapHit{Voxel: vc, ChildIndex: -1, MaterialIndex: -1, Contact: ct})
		}
	}
	return best, found
}

func testVoxelOverlapAllChildren(vc *VoxelCollider, s Shape, ignoreTriggers bool) Contact {
	if s.Kind == ShapeCompound {
		var best Contact
		for _, c := range s.Children {
			if ignoreTriggers && c.Trigger {
				continue
			}
			if ct := testVoxelOverlapAllChildren(vc, c.LocalShape(), ignoreTriggers); ct.Hit && (!best.Hit || ct.Depth > best.Depth) {
				best = ct
			}
		}
		return best
	}
	return vc.TestShape(s)
}

// --- ClosestPoint queries ---

// ClosestPointOptions configures filtering and search radius for World.ClosestPointWith.
type ClosestPointOptions struct {
	// MaxDistance bounds the inclusive Euclidean search radius from the query
	// point. Zero or +Inf searches all colliders in the world; negative or NaN
	// returns no hit. For VoxelColliders whose VoxelGrid does not implement
	// VoxelBoundsGrid, provide a finite MaxDistance to search outside the
	// starting voxel.
	MaxDistance float32
	// LayerMask filters bodies and static colliders by their Layer bitmask.
	// Zero defaults to LayerAll.
	LayerMask LayerMask
	// IgnoreBody optionally excludes one body from the query.
	IgnoreBody *Body
	// IgnoreBodyID optionally excludes the body with this ID from the query.
	IgnoreBodyID int
	// ExcludeBodies optionally excludes additional bodies from the query.
	ExcludeBodies []*Body
	// IgnoreTriggers excludes target trigger bodies, target compound trigger
	// children, and any Trigger children on a compound cast shape when set.
	IgnoreTriggers bool
}

// ClosestPointHit describes the nearest surface point found by World.ClosestPoint,
// World.ClosestPointWith, TriMeshCollider.ClosestPoint, HeightfieldCollider.ClosestPoint,
// or VoxelCollider.ClosestPoint.
//
// When the query point lies inside or on the boundary of a solid shape or solid
// voxel, Inside is true, Distance is 0, Point is the nearest projection onto
// the outer surface of that collider, and Normal is the outward unit normal at
// Point.
type ClosestPointHit struct {
	// Body is the nearest body for World queries, or nil for static colliders.
	Body *Body
	// ChildIndex is the zero-based child index when Body is a ShapeCompound,
	// or -1 otherwise.
	ChildIndex int
	// TriMesh is the nearest triangle-mesh collider, if any.
	TriMesh *TriMeshCollider
	// Heightfield is the nearest heightfield collider, if any.
	Heightfield *HeightfieldCollider
	// Voxel is the nearest voxel collider, if any.
	Voxel *VoxelCollider
	// TriangleIndex is the zero-based index into TriMesh.Triangles for triangle-mesh
	// hits, or -1 otherwise.
	TriangleIndex int
	// MaterialIndex is the zero-based per-triangle or per-cell material index
	// for TriMeshCollider or HeightfieldCollider hits with material tables, or
	// -1 otherwise.
	MaterialIndex int
	// BlockX, BlockY, BlockZ identify the nearest solid voxel coordinate for voxel hits.
	BlockX, BlockY, BlockZ int
	// Point is the closest point on the collider's surface in world space.
	Point Vec3
	// Normal is the outward unit surface normal at Point.
	Normal Vec3
	// Distance is the Euclidean distance from the query point to the collider
	// (0 when Inside is true).
	Distance float32
	// Inside reports whether the query point lies inside or on the boundary of
	// the matched solid collider.
	Inside bool
}

func closestHitTieOrder(h ClosestPointHit) (int, int) {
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

func compareClosestHits(a, b ClosestPointHit) int {
	if c := cmp.Compare(a.Distance, b.Distance); c != 0 {
		return c
	}
	ak, aid := closestHitTieOrder(a)
	bk, bid := closestHitTieOrder(b)
	if c := cmp.Compare(ak, bk); c != 0 {
		return c
	}
	if c := cmp.Compare(aid, bid); c != 0 {
		return c
	}
	if c := cmp.Compare(a.ChildIndex, b.ChildIndex); c != 0 {
		return c
	}
	return cmp.Compare(a.TriangleIndex, b.TriangleIndex)
}

// ClosestPoint returns the nearest surface point to p within maxDist across all
// bodies, triangle meshes, heightfields, and voxel colliders in w. maxDist is
// inclusive and may be +Inf; negative or NaN maxDist returns no hit.
//
// When p lies inside a solid shape or solid voxel, the hit reports Inside true,
// Distance 0, Point projected onto the nearest outer surface, and the outward
// unit Normal. Ties break deterministically (Body, TriMesh, Heightfield, Voxel,
// then ascending ID, ChildIndex, TriangleIndex).
func (w *World) ClosestPoint(p Vec3, maxDist float32) (ClosestPointHit, bool) {
	if w == nil || !isFiniteVec(p) || math.IsNaN(float64(maxDist)) || maxDist < 0 {
		return ClosestPointHit{ChildIndex: -1, TriangleIndex: -1, MaterialIndex: -1}, false
	}
	return w.closestPointCore(p, maxDist, LayerAll, ClosestPointOptions{})
}

// ClosestPointWith returns the nearest surface point to p matching opts.
// A zero opts.MaxDistance searches without a distance cap (+Inf); a zero
// opts.LayerMask defaults to LayerAll. Negative or NaN opts.MaxDistance returns
// no hit.
func (w *World) ClosestPointWith(p Vec3, opts ClosestPointOptions) (ClosestPointHit, bool) {
	if w == nil || !isFiniteVec(p) || math.IsNaN(float64(opts.MaxDistance)) || opts.MaxDistance < 0 {
		return ClosestPointHit{ChildIndex: -1, TriangleIndex: -1, MaterialIndex: -1}, false
	}
	maxDist := opts.MaxDistance
	if maxDist == 0 {
		maxDist = float32(math.Inf(1))
	}
	return w.closestPointCore(p, maxDist, effectiveLayer(opts.LayerMask), opts)
}

func distPruneLimitSq(dist float64) float64 {
	if math.IsInf(dist, 1) {
		return math.Inf(1)
	}
	slack := max(1e-4, float64(dist*1e-5))
	d := dist + slack
	return float64(d * d)
}

func (w *World) closestPointCore(p Vec3, maxDist float32, mask LayerMask, opts ClosestPointOptions) (ClosestPointHit, bool) {
	if mask == 0 {
		return ClosestPointHit{ChildIndex: -1, TriangleIndex: -1, MaterialIndex: -1}, false
	}
	w.bp.ensureInit(w)

	pd := toDV(p)
	best := ClosestPointHit{ChildIndex: -1, TriangleIndex: -1, MaterialIndex: -1}
	found := false
	bestDist := float64(maxDist)
	limitSq := distPruneLimitSq(bestDist)

	consider := func(h ClosestPointHit) {
		if !isFinite32(h.Distance) || !isFiniteVec(h.Point) || !isFiniteVec(h.Normal) || h.Distance > maxDist {
			return
		}
		if !found || compareClosestHits(h, best) < 0 {
			best = h
			found = true
			if float64(h.Distance) < bestDist {
				bestDist = float64(h.Distance)
			}
		}
	}

	w.bp.closestPointOrdered(pd, limitSq, func(pr *bpProxy, curMaxSq float64) (float64, bool) {
		switch pr.kind {
		case bpKindBody:
			b := pr.body
			if bodyExcluded(b, opts.IgnoreBody, opts.IgnoreBodyID, opts.ExcludeBodies) {
				return curMaxSq, true
			}
			if opts.IgnoreTriggers && b.IsTrigger {
				return curMaxSq, true
			}
			if b.Shape.Kind == ShapeCompound {
				ws := pr.worldShape
				for ci, c := range ws.Children {
					if opts.IgnoreTriggers && c.Trigger {
						continue
					}
					if (c.EffectiveLayer(b.Layer) & mask) == 0 {
						continue
					}
					cs := c.LocalShape()
					if !shapeValid(cs) {
						continue
					}
					cb := cs.Bounds()
					if boxIsFinite(cb) && pointAABBDistSq64(pd, toDV(cb.Min()), toDV(cb.Max())) > curMaxSq {
						continue
					}
					if pt, n, dist, inside, ok := closestPointShapeOpt(p, cs, opts.IgnoreTriggers); ok {
						consider(ClosestPointHit{
							Body:          b,
							ChildIndex:    ci,
							TriangleIndex: -1,
							MaterialIndex: -1,
							Point:         pt,
							Normal:        n,
							Distance:      dist,
							Inside:        inside,
						})
					}
				}
			} else {
				if (effectiveLayer(b.Layer) & mask) == 0 {
					return curMaxSq, true
				}
				if !shapeValid(pr.worldShape) {
					return curMaxSq, true
				}
				if pt, n, dist, inside, ok := closestPointShapeOpt(p, pr.worldShape, opts.IgnoreTriggers); ok {
					consider(ClosestPointHit{
						Body:          b,
						ChildIndex:    -1,
						TriangleIndex: -1,
						MaterialIndex: -1,
						Point:         pt,
						Normal:        n,
						Distance:      dist,
						Inside:        inside,
					})
				}
			}
		case bpKindTriMesh:
			tm := pr.triMesh
			if tm == nil || (effectiveLayer(tm.Layer)&mask) == 0 {
				return curMaxSq, true
			}
			searchDist := float32(bestDist)
			if found {
				searchDist = min(maxDist, float32(bestDist+max(1e-4, float64(bestDist*1e-5))))
			}
			if h, ok := tm.ClosestPoint(p, searchDist); ok {
				consider(h)
			}
		case bpKindHeightfield:
			hf := pr.heightfield
			if hf == nil || (effectiveLayer(hf.Layer)&mask) == 0 {
				return curMaxSq, true
			}
			searchDist := float32(bestDist)
			if found {
				searchDist = min(maxDist, float32(bestDist+max(1e-4, float64(bestDist*1e-5))))
			}
			if h, ok := hf.ClosestPoint(p, searchDist); ok {
				consider(h)
			}
		}
		if found {
			nextSq := distPruneLimitSq(bestDist)
			if nextSq < curMaxSq {
				curMaxSq = nextSq
			}
		}
		return curMaxSq, true
	})

	for _, vc := range w.voxels {
		if vc == nil || (effectiveLayer(vc.Layer)&mask) == 0 {
			continue
		}
		searchDist := maxDist
		if found {
			searchDist = min(maxDist, float32(bestDist+max(1e-4, float64(bestDist*1e-5))))
		}
		if h, ok := vc.ClosestPoint(p, searchDist); ok {
			consider(h)
		}
	}

	return best, found
}

// closestPointOnTriangle64 returns the closest point on triangle (a, b, c) to p
// in float64 without FMA contraction (Ericson's Voronoi-region method).
func closestPointOnTriangle64(p, a, b, c dv) dv {
	ab := b.sub(a)
	ac := c.sub(a)
	ap := p.sub(a)
	d1 := ab.dot(ap)
	d2 := ac.dot(ap)
	if d1 <= 0 && d2 <= 0 {
		return a
	}

	bp := p.sub(b)
	d3 := ab.dot(bp)
	d4 := ac.dot(bp)
	if d3 >= 0 && d4 <= d3 {
		return b
	}

	vc := float64(d1*d4) - float64(d3*d2)
	if vc <= 0 && d1 >= 0 && d3 <= 0 {
		den := d1 - d3
		if den == 0 {
			return a
		}
		v := d1 / den
		return a.add(ab.scale(v))
	}

	cp := p.sub(c)
	d5 := ab.dot(cp)
	d6 := ac.dot(cp)
	if d6 >= 0 && d5 <= d6 {
		return c
	}

	vb := float64(d5*d2) - float64(d1*d6)
	if vb <= 0 && d2 >= 0 && d6 <= 0 {
		den := d2 - d6
		if den == 0 {
			return a
		}
		w := d2 / den
		return a.add(ac.scale(w))
	}

	va := float64(d3*d6) - float64(d5*d4)
	if va <= 0 && (d4-d3) >= 0 && (d5-d6) >= 0 {
		den := (d4 - d3) + (d5 - d6)
		if den == 0 {
			return b
		}
		w := (d4 - d3) / den
		return b.add(c.sub(b).scale(w))
	}

	denom := va + vb + vc
	if denom == 0 {
		return a
	}
	inv := 1.0 / denom
	v := vb * inv
	w := vc * inv
	return a.add(ab.scale(v)).add(ac.scale(w))
}

// ClosestPoint finds the closest point on tm's surface to p within maxDist using
// BVH distance branch-and-bound traversal. maxDist is inclusive and may be +Inf;
// negative or NaN maxDist returns no hit.
//
// TriangleIndex reports the zero-based index into tm.Triangles. Ties at identical
// distance break deterministically by lowest TriangleIndex.
func (tm *TriMeshCollider) ClosestPoint(p Vec3, maxDist float32) (ClosestPointHit, bool) {
	none := ClosestPointHit{ChildIndex: -1, TriangleIndex: -1, MaterialIndex: -1}
	if tm == nil || len(tm.nodes) == 0 || len(tm.Triangles) == 0 || len(tm.triOrder) != len(tm.Triangles) || !isFiniteVec(p) || math.IsNaN(float64(maxDist)) || maxDist < 0 {
		return none, false
	}
	pd := toDV(p)
	bestDist := float64(maxDist)
	pruneSq := distPruneLimitSq(bestDist)

	root := &tm.nodes[0]
	dRoot := pointAABBDistSq64(pd, toDV(root.bounds.Min()), toDV(root.bounds.Max()))
	if dRoot > pruneSq {
		return none, false
	}

	type bvhDistItem struct {
		node   int
		distSq float64
	}
	var buf [64]bvhDistItem
	stack := append(buf[:0], bvhDistItem{node: 0, distSq: dRoot})

	bestDistSq := math.Inf(1)
	var bestQ dv
	bestTriIdx := -1
	found := false

	for len(stack) > 0 {
		item := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		if item.distSq > pruneSq {
			continue
		}
		node := &tm.nodes[item.node]
		if node.triCount > 0 {
			for i := 0; i < node.triCount; i++ {
				triIdx := tm.triOrder[node.firstTri+i]
				tri := tm.Triangles[triIdx]
				q := closestPointOnTriangle64(pd, toDV(tri.A), toDV(tri.B), toDV(tri.C))
				ds := pd.sub(q).lenSq()
				if ds < bestDistSq || (ds == bestDistSq && (!found || triIdx < bestTriIdx)) {
					bestDistSq = ds
					bestQ = q
					bestTriIdx = triIdx
					found = true
					bestDist = math.Sqrt(ds)
					pruneSq = distPruneLimitSq(bestDist)
				}
			}
			continue
		}
		left := &tm.nodes[node.left]
		right := &tm.nodes[node.right]
		dL := pointAABBDistSq64(pd, toDV(left.bounds.Min()), toDV(left.bounds.Max()))
		dR := pointAABBDistSq64(pd, toDV(right.bounds.Min()), toDV(right.bounds.Max()))
		hitL := dL <= pruneSq
		hitR := dR <= pruneSq
		if hitL && hitR {
			if dL <= dR {
				stack = append(stack, bvhDistItem{node: node.right, distSq: dR}, bvhDistItem{node: node.left, distSq: dL})
			} else {
				stack = append(stack, bvhDistItem{node: node.left, distSq: dL}, bvhDistItem{node: node.right, distSq: dR})
			}
		} else if hitL {
			stack = append(stack, bvhDistItem{node: node.left, distSq: dL})
		} else if hitR {
			stack = append(stack, bvhDistItem{node: node.right, distSq: dR})
		}
	}

	if !found {
		return none, false
	}
	dist := float32(math.Sqrt(bestDistSq))
	if !isFinite32(dist) || dist > maxDist {
		return none, false
	}
	var n Vec3
	if bestDistSq > 1e-12 {
		n = pd.sub(bestQ).norm().vec3().Norm()
	} else {
		n = tm.Triangles[bestTriIdx].Normal()
	}
	if n.LenSq() == 0 {
		n = Vec3{Y: 1}
	}
	return ClosestPointHit{
		TriMesh:       tm,
		ChildIndex:    -1,
		TriangleIndex: bestTriIdx,
		MaterialIndex: tm.triangleMaterialIndex(bestTriIdx),
		Point:         bestQ.vec3(),
		Normal:        n,
		Distance:      dist,
		Inside:        false,
	}, true
}

// ClosestPoint finds the closest point on hf's terrain surface to p within
// maxDist using expanding cell rings around the projected grid cell. maxDist is
// inclusive and may be +Inf; negative or NaN maxDist returns no hit.
func (hf *HeightfieldCollider) ClosestPoint(p Vec3, maxDist float32) (ClosestPointHit, bool) {
	none := ClosestPointHit{ChildIndex: -1, TriangleIndex: -1, MaterialIndex: -1}
	if !hf.valid() || !isFiniteVec(p) || math.IsNaN(float64(maxDist)) || maxDist < 0 {
		return none, false
	}
	pd := toDV(p)
	bestDist := float64(maxDist)
	if pointAABBDistSq64(pd, toDV(hf.Bounds.Min()), toDV(hf.Bounds.Max())) > distPruneLimitSq(bestDist) {
		return none, false
	}

	maxCX := hf.Cols - 2
	maxCZ := hf.Rows - 2
	gx := (float64(p.X) - float64(hf.Origin.X)) / float64(hf.CellSize)
	gz := (float64(p.Z) - float64(hf.Origin.Z)) / float64(hf.CellSize)
	cx0 := int(math.Floor(min(max(gx, 0.0), float64(maxCX))))
	cz0 := int(math.Floor(min(max(gz, 0.0), float64(maxCZ))))

	bestDistSq := math.Inf(1)
	var bestQ dv
	var bestTri Triangle
	bestCX, bestCZ := -1, -1
	found := false

	testCell := func(cx, cz int) {
		if hf.IsHole(cx, cz) {
			return
		}
		t0, t1 := hf.cellTriangles(cx, cz)
		q0 := closestPointOnTriangle64(pd, toDV(t0.A), toDV(t0.B), toDV(t0.C))
		if ds := pd.sub(q0).lenSq(); ds < bestDistSq || (!found && ds == bestDistSq) {
			bestDistSq = ds
			bestQ = q0
			bestTri = t0
			bestCX, bestCZ = cx, cz
			found = true
			bestDist = math.Sqrt(ds)
		}
		q1 := closestPointOnTriangle64(pd, toDV(t1.A), toDV(t1.B), toDV(t1.C))
		if ds := pd.sub(q1).lenSq(); ds < bestDistSq || (!found && ds == bestDistSq) {
			bestDistSq = ds
			bestQ = q1
			bestTri = t1
			bestCX, bestCZ = cx, cz
			found = true
			bestDist = math.Sqrt(ds)
		}
	}

	maxRing := max(max(cx0, maxCX-cx0), max(cz0, maxCZ-cz0))
	cellSize64 := float64(hf.CellSize)
	for r := 0; r <= maxRing; r++ {
		if r >= 2 && float64(r-1)*cellSize64 > bestDist+max(1e-4, float64(bestDist*1e-5)) {
			break
		}
		if r == 0 {
			testCell(cx0, cz0)
			continue
		}
		zLo := max(0, cz0-r)
		zHi := min(maxCZ, cz0+r)
		xLo := max(0, cx0-r)
		xHi := min(maxCX, cx0+r)
		for cz := zLo; cz <= zHi; cz++ {
			if cz == cz0-r || cz == cz0+r {
				for cx := xLo; cx <= xHi; cx++ {
					testCell(cx, cz)
				}
			} else {
				if cx0-r >= 0 {
					testCell(cx0-r, cz)
				}
				if cx0+r <= maxCX {
					testCell(cx0+r, cz)
				}
			}
		}
	}

	if !found {
		return none, false
	}
	dist := float32(math.Sqrt(bestDistSq))
	if !isFinite32(dist) || dist > maxDist {
		return none, false
	}
	var n Vec3
	if bestDistSq > 1e-12 {
		n = pd.sub(bestQ).norm().vec3().Norm()
	} else {
		n = bestTri.Normal()
	}
	if n.LenSq() == 0 {
		n = Vec3{Y: 1}
	}
	return ClosestPointHit{
		Heightfield:   hf,
		ChildIndex:    -1,
		TriangleIndex: -1,
		MaterialIndex: hf.cellMaterialIndex(bestCX, bestCZ),
		Point:         bestQ.vec3(),
		Normal:        n,
		Distance:      dist,
		Inside:        false,
	}, true
}

// ClosestPoint finds the closest point on solid blocks in vc to p within
// maxDist. When p lies inside a solid voxel, Inside is true, Distance is 0, and
// Point/Normal lie on the nearest outer face of that block.
//
// maxDist is inclusive and may be +Inf; negative or NaN maxDist returns no hit.
// If vc.Grid does not implement VoxelBoundsGrid and maxDist is +Inf, only the
// voxel containing p is inspected.
func (vc *VoxelCollider) ClosestPoint(p Vec3, maxDist float32) (ClosestPointHit, bool) {
	none := ClosestPointHit{ChildIndex: -1, TriangleIndex: -1, MaterialIndex: -1}
	if !vc.valid() || !isFiniteVec(p) || math.IsNaN(float64(maxDist)) || maxDist < 0 {
		return none, false
	}
	vs := float64(vc.Grid.VoxelSize())
	invVS := 1.0 / vs
	vx0, okVX := safeVoxelFloor(float64(p.X-vc.Origin.X) * invVS)
	vy0, okVY := safeVoxelFloor(float64(p.Y-vc.Origin.Y) * invVS)
	vz0, okVZ := safeVoxelFloor(float64(p.Z-vc.Origin.Z) * invVS)

	g := vc.Grid
	if okVX && okVY && okVZ && g.IsSolid(vx0, vy0, vz0) {
		vb := vc.voxelBox(vx0, vy0, vz0)
		mask := vc.solidNeighborMask(vx0, vy0, vz0)
		pt, n := closestPointInsideVoxel(p, vb, mask)
		return ClosestPointHit{
			Voxel:         vc,
			ChildIndex:    -1,
			TriangleIndex: -1,
			MaterialIndex: -1,
			BlockX:        vx0,
			BlockY:        vy0,
			BlockZ:        vz0,
			Point:         pt,
			Normal:        n,
			Distance:      0,
			Inside:        true,
		}, true
	}

	hasBounds := false
	var gx0, gy0, gz0, gx1, gy1, gz1 int
	if bg, ok := vc.Grid.(VoxelBoundsGrid); ok {
		bMin, bMax, hasBlocks := bg.VoxelBounds()
		if !hasBlocks {
			return none, false
		}
		worldBounds := BoxFromMinMax(bMin.Add(vc.Origin), bMax.Add(vc.Origin))
		if !boxIsFinite(worldBounds) {
			return none, false
		}
		if pointAABBDistSq64(toDV(p), toDV(worldBounds.Min()), toDV(worldBounds.Max())) > distPruneLimitSq(float64(maxDist)) {
			return none, false
		}
		var okRange bool
		gx0, gy0, gz0, gx1, gy1, gz1, okRange = vc.voxelRange(worldBounds)
		if !okRange {
			return none, false
		}
		hasBounds = true
	}

	const maxUnboundedRing = 64
	var xLo, yLo, zLo, xHi, yHi, zHi int
	var cx, cy, cz int
	if hasBounds {
		clampAxis := func(coord, orig float32, loG, hiG int) (int, int, int, bool) {
			pLoc := float64((float64(coord) - float64(orig)) * invVS)
			var lo, hi int
			if math.IsInf(float64(maxDist), 1) {
				lo, hi = loG, hiG
			} else {
				rCells := float64(float64(maxDist) * invVS)
				const eps = 1e-6
				fLo := math.Floor((pLoc - rCells) - eps)
				fHi := math.Floor((pLoc + rCells) + eps)
				if fHi < float64(loG) || fLo > float64(hiG) {
					return 0, 0, 0, false
				}
				lo = int(max(fLo, float64(loG)))
				hi = int(min(fHi, float64(hiG)))
			}
			if lo > hi {
				return 0, 0, 0, false
			}
			c := int(min(max(math.Floor(pLoc), float64(lo)), float64(hi)))
			return lo, hi, c, true
		}
		var okA, okB, okC bool
		xLo, xHi, cx, okA = clampAxis(p.X, vc.Origin.X, gx0, gx1)
		yLo, yHi, cy, okB = clampAxis(p.Y, vc.Origin.Y, gy0, gy1)
		zLo, zHi, cz, okC = clampAxis(p.Z, vc.Origin.Z, gz0, gz1)
		if !okA || !okB || !okC {
			return none, false
		}
	} else {
		if !okVX || !okVY || !okVZ || math.IsInf(float64(maxDist), 1) {
			return none, false
		}
		rCells := float64(float64(maxDist)*invVS) + 1.0
		var ring int
		if rCells >= maxUnboundedRing {
			ring = maxUnboundedRing
		} else {
			ring = int(math.Ceil(rCells))
		}
		xLo, xHi = vx0-ring, vx0+ring
		yLo, yHi = vy0-ring, vy0+ring
		zLo, zHi = vz0-ring, vz0+ring
		cx, cy, cz = vx0, vy0, vz0
	}

	maxRing := max(max(cx-xLo, xHi-cx), max(max(cy-yLo, yHi-cy), max(cz-zLo, zHi-cz)))
	if !hasBounds && maxRing > maxUnboundedRing {
		maxRing = maxUnboundedRing
	}

	pd := toDV(p)
	bestDist := float64(maxDist)
	bestDistSq := math.Inf(1)
	var bestPt, bestN Vec3
	var bestX, bestY, bestZ int
	found := false
	visited := 0
	const maxVoxelClosestVisits = 1 << 18

	testBlock := func(x, y, z int) bool {
		visited++
		if !g.IsSolid(x, y, z) {
			return visited < maxVoxelClosestVisits
		}
		vb := vc.voxelBox(x, y, z)
		pt, n, dSq := closestPointBoxOutside64(pd, vb)
		if dSq < bestDistSq || (dSq == bestDistSq && (!found || y < bestY || (y == bestY && (z < bestZ || (z == bestZ && x < bestX))))) {
			bestDistSq = dSq
			bestPt = pt
			bestN = n
			bestX, bestY, bestZ = x, y, z
			found = true
			bestDist = math.Sqrt(dSq)
		}
		return visited < maxVoxelClosestVisits
	}

	aborted := false
	for r := 0; r <= maxRing && !aborted; r++ {
		if r >= 2 && float64(r-1)*vs > bestDist+max(1e-4, float64(bestDist*1e-5)) {
			break
		}
		if r == 0 {
			if !testBlock(cx, cy, cz) {
				aborted = true
			}
			continue
		}
		ryLo := max(yLo, cy-r)
		ryHi := min(yHi, cy+r)
		rzLo := max(zLo, cz-r)
		rzHi := min(zHi, cz+r)
		rxLo := max(xLo, cx-r)
		rxHi := min(xHi, cx+r)
		for y := ryLo; y <= ryHi && !aborted; y++ {
			yEdge := y == cy-r || y == cy+r
			for z := rzLo; z <= rzHi && !aborted; z++ {
				zEdge := z == cz-r || z == cz+r
				if yEdge || zEdge {
					for x := rxLo; x <= rxHi; x++ {
						if !testBlock(x, y, z) {
							aborted = true
							break
						}
					}
				} else {
					if cx-r >= xLo && !testBlock(cx-r, y, z) {
						aborted = true
						break
					}
					if cx+r <= xHi && !testBlock(cx+r, y, z) {
						aborted = true
						break
					}
				}
			}
		}
	}

	if !found {
		return none, false
	}
	dist := float32(math.Sqrt(bestDistSq))
	if !isFinite32(dist) || dist > maxDist {
		return none, false
	}
	return ClosestPointHit{
		Voxel:         vc,
		ChildIndex:    -1,
		TriangleIndex: -1,
		MaterialIndex: -1,
		BlockX:        bestX,
		BlockY:        bestY,
		BlockZ:        bestZ,
		Point:         bestPt,
		Normal:        bestN,
		Distance:      dist,
		Inside:        dist == 0,
	}, true
}

func closestPointInsideVoxel(p Vec3, vb Box, occluded voxelFaceMask) (Vec3, Vec3) {
	bMin, bMax := vb.Min(), vb.Max()
	type faceCand struct {
		mask voxelFaceMask
		dist float32
		pt   Vec3
		n    Vec3
	}
	cands := [6]faceCand{
		{voxelFacePosY, bMax.Y - p.Y, Vec3{X: p.X, Y: bMax.Y, Z: p.Z}, Vec3{Y: 1}},
		{voxelFaceNegY, p.Y - bMin.Y, Vec3{X: p.X, Y: bMin.Y, Z: p.Z}, Vec3{Y: -1}},
		{voxelFacePosX, bMax.X - p.X, Vec3{X: bMax.X, Y: p.Y, Z: p.Z}, Vec3{X: 1}},
		{voxelFaceNegX, p.X - bMin.X, Vec3{X: bMin.X, Y: p.Y, Z: p.Z}, Vec3{X: -1}},
		{voxelFacePosZ, bMax.Z - p.Z, Vec3{X: p.X, Y: p.Y, Z: bMax.Z}, Vec3{Z: 1}},
		{voxelFaceNegZ, p.Z - bMin.Z, Vec3{X: p.X, Y: p.Y, Z: bMin.Z}, Vec3{Z: -1}},
	}
	bestDist := float32(math.MaxFloat32)
	var bestPt, bestN Vec3
	found := false
	for _, c := range cands {
		if occluded&c.mask != 0 {
			continue
		}
		if c.dist < bestDist {
			bestDist = c.dist
			bestPt = c.pt
			bestN = c.n
			found = true
		}
	}
	if found {
		return bestPt, bestN
	}
	for _, c := range cands {
		if c.dist < bestDist {
			bestDist = c.dist
			bestPt = c.pt
			bestN = c.n
		}
	}
	return bestPt, bestN
}

func closestPointBoxOutside64(pd dv, b Box) (Vec3, Vec3, float64) {
	bMin, bMax := toDV(b.Min()), toDV(b.Max())
	clamped := dv{
		x: min(max(pd.x, bMin.x), bMax.x),
		y: min(max(pd.y, bMin.y), bMax.y),
		z: min(max(pd.z, bMin.z), bMax.z),
	}
	diff := pd.sub(clamped)
	dSq := diff.lenSq()
	if dSq > 0 {
		return clamped.vec3(), diff.scale(1.0 / math.Sqrt(dSq)).vec3().Norm(), dSq
	}
	pt, n := closestPointInsideBoxLocal(pd.sub(toDV(b.Center)), toDV(b.HalfExtents))
	return pt.add(toDV(b.Center)).vec3(), n.vec3().Norm(), 0
}

func closestPointInsideBoxLocal(localP, he dv) (dv, dv) {
	dxPos := he.x - localP.x
	dxNeg := localP.x + he.x
	dyPos := he.y - localP.y
	dyNeg := localP.y + he.y
	dzPos := he.z - localP.z
	dzNeg := localP.z + he.z

	minFace := dxPos
	normal := dv{1, 0, 0}
	pt := dv{he.x, localP.y, localP.z}

	if dxNeg < minFace {
		minFace = dxNeg
		normal = dv{-1, 0, 0}
		pt = dv{-he.x, localP.y, localP.z}
	}
	if dyPos < minFace {
		minFace = dyPos
		normal = dv{0, 1, 0}
		pt = dv{localP.x, he.y, localP.z}
	}
	if dyNeg < minFace {
		minFace = dyNeg
		normal = dv{0, -1, 0}
		pt = dv{localP.x, -he.y, localP.z}
	}
	if dzPos < minFace {
		minFace = dzPos
		normal = dv{0, 0, 1}
		pt = dv{localP.x, localP.y, he.z}
	}
	if dzNeg < minFace {
		minFace = dzNeg
		normal = dv{0, 0, -1}
		pt = dv{localP.x, localP.y, -he.z}
	}

	if minFace <= 1e-6 {
		var combined dv
		if dxPos <= 1e-6 {
			combined.x += 1
		}
		if dxNeg <= 1e-6 {
			combined.x -= 1
		}
		if dyPos <= 1e-6 {
			combined.y += 1
		}
		if dyNeg <= 1e-6 {
			combined.y -= 1
		}
		if dzPos <= 1e-6 {
			combined.z += 1
		}
		if dzNeg <= 1e-6 {
			combined.z -= 1
		}
		if combined.lenSq() > 0 {
			normal = combined.norm()
		}
	}
	return pt, normal
}

// closestPointShapeOpt computes the closest surface point on s to p for all 8
// ShapeKind values. When p lies inside or on s's boundary, inside is true,
// dist is 0, point is the nearest boundary projection, and normal is outward.
func closestPointShapeOpt(p Vec3, s Shape, ignoreTriggers bool) (point, normal Vec3, dist float32, inside, ok bool) {
	if !isFiniteVec(p) || !shapeValid(s) {
		return Vec3{}, Vec3{}, 0, false, false
	}
	pd := toDV(p)
	switch s.Kind {
	case ShapeSphere:
		c := toDV(s.Sphere.Center)
		r := float64(s.Sphere.Radius)
		d := pd.sub(c)
		l := d.length()
		if l > r {
			n := d.scale(1.0 / l)
			return c.add(n.scale(r)).vec3(), n.vec3().Norm(), float32(l - r), false, true
		}
		n := dv{0, 1, 0}
		if l > 1e-12 {
			n = d.scale(1.0 / l)
		}
		return c.add(n.scale(r)).vec3(), n.vec3().Norm(), 0, true, true

	case ShapeBox:
		rot, oriented := s.orientedBox()
		var localP dv
		var f boxFrame
		if oriented {
			f = newBoxFrame(s.Box.Center, rot)
			localP = toDV(f.toLocal(p))
		} else {
			localP = pd.sub(toDV(s.Box.Center))
		}
		he := toDV(s.Box.HalfExtents)
		clamped := dv{
			x: min(max(localP.x, -he.x), he.x),
			y: min(max(localP.y, -he.y), he.y),
			z: min(max(localP.z, -he.z), he.z),
		}
		diff := localP.sub(clamped)
		dSq := diff.lenSq()
		var locPt, locN dv
		var d float64
		if dSq > 0 {
			d = math.Sqrt(dSq)
			locPt = clamped
			locN = diff.scale(1.0 / d)
			inside = false
		} else {
			locPt, locN = closestPointInsideBoxLocal(localP, he)
			d = 0
			inside = true
		}
		if oriented {
			return f.toWorld(locPt.vec3()), f.dirToWorld(locN.vec3()).Norm(), float32(d), inside, true
		}
		return locPt.add(toDV(s.Box.Center)).vec3(), locN.vec3().Norm(), float32(d), inside, true

	case ShapeCapsule:
		a, b := toDV(s.Capsule.A), toDV(s.Capsule.B)
		r := float64(s.Capsule.Radius)
		ab := b.sub(a)
		abLenSq := ab.lenSq()
		var axisPt dv
		if abLenSq <= 1e-24 {
			axisPt = a
		} else {
			t := min(max(pd.sub(a).dot(ab)/abLenSq, 0.0), 1.0)
			axisPt = a.add(ab.scale(t))
		}
		diff := pd.sub(axisPt)
		l := diff.length()
		if l > r {
			n := diff.scale(1.0 / l)
			return axisPt.add(n.scale(r)).vec3(), n.vec3().Norm(), float32(l - r), false, true
		}
		var n dv
		if l > 1e-12 {
			n = diff.scale(1.0 / l)
		} else if cn, okN := coincidentNormal(s.Capsule.B.Sub(s.Capsule.A), Vec3{}, Vec3{}); okN {
			n = toDV(cn)
		} else {
			n = dv{0, 1, 0}
		}
		return axisPt.add(n.scale(r)).vec3(), n.vec3().Norm(), 0, true, true

	case ShapeCylinder:
		a, b := toDV(s.Cylinder.A), toDV(s.Cylinder.B)
		axis := b.sub(a)
		h := axis.length()
		if h <= 1e-12 {
			return Vec3{}, Vec3{}, 0, false, false
		}
		u := axis.scale(1.0 / h)
		r := float64(s.Cylinder.Radius)
		d := pd.sub(a)
		z := d.dot(u)
		rad := d.sub(u.scale(z))
		rho := rad.length()
		var rHat dv
		if rho > 1e-12 {
			rHat = rad.scale(1.0 / rho)
		} else {
			rHat, _ = perpBasis(u)
		}
		if z >= 0 && z <= h && rho <= r {
			dSide := r - rho
			dA := z
			dB := h - z
			pt := a.add(u.scale(z)).add(rHat.scale(r))
			n := rHat
			bestD := dSide
			if dA < bestD {
				bestD = dA
				pt = a.add(rHat.scale(rho))
				n = u.neg()
			}
			if dB < bestD {
				pt = b.add(rHat.scale(rho))
				n = u
			}
			return pt.vec3(), n.vec3().Norm(), 0, true, true
		}
		zC := min(max(z, 0.0), h)
		rhoC := min(rho, r)
		pt := a.add(u.scale(zC)).add(rHat.scale(rhoC))
		diff := pd.sub(pt)
		l := diff.length()
		if l <= 1e-12 {
			n := rHat
			if rho <= r {
				if z > h {
					n = u
				} else if z < 0 {
					n = u.neg()
				}
			} else if z > h {
				n = rHat.add(u).norm()
			} else if z < 0 {
				n = rHat.sub(u).norm()
			}
			return pt.vec3(), n.vec3().Norm(), 0, true, true
		}
		return pt.vec3(), diff.scale(1.0 / l).vec3().Norm(), float32(l), false, true

	case ShapeConvexHull:
		c := toCvx(s)
		if !c.valid() || len(c.hull.faces) == 0 {
			return Vec3{}, Vec3{}, 0, false, false
		}
		pLoc := c.local(pd.sub(c.center))
		maxSD := math.Inf(-1)
		bestFace := 0
		bestInDist := math.Inf(1)
		for i, f := range c.hull.faces {
			sd := f.n.dot(pLoc) - f.d
			if sd > maxSD {
				maxSD = sd
			}
			if inDist := -sd; inDist < bestInDist {
				bestInDist = inDist
				bestFace = i
			}
		}
		if maxSD <= 1e-12 {
			f := c.hull.faces[bestFace]
			projLoc := pLoc.add(f.n.scale(max(0.0, f.d-f.n.dot(pLoc))))
			wPt := c.world(projLoc)
			wN := c.axes[0].scale(f.n.x).add(c.axes[1].scale(f.n.y)).add(c.axes[2].scale(f.n.z))
			return wPt.vec3(), wN.vec3().Norm(), 0, true, true
		}
		pt, n, surfDist, onBoundary, okC := closestPointConvex64(pd, c)
		if !okC {
			return Vec3{}, Vec3{}, 0, false, false
		}
		if onBoundary {
			f := c.hull.faces[bestFace]
			projLoc := pLoc.add(f.n.scale(f.d - f.n.dot(pLoc)))
			wPt := c.world(projLoc)
			wN := c.axes[0].scale(f.n.x).add(c.axes[1].scale(f.n.y)).add(c.axes[2].scale(f.n.z))
			return wPt.vec3(), wN.vec3().Norm(), 0, true, true
		}
		return pt.vec3(), n.vec3().Norm(), float32(surfDist), false, true

	case ShapeTaperedCapsule:
		g := analyzeTaperedCapsule(s.TaperedCapsule)
		if !g.valid {
			return Vec3{}, Vec3{}, 0, false, false
		}
		if g.sphere {
			return closestPointShapeOpt(p, SphereShape(Sphere{Center: g.sphC.vec3(), Radius: float32(g.sphR)}), ignoreTriggers)
		}
		if taperedCapsuleContainsPoint(s.TaperedCapsule, p) {
			pt, n := closestPointInsideTaperedCapsule(pd, g)
			return pt.vec3(), n.vec3().Norm(), 0, true, true
		}
		pt, n, surfDist, onBoundary, okC := closestPointConvex64(pd, toCvx(s))
		if !okC {
			return Vec3{}, Vec3{}, 0, false, false
		}
		if onBoundary {
			ptIn, nIn := closestPointInsideTaperedCapsule(pd, g)
			return ptIn.vec3(), nIn.vec3().Norm(), 0, true, true
		}
		return pt.vec3(), n.vec3().Norm(), float32(surfDist), false, true

	case ShapeTaperedCylinder:
		g := analyzeTaperedCylinder(s.TaperedCylinder)
		if !g.valid {
			return Vec3{}, Vec3{}, 0, false, false
		}
		if taperedCylinderContainsPoint(s.TaperedCylinder, p) {
			pt, n := closestPointInsideTaperedCylinder(pd, g)
			return pt.vec3(), n.vec3().Norm(), 0, true, true
		}
		pt, n, surfDist, onBoundary, okC := closestPointConvex64(pd, toCvx(s))
		if !okC {
			return Vec3{}, Vec3{}, 0, false, false
		}
		if onBoundary {
			ptIn, nIn := closestPointInsideTaperedCylinder(pd, g)
			return ptIn.vec3(), nIn.vec3().Norm(), 0, true, true
		}
		return pt.vec3(), n.vec3().Norm(), float32(surfDist), false, true

	case ShapeTriMesh:
		g := s.TriMesh.geom
		if g == nil || len(g.nodes) == 0 || len(g.triangles) == 0 {
			return Vec3{}, Vec3{}, 0, false, false
		}
		f := newBoxFrame(s.TriMesh.Center, normalizedQuat(s.Rot))
		lp := f.toLocal(p)
		lpd := toDV(lp)
		bestDistSq := math.Inf(1)
		var bestPt, bestN Vec3
		bestTriIdx := -1
		found := false

		var buf [64]int
		stack := append(buf[:0], 0)
		for len(stack) > 0 {
			node := &g.nodes[stack[len(stack)-1]]
			stack = stack[:len(stack)-1]
			if pointAABBDistSq64(lpd, toDV(node.bounds.Min()), toDV(node.bounds.Max())) > bestDistSq {
				continue
			}
			if node.triCount > 0 {
				for i := 0; i < node.triCount; i++ {
					triIdx := g.triOrder[node.firstTri+i]
					tri := g.triangles[triIdx]
					q := closestPointOnTriangle(lp, tri.A, tri.B, tri.C)
					diff := lp.Sub(q)
					ds := float64(diff.LenSq())
					if !found || ds < bestDistSq || (ds == bestDistSq && triIdx < bestTriIdx) {
						bestDistSq = ds
						bestPt = q
						if ds > 1e-12 {
							bestN = diff.Norm()
						} else {
							n := tri.Normal()
							if n.LenSq() == 0 {
								n = Vec3{Y: 1}
							}
							bestN = n
						}
						bestTriIdx = triIdx
						found = true
					}
				}
				continue
			}
			dL := pointAABBDistSq64(lpd, toDV(g.nodes[node.left].bounds.Min()), toDV(g.nodes[node.left].bounds.Max()))
			dR := pointAABBDistSq64(lpd, toDV(g.nodes[node.right].bounds.Min()), toDV(g.nodes[node.right].bounds.Max()))
			if dL <= dR {
				if dR <= bestDistSq {
					stack = append(stack, node.right)
				}
				if dL <= bestDistSq {
					stack = append(stack, node.left)
				}
			} else {
				if dL <= bestDistSq {
					stack = append(stack, node.left)
				}
				if dR <= bestDistSq {
					stack = append(stack, node.right)
				}
			}
		}
		if !found {
			return Vec3{}, Vec3{}, 0, false, false
		}
		return f.toWorld(bestPt), f.dirToWorld(bestN).Norm(), float32(math.Sqrt(bestDistSq)), false, true

	case ShapeCompound:
		bestDist := float32(math.Inf(1))
		var bestPt, bestN Vec3
		bestInside := false
		found := false
		for _, c := range s.Children {
			if ignoreTriggers && c.Trigger {
				continue
			}
			pt, n, d, ins, okC := closestPointShapeOpt(p, c.LocalShape(), ignoreTriggers)
			if !okC {
				continue
			}
			if !found || d < bestDist {
				bestPt, bestN, bestDist, bestInside = pt, n, d, ins
				found = true
				if d == 0 {
					break
				}
			}
		}
		return bestPt, bestN, bestDist, bestInside, found
	default:
		return Vec3{}, Vec3{}, 0, false, false
	}
}

func closestPointConvex64(pd dv, c cvx) (pt, n dv, dist float64, onBoundary, ok bool) {
	if !c.valid() {
		return dv{}, dv{}, 0, false, false
	}
	ptCvx := cvx{kind: cvxPoint, p: [3]dv{pd}}
	_, _, pb, overlap := gjk(&ptCvx, &c, 1e-12)
	if overlap {
		return dv{}, dv{}, 0, true, true
	}
	diff := pd.sub(pb)
	coreDist := diff.length()
	if coreDist <= 1e-12 {
		return dv{}, dv{}, 0, true, true
	}
	n = diff.scale(1.0 / coreDist)
	surfDist := coreDist - c.margin
	if surfDist <= 1e-12 {
		return dv{}, dv{}, 0, true, true
	}
	pt = pb.add(n.scale(c.margin))
	return pt, n, surfDist, false, true
}

func closestPointInsideTaperedCapsule(pd dv, g taperedCapsuleGeom) (dv, dv) {
	dA := pd.sub(g.a)
	z := dA.dot(g.u)
	rad := dA.sub(g.u.scale(z))
	rho := rad.length()
	var rHat dv
	if rho > 1e-12 {
		rHat = rad.scale(1.0 / rho)
	} else {
		rHat, _ = perpBasis(g.u)
	}

	bestD := math.Inf(1)
	var bestPt, bestN dv

	// 1. Conical lateral band for z in [zA, zB].
	nCone := rHat.scale(g.cosA).add(g.u.scale(g.sinA))
	dCone := g.rA - (float64(rho*g.cosA) + float64(z*g.sinA))
	if dCone >= -1e-9 {
		dc := max(dCone, 0.0)
		ptCone := pd.add(nCone.scale(dc))
		zProj := ptCone.sub(g.a).dot(g.u)
		epsZ := float64(1e-7 * (1.0 + g.h))
		if zProj >= g.zA-epsZ && zProj <= g.zB+epsZ && dc < bestD {
			bestD = dc
			bestPt = ptCone
			bestN = nCone
		}
	}

	// 2. Spherical cap A.
	if g.rA > 0 {
		lA := dA.length()
		nA := g.u.neg()
		if lA > 1e-12 {
			nA = dA.scale(1.0 / lA)
		}
		if nA.dot(g.u) <= g.sinA+1e-7 {
			dSph := max(g.rA-lA, 0.0)
			if dSph < bestD {
				bestD = dSph
				bestPt = g.a.add(nA.scale(g.rA))
				bestN = nA
			}
		}
	}

	// 3. Spherical cap B.
	if g.rB > 0 {
		dB := pd.sub(g.b)
		lB := dB.length()
		nB := g.u
		if lB > 1e-12 {
			nB = dB.scale(1.0 / lB)
		}
		if nB.dot(g.u) >= g.sinA-1e-7 {
			dSph := max(g.rB-lB, 0.0)
			if dSph < bestD {
				bestD = dSph
				bestPt = g.b.add(nB.scale(g.rB))
				bestN = nB
			}
		}
	}

	if math.IsInf(bestD, 1) {
		dc := max(dCone, 0.0)
		return pd.add(nCone.scale(dc)), nCone
	}
	return bestPt, bestN
}

func closestPointInsideTaperedCylinder(pd dv, g taperedCylinderGeom) (dv, dv) {
	d := pd.sub(g.a)
	z := d.dot(g.u)
	rad := d.sub(g.u.scale(z))
	rho := rad.length()
	var rHat dv
	if rho > 1e-12 {
		rHat = rad.scale(1.0 / rho)
	} else {
		rHat, _ = perpBasis(g.u)
	}

	nSide := rHat.scale(g.cosBeta).add(g.u.scale(g.sinBeta))
	dSide := max(float64(g.rA*g.cosBeta)-(float64(rho*g.cosBeta)+float64(z*g.sinBeta)), 0.0)
	bestD := dSide
	bestPt := pd.add(nSide.scale(dSide))
	bestN := nSide

	if g.rA > 0 {
		dA := max(z, 0.0)
		if dA < bestD {
			bestD = dA
			bestPt = g.a.add(rHat.scale(min(rho, g.rA)))
			bestN = g.u.neg()
		}
	}
	if g.rB > 0 {
		dB := max(g.h-z, 0.0)
		if dB < bestD {
			bestPt = g.b.add(rHat.scale(min(rho, g.rB)))
			bestN = g.u
		}
	}
	return bestPt, bestN
}

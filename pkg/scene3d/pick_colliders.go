package scene3d

import (
	"math"
	"reflect"
	"sync"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
)

// PixelPickThreshold converts a screen-space pixel radius for camera cam and
// viewport height viewH into world-space and angular ray-distance tolerances
// suitable for [LineCollider] and [PointCloudCollider].
//
// For a perspective camera, worldThreshold is 0 and angularThreshold is
// 2*tan(FOVY/2)*pixelRadius/viewH (or (TanTop-TanBottom)*pixelRadius/viewH for
// asymmetric frustums). For an orthographic camera, worldThreshold is
// OrthoHeight*pixelRadius/viewH and angularThreshold is 0. Returns (0, 0) for
// nil or invalid inputs (including FOVY >= pi).
func PixelPickThreshold(cam *Camera, pixelRadius, viewH float32) (worldThreshold, angularThreshold float32) {
	if cam == nil || !(pixelRadius > 0) || !(viewH > 0) || !finite32Pick(pixelRadius) || !finite32Pick(viewH) {
		return 0, 0
	}
	eff := cam.Projection.effective()
	if eff.Kind == ProjectionOrthographic {
		return eff.OrthoHeight * (pixelRadius / viewH), 0
	}
	if eff.Asymmetric && eff.validAsymmetricTangents() {
		span := eff.TanTop - eff.TanBottom
		if !finite32Pick(span) || !(span > 0) {
			return 0, 0
		}
		return 0, span * (pixelRadius / viewH)
	}
	if !(eff.FOVY > 0) || eff.FOVY >= math.Pi {
		return 0, 0
	}
	tanHalfY := float32(math.Tan(float64(eff.FOVY) * 0.5))
	if !finite32Pick(tanHalfY) || !(tanHalfY > 0) {
		return 0, 0
	}
	return 0, 2 * tanHalfY * (pixelRadius / viewH)
}

// PixelAngularThreshold returns the perspective ray-distance angular threshold
// (world units per unit distance along the ray) corresponding to pixelRadius in
// a viewport of height viewH. Returns 0 for orthographic or invalid inputs.
func PixelAngularThreshold(cam *Camera, pixelRadius, viewH float32) float32 {
	_, ang := PixelPickThreshold(cam, pixelRadius, viewH)
	return ang
}

// InstancedCollider performs ray intersection against multiple transformed
// instances of a base [Collider], accelerated by a lazy instance-level AABB BVH.
//
// Instance transforms live in the owning node's local space and compose with
// the node's WorldMatrix during raycasts. Hidden instances (Visible[i] == false)
// and instances with singular or non-finite transforms are skipped cleanly.
// On a hit, [RayHit.InstanceID] holds the 0-based index into Transforms.
type InstancedCollider struct {
	Base       Collider
	Transforms []math3d.Mat4
	Visible    []bool

	mu          sync.RWMutex
	bounds      math3d.AABB
	boundsOK    bool
	bvh         *staticBVH
	bvhBase     Collider
	bvhBaseBox  math3d.AABB
	bvhTransPtr *math3d.Mat4
	bvhTransLen int
	bvhVisPtr   *bool
	bvhVisLen   int
	bvhGen      uint64
	dirty       uint64
}

// NewInstancedColliderFromTransforms constructs an [InstancedCollider] pairing
// base with transforms (all instances visible by default).
func NewInstancedColliderFromTransforms(base Collider, transforms []math3d.Mat4) *InstancedCollider {
	return &InstancedCollider{
		Base:       base,
		Transforms: transforms,
	}
}

// MarkDirty invalidates cached local bounds and the instance-level BVH after
// Transforms, Visible, or Base are modified in place. Call the owning node's
// MarkDirty too so the scene BVH refreshes.
func (c *InstancedCollider) MarkDirty() {
	if c == nil {
		return
	}
	c.mu.Lock()
	c.dirty++
	c.boundsOK = false
	c.bvh = nil
	c.mu.Unlock()
}

// SetTransforms replaces c.Transforms and invalidates cached bounds and BVH.
func (c *InstancedCollider) SetTransforms(transforms []math3d.Mat4) {
	if c == nil {
		return
	}
	c.mu.Lock()
	c.Transforms = transforms
	c.dirty++
	c.boundsOK = false
	c.bvh = nil
	c.mu.Unlock()
}

// SetVisible replaces c.Visible and invalidates cached bounds and BVH.
func (c *InstancedCollider) SetVisible(visible []bool) {
	if c == nil {
		return
	}
	c.mu.Lock()
	c.Visible = visible
	c.dirty++
	c.boundsOK = false
	c.bvh = nil
	c.mu.Unlock()
}

func (c *InstancedCollider) instanceVisible(vis []bool, i int) bool {
	return i >= len(vis) || vis[i]
}

func isValidInstanceMat4(m math3d.Mat4) bool {
	if !mat4Finite(m) {
		return false
	}
	det := mat4Upper3Det(m)
	return det != 0 && !math.IsNaN(det) && !math.IsInf(det, 0)
}

func slicePtrMat4(s []math3d.Mat4) *math3d.Mat4 {
	if len(s) == 0 {
		return nil
	}
	return &s[0]
}

func slicePtrBool(s []bool) *bool {
	if len(s) == 0 {
		return nil
	}
	return &s[0]
}

func sameCollider(a, b Collider) bool {
	if a == nil || b == nil {
		return a == b
	}
	ta, tb := reflect.TypeOf(a), reflect.TypeOf(b)
	if ta != tb || !ta.Comparable() {
		return false
	}
	return a == b
}

func (c *InstancedCollider) snapshot() (base Collider, transforms []math3d.Mat4, vis []bool, bounds math3d.AABB, bvh *staticBVH) {
	c.mu.RLock()
	base = c.Base
	transforms = c.Transforms
	vis = c.Visible
	if base == nil || len(transforms) == 0 {
		c.mu.RUnlock()
		return nil, nil, nil, math3d.AABBEmpty(), nil
	}
	baseBox := base.LocalBounds()
	if baseBox.Empty() || !baseBox.IsFinite() {
		c.mu.RUnlock()
		return nil, nil, nil, math3d.AABBEmpty(), nil
	}
	tPtr, vPtr := slicePtrMat4(transforms), slicePtrBool(vis)
	if c.boundsOK && c.bvhGen == c.dirty && sameCollider(c.bvhBase, base) && c.bvhBaseBox == baseBox &&
		c.bvhTransLen == len(transforms) && c.bvhTransPtr == tPtr &&
		c.bvhVisLen == len(vis) && c.bvhVisPtr == vPtr {
		bounds = c.bounds
		bvh = c.bvh
		c.mu.RUnlock()
		return base, transforms, vis, bounds, bvh
	}
	c.mu.RUnlock()

	c.mu.Lock()
	defer c.mu.Unlock()
	base = c.Base
	transforms = c.Transforms
	vis = c.Visible
	if base == nil || len(transforms) == 0 {
		c.bounds = math3d.AABBEmpty()
		c.boundsOK = false
		c.bvh = nil
		return nil, nil, nil, math3d.AABBEmpty(), nil
	}
	baseBox = base.LocalBounds()
	if baseBox.Empty() || !baseBox.IsFinite() {
		c.bounds = math3d.AABBEmpty()
		c.boundsOK = false
		c.bvh = nil
		return nil, nil, nil, math3d.AABBEmpty(), nil
	}
	tPtr, vPtr = slicePtrMat4(transforms), slicePtrBool(vis)
	if c.boundsOK && c.bvhGen == c.dirty && sameCollider(c.bvhBase, base) && c.bvhBaseBox == baseBox &&
		c.bvhTransLen == len(transforms) && c.bvhTransPtr == tPtr &&
		c.bvhVisLen == len(vis) && c.bvhVisPtr == vPtr {
		return base, transforms, vis, c.bounds, c.bvh
	}

	worldCol, isWorldCol := base.(WorldBoundsCollider)
	totalBox := math3d.AABBEmpty()
	var prims []staticBVHPrim
	if len(transforms) >= pickBVHBuildMin {
		prims = make([]staticBVHPrim, 0, len(transforms))
	}
	for i, m := range transforms {
		if !c.instanceVisible(vis, i) || !isValidInstanceMat4(m) {
			continue
		}
		var ib math3d.AABB
		if isWorldCol {
			ib = worldCol.WorldBounds(m)
		} else {
			ib = baseBox.Transform(m)
		}
		if ib.Empty() || !ib.IsFinite() {
			continue
		}
		totalBox = totalBox.Union(ib)
		if prims != nil {
			prims = append(prims, staticBVHPrim{
				index:    int32(i),
				min:      ib.Min,
				max:      ib.Max,
				centroid: ib.Center(),
			})
		}
	}
	c.bounds = totalBox
	c.boundsOK = true
	if len(prims) > 0 {
		c.bvh = buildStaticBVH(prims)
	} else {
		c.bvh = nil
	}
	c.bvhBase = base
	c.bvhBaseBox = baseBox
	c.bvhTransPtr = tPtr
	c.bvhTransLen = len(transforms)
	c.bvhVisPtr = vPtr
	c.bvhVisLen = len(vis)
	c.bvhGen = c.dirty
	return base, transforms, vis, c.bounds, c.bvh
}

// LocalBounds returns the union of all visible, valid instance AABBs in node-local space.
func (c *InstancedCollider) LocalBounds() math3d.AABB {
	if c == nil {
		return math3d.AABBEmpty()
	}
	_, _, _, bounds, _ := c.snapshot()
	return bounds
}

// WorldBounds implements [WorldBoundsCollider] for InstancedCollider. When Base
// implements [WorldBoundsCollider], each instance's world bounds are evaluated
// directly with worldMat * Transforms[i] so world-space thresholds and scaled
// radii never shrink under node scaling.
func (c *InstancedCollider) WorldBounds(worldMat math3d.Mat4) math3d.AABB {
	if c == nil || !mat4Finite(worldMat) {
		return math3d.AABBEmpty()
	}
	base, transforms, vis, bounds, _ := c.snapshot()
	if base == nil || bounds.Empty() {
		return math3d.AABBEmpty()
	}
	wc, ok := base.(WorldBoundsCollider)
	if !ok {
		return bounds.Transform(worldMat)
	}
	out := math3d.AABBEmpty()
	for i, m := range transforms {
		if !c.instanceVisible(vis, i) || !isValidInstanceMat4(m) {
			continue
		}
		instWorld := worldMat.Mul(m)
		if !isValidInstanceMat4(instWorld) {
			continue
		}
		if ib := wc.WorldBounds(instWorld); !ib.Empty() && ib.IsFinite() {
			out = out.Union(ib)
		}
	}
	return out
}

// IntersectRay implements [Collider] for InstancedCollider.
func (c *InstancedCollider) IntersectRay(worldRay math3d.Ray, worldMat math3d.Mat4) (float32, math3d.Vec3, int, bool) {
	ch, hit := c.IntersectRayDetail(worldRay, worldMat)
	if !hit {
		return 0, math3d.Vec3{}, -1, false
	}
	return ch.T, ch.Normal, ch.TriangleIndex, true
}

// IntersectRayDetail tests worldRay against every visible, invertible instance
// using the lazy instance BVH and returns the closest hit with InstanceID set.
func (c *InstancedCollider) IntersectRayDetail(worldRay math3d.Ray, worldMat math3d.Mat4) (ColliderHit, bool) {
	if c == nil || !rayFinite(worldRay) || !mat4Finite(worldMat) {
		return ColliderHit{}, false
	}
	base, transforms, vis, bounds, bvh := c.snapshot()
	if base == nil || bounds.Empty() {
		return ColliderHit{}, false
	}
	invWorld, ok := worldMat.Inverse()
	if !ok || !mat4Finite(invWorld) {
		return ColliderHit{}, false
	}
	localRay := math3d.Ray{
		Origin: invWorld.TransformPoint(worldRay.Origin),
		Dir:    invWorld.TransformDir(worldRay.Dir),
	}
	if !rayFinite(localRay) {
		return ColliderHit{}, false
	}

	detailed, hasDetail := base.(DetailedCollider)
	baseBox := base.LocalBounds()
	bestT := float32(math.Inf(1))
	var best ColliderHit
	found := false

	testInstance := func(idx int, curBestT float32) float32 {
		if !c.instanceVisible(vis, idx) {
			return curBestT
		}
		m := transforms[idx]
		if !isValidInstanceMat4(m) {
			return curBestT
		}
		instWorld := worldMat.Mul(m)
		if !isValidInstanceMat4(instWorld) {
			return curBestT
		}
		var ch ColliderHit
		var hit bool
		if hasDetail {
			ch, hit = detailed.IntersectRayDetail(worldRay, instWorld)
		} else {
			t, n, triIdx, okHit := base.IntersectRay(worldRay, instWorld)
			if okHit {
				ch = ColliderHit{
					T:             t,
					Normal:        n,
					TriangleIndex: triIdx,
					ElementIndex:  triIdx,
					InstanceID:    -1,
				}
				hit = true
			}
		}
		if hit && ch.T >= 0 && ch.T < curBestT {
			ch.InstanceID = idx
			best = ch
			bestT = ch.T
			found = true
			return ch.T
		}
		return curBestT
	}

	if worldCol, isWorldCol := base.(WorldBoundsCollider); isWorldCol {
		// World-space threshold / radius colliders depend on the composed worldMat*m;
		// test each visible instance's exact world AABB directly to avoid false misses.
		for i, m := range transforms {
			if !c.instanceVisible(vis, i) || !isValidInstanceMat4(m) {
				continue
			}
			instWorld := worldMat.Mul(m)
			if !isValidInstanceMat4(instWorld) {
				continue
			}
			wb := worldCol.WorldBounds(instWorld)
			if _, okHit := rayAABBSlab(worldRay.Origin, worldRay.Dir, wb.Min, wb.Max, bestT); !okHit {
				continue
			}
			bestT = testInstance(i, bestT)
		}
	} else if bvh != nil {
		bvh.traverseRay(localRay.Origin, localRay.Dir, bestT, func(indices []int32, curBestT float32) float32 {
			for _, idx := range indices {
				curBestT = testInstance(int(idx), curBestT)
			}
			return curBestT
		})
	} else {
		for i := range transforms {
			if !c.instanceVisible(vis, i) || !isValidInstanceMat4(transforms[i]) {
				continue
			}
			ib := baseBox.Transform(transforms[i])
			if _, okHit := rayAABBSlab(localRay.Origin, localRay.Dir, ib.Min, ib.Max, bestT); !okHit {
				continue
			}
			bestT = testInstance(i, bestT)
		}
	}
	if !found {
		return ColliderHit{}, false
	}
	return best, true
}

// LineTopology selects how [LineCollider.Points] connect into line segments.
type LineTopology uint8

const (
	// LineList pairs consecutive vertices (Points[2*i], Points[2*i+1]) as independent segments.
	LineList LineTopology = iota
	// LineStrip connects consecutive vertices (Points[i], Points[i+1]) into an open polyline.
	LineStrip
	// LineLoop connects consecutive vertices as a closed polyline, adding (Points[n-1], Points[0]).
	LineLoop
)

const defaultPickThreshold float32 = 0.05

// LineCollider performs ray-segment intersection against 3D line segments or
// polylines within a configurable world-space Threshold and/or ray-distance
// AngularThreshold, accelerated by a lazy local segment BVH.
//
// On a hit, [RayHit.TriangleIndex] and [RayHit.ElementIndex] hold the 0-based
// segment index, [RayHit.Barycentric].X holds the parametric position t_seg in
// [0, 1] along the hit segment, [RayHit.HasBarycentric] is true, and
// [RayHit.InstanceID] is -1.
type LineCollider struct {
	Points           []math3d.Vec3
	Topology         LineTopology
	Threshold        float32 // World-space distance tolerance (defaults to 0.05 when Threshold <= 0 and AngularThreshold <= 0)
	AngularThreshold float32 // Optional ray-distance-proportional tolerance (see [PixelAngularThreshold])
	BoundsPadding    float32 // Optional extra local-bounds padding for scene broad-phase when using AngularThreshold

	mu        sync.RWMutex
	rawBounds math3d.AABB
	bounds    math3d.AABB
	boundsOK  bool
	bvh       *staticBVH
	bvhPtr    *math3d.Vec3
	bvhLen    int
	bvhTopo   LineTopology
	bvhTh     float32
	bvhAng    float32
	bvhPad    float32
	bvhGen    uint64
	dirty     uint64
}

// NewLineCollider creates a [LineCollider] with the given points, topology, and
// world-space distance threshold.
func NewLineCollider(points []math3d.Vec3, topology LineTopology, threshold float32) *LineCollider {
	return &LineCollider{
		Points:    points,
		Topology:  topology,
		Threshold: threshold,
	}
}

// MarkDirty invalidates cached bounds and the local segment BVH after Points
// were edited in place.
func (c *LineCollider) MarkDirty() {
	if c == nil {
		return
	}
	c.mu.Lock()
	c.dirty++
	c.boundsOK = false
	c.bvh = nil
	c.mu.Unlock()
}

func (c *LineCollider) effectiveThresholds() (worldTh, angTh float32) {
	if finite32Pick(c.Threshold) && c.Threshold > 0 {
		worldTh = c.Threshold
	}
	if finite32Pick(c.AngularThreshold) && c.AngularThreshold > 0 {
		angTh = c.AngularThreshold
	}
	if worldTh == 0 && angTh == 0 {
		worldTh = defaultPickThreshold
	}
	return worldTh, angTh
}

func lineSegmentCount(n int, topo LineTopology) int {
	switch topo {
	case LineStrip:
		if n < 2 {
			return 0
		}
		return n - 1
	case LineLoop:
		if n < 2 {
			return 0
		}
		if n == 2 {
			return 1
		}
		return n
	default:
		return n / 2
	}
}

func lineSegmentEndpoints(pts []math3d.Vec3, topo LineTopology, segIdx int) (math3d.Vec3, math3d.Vec3) {
	switch topo {
	case LineStrip:
		return pts[segIdx], pts[segIdx+1]
	case LineLoop:
		if segIdx+1 < len(pts) {
			return pts[segIdx], pts[segIdx+1]
		}
		return pts[len(pts)-1], pts[0]
	default:
		return pts[segIdx*2], pts[segIdx*2+1]
	}
}

func slicePtrVec3(s []math3d.Vec3) *math3d.Vec3 {
	if len(s) == 0 {
		return nil
	}
	return &s[0]
}

func slicePtrFloat32(s []float32) *float32 {
	if len(s) == 0 {
		return nil
	}
	return &s[0]
}

func (c *LineCollider) snapshot() (pts []math3d.Vec3, topo LineTopology, worldTh, angTh, pad float32, rawBounds, bounds math3d.AABB, bvh *staticBVH) {
	c.mu.RLock()
	pts = c.Points
	topo = c.Topology
	worldTh, angTh = c.effectiveThresholds()
	pad = c.BoundsPadding
	if !finite32Pick(pad) || pad < 0 {
		pad = 0
	}
	pPtr := slicePtrVec3(pts)
	if c.boundsOK && c.bvhGen == c.dirty && c.bvhLen == len(pts) && c.bvhPtr == pPtr &&
		c.bvhTopo == topo && c.bvhTh == worldTh && c.bvhAng == angTh && c.bvhPad == pad {
		rawBounds = c.rawBounds
		bounds = c.bounds
		bvh = c.bvh
		c.mu.RUnlock()
		return pts, topo, worldTh, angTh, pad, rawBounds, bounds, bvh
	}
	c.mu.RUnlock()

	c.mu.Lock()
	defer c.mu.Unlock()
	pts = c.Points
	topo = c.Topology
	worldTh, angTh = c.effectiveThresholds()
	pad = c.BoundsPadding
	if !finite32Pick(pad) || pad < 0 {
		pad = 0
	}
	pPtr = slicePtrVec3(pts)
	if c.boundsOK && c.bvhGen == c.dirty && c.bvhLen == len(pts) && c.bvhPtr == pPtr &&
		c.bvhTopo == topo && c.bvhTh == worldTh && c.bvhAng == angTh && c.bvhPad == pad {
		return pts, topo, worldTh, angTh, pad, c.rawBounds, c.bounds, c.bvh
	}

	segCount := lineSegmentCount(len(pts), topo)
	if segCount == 0 {
		c.rawBounds = math3d.AABBEmpty()
		c.bounds = math3d.AABBEmpty()
		c.boundsOK = true
		c.bvh = nil
		c.bvhPtr = pPtr
		c.bvhLen = len(pts)
		c.bvhTopo = topo
		c.bvhTh = worldTh
		c.bvhAng = angTh
		c.bvhPad = pad
		c.bvhGen = c.dirty
		return pts, topo, worldTh, angTh, pad, c.rawBounds, c.bounds, nil
	}

	raw := math3d.AABBEmpty()
	var prims []staticBVHPrim
	if segCount >= pickBVHBuildMin {
		prims = make([]staticBVHPrim, 0, segCount)
	}
	for si := range segCount {
		p0, p1 := lineSegmentEndpoints(pts, topo, si)
		if !p0.IsFinite() || !p1.IsFinite() {
			continue
		}
		minV := p0.Min(p1)
		maxV := p0.Max(p1)
		raw = raw.ExpandPoint(minV).ExpandPoint(maxV)
		if prims != nil {
			prims = append(prims, staticBVHPrim{
				index:    int32(si),
				min:      minV,
				max:      maxV,
				centroid: minV.Add(maxV).Scale(0.5),
			})
		}
	}
	tight := expandPickBounds(raw, worldTh, angTh, pad)

	c.rawBounds = raw
	c.bounds = tight
	c.boundsOK = true
	if len(prims) > 0 {
		c.bvh = buildStaticBVH(prims)
	} else {
		c.bvh = nil
	}
	c.bvhPtr = pPtr
	c.bvhLen = len(pts)
	c.bvhTopo = topo
	c.bvhTh = worldTh
	c.bvhAng = angTh
	c.bvhPad = pad
	c.bvhGen = c.dirty
	return pts, topo, worldTh, angTh, pad, c.rawBounds, c.bounds, c.bvh
}

func expandPickBounds(box math3d.AABB, worldTh, angTh, pad float32) math3d.AABB {
	if box.Empty() {
		return box
	}
	expand := worldTh
	if pad > expand {
		expand = pad
	}
	if angTh > 0 {
		diag := box.Size().Len()
		angPad := worldTh + angTh*max(float32(10), diag)
		if angPad > expand {
			expand = angPad
		}
	}
	if expand > 0 {
		ext := math3d.Vec3{X: expand, Y: expand, Z: expand}
		return math3d.AABB{Min: box.Min.Sub(ext), Max: box.Max.Add(ext)}
	}
	return box
}

// LocalBounds returns the local-space AABB enclosing all finite segments
// expanded by the picking tolerance.
func (c *LineCollider) LocalBounds() math3d.AABB {
	if c == nil {
		return math3d.AABBEmpty()
	}
	_, _, _, _, _, _, bounds, _ := c.snapshot()
	return bounds
}

// WorldBounds implements [WorldBoundsCollider] by transforming the tight local
// segment AABB by worldMat and then expanding in world space by Threshold (and
// angular/padding margin), so world-space thresholds never shrink under Scale < 1.
func (c *LineCollider) WorldBounds(worldMat math3d.Mat4) math3d.AABB {
	if c == nil || !mat4Finite(worldMat) {
		return math3d.AABBEmpty()
	}
	_, _, worldTh, angTh, pad, rawBounds, _, _ := c.snapshot()
	if rawBounds.Empty() {
		return math3d.AABBEmpty()
	}
	return expandPickBounds(rawBounds.Transform(worldMat), worldTh, angTh, pad)
}

// IntersectRay implements [Collider] for LineCollider.
func (c *LineCollider) IntersectRay(worldRay math3d.Ray, worldMat math3d.Mat4) (float32, math3d.Vec3, int, bool) {
	ch, hit := c.IntersectRayDetail(worldRay, worldMat)
	if !hit {
		return 0, math3d.Vec3{}, -1, false
	}
	return ch.T, ch.Normal, ch.TriangleIndex, true
}

// IntersectRayDetail finds the closest segment in c within the configured world
// and/or angular threshold along worldRay.
func (c *LineCollider) IntersectRayDetail(worldRay math3d.Ray, worldMat math3d.Mat4) (ColliderHit, bool) {
	if c == nil || !rayFinite(worldRay) || !mat4Finite(worldMat) {
		return ColliderHit{}, false
	}
	rayDirLenSq := worldRay.Dir.LenSq()
	if !(rayDirLenSq > 0) {
		return ColliderHit{}, false
	}
	rayDirLen := float32(math.Sqrt(float64(rayDirLenSq)))

	pts, topo, worldTh, angTh, _, rawBounds, _, bvh := c.snapshot()
	segCount := lineSegmentCount(len(pts), topo)
	if segCount == 0 || rawBounds.Empty() {
		return ColliderHit{}, false
	}

	bestT := float32(math.Inf(1))
	bestDistSq := float32(math.Inf(1))
	bestSeg := -1
	var bestTSeg float32
	var bestNormal math3d.Vec3

	testSeg := func(si int, curBestT float32) float32 {
		p0, p1 := lineSegmentEndpoints(pts, topo, si)
		if !p0.IsFinite() || !p1.IsFinite() {
			return curBestT
		}
		w0 := worldMat.TransformPoint(p0)
		w1 := worldMat.TransformPoint(p1)
		if !w0.IsFinite() || !w1.IsFinite() {
			return curBestT
		}
		distSq, ptRay, ptSeg := worldRay.DistanceSqToSegment(w0, w1)
		t := ptRay.Sub(worldRay.Origin).Dot(worldRay.Dir) / rayDirLenSq
		if t < 0 {
			t = 0
		}
		tol := worldTh + angTh*(t*rayDirLen)
		if !(distSq <= tol*tol) {
			return curBestT
		}
		// Prefer smaller t; break near-ties by smaller distance to the ray.
		const tieEps = 1e-5
		if t < curBestT-tieEps || (abs32Pick(t-curBestT) <= tieEps && distSq < bestDistSq) {
			seg := w1.Sub(w0)
			segLenSq := seg.LenSq()
			var tSeg float32
			if segLenSq > 1e-12 {
				tSeg = ptSeg.Sub(w0).Dot(seg) / segLenSq
				if tSeg < 0 {
					tSeg = 0
				} else if tSeg > 1 {
					tSeg = 1
				}
			}
			n := ptRay.Sub(ptSeg)
			if n.LenSq() > 1e-12 {
				n = n.Norm()
			} else {
				n = worldRay.Dir.Neg().Norm()
			}
			bestT = t
			bestDistSq = distSq
			bestSeg = si
			bestTSeg = tSeg
			bestNormal = n
			return t
		}
		return curBestT
	}

	if bvh != nil {
		if invWorld, ok := worldMat.Inverse(); ok && mat4Finite(invWorld) {
			localRay := math3d.Ray{
				Origin: invWorld.TransformPoint(worldRay.Origin),
				Dir:    invWorld.TransformDir(worldRay.Dir),
			}
			if rayFinite(localRay) {
				invNorm := mat4Upper3Frobenius(invWorld)
				r0 := invNorm * worldTh
				k := invNorm * angTh * rayDirLen
				proj := makeWorldRayProj(worldMat, worldRay, rayDirLenSq)
				bvh.traverseRayExpanded(localRay.Origin, localRay.Dir, r0, k, proj, bestT, 1e-5, func(indices []int32, curBestT float32) float32 {
					for _, si := range indices {
						curBestT = testSeg(int(si), curBestT)
					}
					return curBestT
				})
				goto done
			}
		}
	}

	for si := range segCount {
		bestT = testSeg(si, bestT)
	}

done:
	if bestSeg < 0 {
		return ColliderHit{}, false
	}
	return ColliderHit{
		T:              bestT,
		Normal:         bestNormal,
		TriangleIndex:  bestSeg,
		ElementIndex:   bestSeg,
		InstanceID:     -1,
		Barycentric:    math3d.Vec2{X: bestTSeg, Y: 0},
		HasBarycentric: true,
	}, true
}

// PointCloudCollider performs ray-point intersection against a 3D point cloud
// within a configurable world-space Threshold, optional per-point Radii, and/or
// ray-distance AngularThreshold, accelerated by a lazy point BVH.
//
// On a hit, [RayHit.ElementIndex] holds the 0-based index into Points,
// [RayHit.TriangleIndex] is -1, and [RayHit.InstanceID] is -1 (unless wrapped
// inside an [InstancedCollider]).
type PointCloudCollider struct {
	Points           []math3d.Vec3
	Radii            []float32 // Optional per-point local-space radii (added to Threshold)
	Threshold        float32   // World-space pick radius (defaults to 0.05 when Threshold <= 0, AngularThreshold <= 0, and len(Radii) == 0)
	AngularThreshold float32   // Optional ray-distance-proportional tolerance (see [PixelAngularThreshold])
	BoundsPadding    float32   // Optional extra local-bounds padding for scene broad-phase when using AngularThreshold

	mu         sync.RWMutex
	rawBounds  math3d.AABB
	bounds     math3d.AABB
	boundsOK   bool
	bvh        *staticBVH
	bvhPtr     *math3d.Vec3
	bvhLen     int
	bvhRadPtr  *float32
	bvhRadLen  int
	bvhMaxRad  float32
	bvhTh      float32
	bvhAng     float32
	bvhPad     float32
	bvhGen     uint64
	dirty      uint64
}

// NewPointCloudCollider creates a [PointCloudCollider] with the given points
// and world-space pick radius threshold.
func NewPointCloudCollider(points []math3d.Vec3, threshold float32) *PointCloudCollider {
	return &PointCloudCollider{
		Points:    points,
		Threshold: threshold,
	}
}

// MarkDirty invalidates cached bounds and the local point BVH after Points or
// Radii were edited in place.
func (c *PointCloudCollider) MarkDirty() {
	if c == nil {
		return
	}
	c.mu.Lock()
	c.dirty++
	c.boundsOK = false
	c.bvh = nil
	c.mu.Unlock()
}

func (c *PointCloudCollider) effectiveThresholds(radii []float32) (worldTh, angTh float32) {
	if finite32Pick(c.Threshold) && c.Threshold > 0 {
		worldTh = c.Threshold
	}
	if finite32Pick(c.AngularThreshold) && c.AngularThreshold > 0 {
		angTh = c.AngularThreshold
	}
	if worldTh == 0 && angTh == 0 && len(radii) == 0 {
		worldTh = defaultPickThreshold
	}
	return worldTh, angTh
}

func (c *PointCloudCollider) snapshot() (pts []math3d.Vec3, radii []float32, maxRad, worldTh, angTh, pad float32, rawBounds, bounds math3d.AABB, bvh *staticBVH) {
	c.mu.RLock()
	pts = c.Points
	radii = c.Radii
	worldTh, angTh = c.effectiveThresholds(radii)
	pad = c.BoundsPadding
	if !finite32Pick(pad) || pad < 0 {
		pad = 0
	}
	pPtr, rPtr := slicePtrVec3(pts), slicePtrFloat32(radii)
	if c.boundsOK && c.bvhGen == c.dirty && c.bvhLen == len(pts) && c.bvhPtr == pPtr &&
		c.bvhRadLen == len(radii) && c.bvhRadPtr == rPtr &&
		c.bvhTh == worldTh && c.bvhAng == angTh && c.bvhPad == pad {
		maxRad = c.bvhMaxRad
		rawBounds = c.rawBounds
		bounds = c.bounds
		bvh = c.bvh
		c.mu.RUnlock()
		return pts, radii, maxRad, worldTh, angTh, pad, rawBounds, bounds, bvh
	}
	c.mu.RUnlock()

	c.mu.Lock()
	defer c.mu.Unlock()
	pts = c.Points
	radii = c.Radii
	worldTh, angTh = c.effectiveThresholds(radii)
	pad = c.BoundsPadding
	if !finite32Pick(pad) || pad < 0 {
		pad = 0
	}
	pPtr, rPtr = slicePtrVec3(pts), slicePtrFloat32(radii)
	if c.boundsOK && c.bvhGen == c.dirty && c.bvhLen == len(pts) && c.bvhPtr == pPtr &&
		c.bvhRadLen == len(radii) && c.bvhRadPtr == rPtr &&
		c.bvhTh == worldTh && c.bvhAng == angTh && c.bvhPad == pad {
		return pts, radii, c.bvhMaxRad, worldTh, angTh, pad, c.rawBounds, c.bounds, c.bvh
	}

	if len(pts) == 0 {
		c.rawBounds = math3d.AABBEmpty()
		c.bounds = math3d.AABBEmpty()
		c.boundsOK = true
		c.bvh = nil
		c.bvhPtr = pPtr
		c.bvhLen = 0
		c.bvhRadPtr = rPtr
		c.bvhRadLen = len(radii)
		c.bvhMaxRad = 0
		c.bvhTh = worldTh
		c.bvhAng = angTh
		c.bvhPad = pad
		c.bvhGen = c.dirty
		return pts, radii, 0, worldTh, angTh, pad, c.rawBounds, c.bounds, nil
	}

	raw := math3d.AABBEmpty()
	tight := math3d.AABBEmpty()
	var prims []staticBVHPrim
	if len(pts) >= pickBVHBuildMin {
		prims = make([]staticBVHPrim, 0, len(pts))
	}
	maxRad = 0
	for i, p := range pts {
		if !p.IsFinite() {
			continue
		}
		raw = raw.ExpandPoint(p)
		var pr float32
		if i < len(radii) && finite32Pick(radii[i]) && radii[i] > 0 {
			pr = radii[i]
			if pr > maxRad {
				maxRad = pr
			}
		}
		ext := math3d.Vec3{X: pr, Y: pr, Z: pr}
		minV := p.Sub(ext)
		maxV := p.Add(ext)
		tight = tight.ExpandPoint(minV).ExpandPoint(maxV)
		if prims != nil {
			prims = append(prims, staticBVHPrim{
				index:    int32(i),
				min:      minV,
				max:      maxV,
				centroid: p,
			})
		}
	}
	tight = expandPickBounds(tight, worldTh, angTh, pad)

	c.rawBounds = raw
	c.bounds = tight
	c.boundsOK = true
	if len(prims) > 0 {
		c.bvh = buildStaticBVH(prims)
	} else {
		c.bvh = nil
	}
	c.bvhPtr = pPtr
	c.bvhLen = len(pts)
	c.bvhRadPtr = rPtr
	c.bvhRadLen = len(radii)
	c.bvhMaxRad = maxRad
	c.bvhTh = worldTh
	c.bvhAng = angTh
	c.bvhPad = pad
	c.bvhGen = c.dirty
	return pts, radii, maxRad, worldTh, angTh, pad, c.rawBounds, c.bounds, c.bvh
}

// LocalBounds returns the local-space AABB enclosing all finite points expanded
// by per-point Radii and picking tolerance.
func (c *PointCloudCollider) LocalBounds() math3d.AABB {
	if c == nil {
		return math3d.AABBEmpty()
	}
	_, _, _, _, _, _, _, bounds, _ := c.snapshot()
	return bounds
}

// WorldBounds implements [WorldBoundsCollider] by transforming the tight local
// point AABB by worldMat and expanding isotropically in world space by
// Threshold + maxRadius*maxWorldScale (plus angular/padding margin), so broad-phase
// bounds always match narrow-phase hits under non-uniform or sub-unit scale.
func (c *PointCloudCollider) WorldBounds(worldMat math3d.Mat4) math3d.AABB {
	if c == nil || !mat4Finite(worldMat) {
		return math3d.AABBEmpty()
	}
	_, _, maxRad, worldTh, angTh, pad, rawBounds, _, _ := c.snapshot()
	if rawBounds.Empty() {
		return math3d.AABBEmpty()
	}
	worldR := worldTh + maxRad*mat4Upper3MaxColLen(worldMat)
	return expandPickBounds(rawBounds.Transform(worldMat), worldR, angTh, pad)
}

// IntersectRay implements [Collider] for PointCloudCollider.
func (c *PointCloudCollider) IntersectRay(worldRay math3d.Ray, worldMat math3d.Mat4) (float32, math3d.Vec3, int, bool) {
	ch, hit := c.IntersectRayDetail(worldRay, worldMat)
	if !hit {
		return 0, math3d.Vec3{}, -1, false
	}
	return ch.T, ch.Normal, ch.TriangleIndex, true
}

// IntersectRayDetail finds the closest point in c within the configured world
// threshold, per-point radius, and/or angular ray-distance threshold.
func (c *PointCloudCollider) IntersectRayDetail(worldRay math3d.Ray, worldMat math3d.Mat4) (ColliderHit, bool) {
	if c == nil || !rayFinite(worldRay) || !mat4Finite(worldMat) {
		return ColliderHit{}, false
	}
	rayDirLenSq := worldRay.Dir.LenSq()
	if !(rayDirLenSq > 0) {
		return ColliderHit{}, false
	}
	rayDirLen := float32(math.Sqrt(float64(rayDirLenSq)))

	pts, radii, maxRad, worldTh, angTh, _, rawBounds, _, bvh := c.snapshot()
	if len(pts) == 0 || rawBounds.Empty() {
		return ColliderHit{}, false
	}
	maxWorldScale := mat4Upper3MaxColLen(worldMat)

	bestT := float32(math.Inf(1))
	bestDistSq := float32(math.Inf(1))
	bestIdx := -1
	var bestNormal math3d.Vec3

	testPoint := func(i int, curBestT float32) float32 {
		p := pts[i]
		if !p.IsFinite() {
			return curBestT
		}
		wp := worldMat.TransformPoint(p)
		if !wp.IsFinite() {
			return curBestT
		}
		t := wp.Sub(worldRay.Origin).Dot(worldRay.Dir) / rayDirLenSq
		if t < 0 {
			t = 0
		}
		pr := worldRay.At(t)
		distSq := pr.DistSq(wp)

		var ptRad float32
		if i < len(radii) && finite32Pick(radii[i]) && radii[i] > 0 {
			ptRad = radii[i] * maxWorldScale
		}
		tol := worldTh + ptRad + angTh*(t*rayDirLen)
		if !(tol > 0) || !(distSq <= tol*tol) {
			return curBestT
		}
		const tieEps = 1e-5
		if t < curBestT-tieEps || (abs32Pick(t-curBestT) <= tieEps && distSq < bestDistSq) {
			n := pr.Sub(wp)
			if n.LenSq() > 1e-12 {
				n = n.Norm()
			} else {
				n = worldRay.Dir.Neg().Norm()
			}
			bestT = t
			bestDistSq = distSq
			bestIdx = i
			bestNormal = n
			return t
		}
		return curBestT
	}

	if bvh != nil {
		if invWorld, ok := worldMat.Inverse(); ok && mat4Finite(invWorld) {
			localRay := math3d.Ray{
				Origin: invWorld.TransformPoint(worldRay.Origin),
				Dir:    invWorld.TransformDir(worldRay.Dir),
			}
			if rayFinite(localRay) {
				invNorm := mat4Upper3Frobenius(invWorld)
				r0 := invNorm * worldTh
				if maxRad > 0 {
					extra := invNorm*maxWorldScale - 1
					if extra > 0 {
						r0 += extra * maxRad
					}
				}
				k := invNorm * angTh * rayDirLen
				proj := makeWorldRayProj(worldMat, worldRay, rayDirLenSq)
				bvh.traverseRayExpanded(localRay.Origin, localRay.Dir, r0, k, proj, bestT, 1e-5, func(indices []int32, curBestT float32) float32 {
					for _, idx := range indices {
						curBestT = testPoint(int(idx), curBestT)
					}
					return curBestT
				})
				goto done
			}
		}
	}

	for i := range pts {
		bestT = testPoint(i, bestT)
	}

done:
	if bestIdx < 0 {
		return ColliderHit{}, false
	}
	return ColliderHit{
		T:             bestT,
		Normal:        bestNormal,
		TriangleIndex: -1,
		ElementIndex:  bestIdx,
		InstanceID:    -1,
	}, true
}

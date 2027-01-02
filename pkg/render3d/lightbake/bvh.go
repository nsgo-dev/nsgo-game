package lightbake

import (
	"fmt"
	"math"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scenemodel"
)

// Ray is a world-space ray used by the lightmap path tracer.
type Ray struct {
	Origin math3d.Vec3
	Dir    math3d.Vec3
	// start is the distance at which a ray that leaves a surface starts to look, 0 for one from the camera or a light (see closeBias).
	start float32
	// skipStrand is the strand, numbered from 1, that a ray leaving it passes through before distance skipDist (RenderCamera's hair mode only; see hairVertex.ray).
	skipStrand int32
	skipDist   float32
	// cover decides which blended triangles the ray passes; its zero value leaves that to rayTriangleHash.
	cover coverKey
}

// Hit describes an intersection of a Ray with static geometry.
// In batched queries such as [BVH.TraceBatch], a miss is reported with TriIdx == -1.
type Hit struct {
	T          float32
	TriIdx     int
	U, V       float32 // barycentric coordinates (w = 1 - u - v)
	Pos        math3d.Vec3
	Normal     math3d.Vec3 // shading normal, oriented against incoming ray for double-sided hits
	FaceNormal math3d.Vec3
	UV0        math3d.Vec2
	MatIdx     int
	// bias is how far off the surface rays leave Pos (see rayBias).
	bias float32
	// curve is one more than the index in curveSet.pieces of the strand piece hit, 0 for a triangle. TriIdx and MatIdx are -1 on a curve and its normals are zero.
	curve int32
}

// bvhTriangle holds precomputed world-space geometry for fast ray-triangle intersection.
type bvhTriangle struct {
	v0, e1, e2  math3d.Vec3
	n0, n1, n2  math3d.Vec3
	uv0, uv1    math3d.Vec2
	uv2         math3d.Vec2
	faceNormal  math3d.Vec3
	centroid    math3d.Vec3
	bounds      math3d.AABB
	area        float32
	minDet      float32 // see leastDet
	matIdx      int
	doubleSided bool
	// unculled marks a double-sided triangle whose material was authored single-sided (see Material.unculled).
	unculled bool
	// cullCamera marks an unculled triangle whose back face camera rays pass through (see CameraRenderOptions.CullCamera).
	cullCamera bool
	// alphaTested marks a triangle whose material is alpha masked or blended, which rays pass through where BVH.alpha says so.
	alphaTested bool
	// effect marks a triangle whose material blends with a lighter, multiply or screen mode: like the rasterizer's blended parts it casts no shadow, RenderCamera composites it over what lies behind it, and bakes see through it.
	effect bool
	// noShadow marks a triangle Occluded passes through: an object hidden from shadow rays, as castShadow off does (RenderCamera only).
	noShadow bool
	// shadowOnly marks a triangle only Occluded sees: an object hidden from every other ray, as castShadow only does (RenderCamera only).
	shadowOnly bool
	// hidden is the kinds of rays that pass through the triangle (RenderCamera only); see setRays.
	hidden  scenemodel.RayKinds
	origIdx int
}

// curvature returns the root-mean-square principal curvature of the surface the triangle's unit vertex normals describe: the Frobenius norm over sqrt(2) of the linear map from position to normal change in the triangle's plane, about 1/R on a sphere of radius R, 0.707/R on a cylinder whatever its tessellation, and 0 for a flat-shaded triangle. It is the frontal-view value of the rasterizer's per-pixel length(fwidth(N)) / length(fwidth(P)), which the feature shader widens a solid subsurface's wrap by, and like it depends on no edge direction.
func (t *bvhTriangle) curvature() float32 {
	n0 := t.n0.Norm()
	d1, d2 := t.n1.Norm().Sub(n0), t.n2.Norm().Sub(n0)
	g11, g12, g22 := t.e1.Dot(t.e1), t.e1.Dot(t.e2), t.e2.Dot(t.e2)
	det := g11*g22 - g12*g12
	if !(det > 0) {
		return 0
	}
	// With E = [e1 e2], D = [d1 d2] and the map S = D (EᵀE)⁻¹ Eᵀ, |S|² = trace(DᵀD (EᵀE)⁻¹).
	f := (d1.Dot(d1)*g22 - 2*d1.Dot(d2)*g12 + d2.Dot(d2)*g11) / det
	return float32(math.Sqrt(float64(max(f, 0) / 2)))
}

type bvhNode struct {
	bounds    math3d.AABB
	leftFirst uint32
	triCount  uint32 // 0 = interior node (left = leftFirst, right = leftFirst + 1)
}

// BVH is a flat binned-SAH bounding volume hierarchy over static world-space triangles.
type BVH struct {
	tris     []bvhTriangle // original triangle order (kept for emissive table callers)
	leafTris []bvhTriangle // triangles reordered in leaf-contiguous order for cache-friendly traversal
	order    []int
	nodes    []bvhNode
	// alpha lets rays through alphaTested triangles; nil treats every triangle as opaque.
	alpha *alphaTester
	// seeThroughEffects makes Intersect skip effect triangles, as bakes do; Occluded always skips them.
	seeThroughEffects bool
	// shadowFlagged reports whether any triangle is noShadow, shadowOnly or hidden from some rays, where what Intersect and Occluded see differs beyond effect triangles.
	shadowFlagged bool
	// maps and triData are the per-material textures and per-triangle attributes the tracer reads beyond geometry (see surfaceMaps), kept here so a probe grid baked over this BVH reads them too; maps is nil when no material needs any.
	maps    []*cameraMaps
	triData cameraTriData
	// curves are the strands Intersect, intersectShadow and Occluded see beside the triangles; nil without any (RenderCamera's hair mode only).
	curves *curveSet
	// motion adds the meshes that move while RenderCamera's shutter is open, nil for a scene that stands still.
	motion *tracerMotion
}

// NewBVH builds a deterministic binned-SAH BVH over plain double-sided triangles
// without materials, alpha masks, or shadow flags.
//
// When indices is nil, positions are taken three at a time; otherwise indices
// holds vertex-index triples into positions. Empty inputs return an empty BVH
// whose queries report misses. Degenerate triangles are skipped while preserving
// each non-degenerate triangle's original input triangle index in [Hit.TriIdx].
func NewBVH(positions []math3d.Vec3, indices []uint32) (*BVH, error) {
	var triCount int
	if indices == nil {
		if len(positions)%3 != 0 {
			return nil, fmt.Errorf("lightbake: NewBVH unindexed positions length %d is not a multiple of 3", len(positions))
		}
		triCount = len(positions) / 3
	} else {
		if len(indices)%3 != 0 {
			return nil, fmt.Errorf("lightbake: NewBVH indices length %d is not a multiple of 3", len(indices))
		}
		triCount = len(indices) / 3
	}
	if triCount == 0 {
		return buildBVH(nil), nil
	}

	tris := make([]bvhTriangle, 0, triCount)
	posLen := uint64(len(positions))
	for t := range triCount {
		var i0, i1, i2 uint32
		if indices == nil {
			i0, i1, i2 = uint32(t*3), uint32(t*3+1), uint32(t*3+2)
		} else {
			i0, i1, i2 = indices[t*3], indices[t*3+1], indices[t*3+2]
			if uint64(i0) >= posLen || uint64(i1) >= posLen || uint64(i2) >= posLen {
				return nil, fmt.Errorf("lightbake: NewBVH triangle %d index (%d,%d,%d) out of range for %d positions", t, i0, i1, i2, len(positions))
			}
		}
		p0, p1, p2 := positions[i0], positions[i1], positions[i2]
		if !isFiniteVec3(p0) {
			return nil, fmt.Errorf("lightbake: NewBVH position %d is not finite", i0)
		}
		if !isFiniteVec3(p1) {
			return nil, fmt.Errorf("lightbake: NewBVH position %d is not finite", i1)
		}
		if !isFiniteVec3(p2) {
			return nil, fmt.Errorf("lightbake: NewBVH position %d is not finite", i2)
		}
		e1 := p1.Sub(p0)
		e2 := p2.Sub(p0)
		cross := e1.Cross(e2)
		area2 := cross.Len()
		if degenerate(e1, e2, area2) {
			continue
		}
		fn := cross.Scale(1 / area2)
		tris = append(tris, bvhTriangle{
			v0:          p0,
			e1:          e1,
			e2:          e2,
			n0:          fn,
			n1:          fn,
			n2:          fn,
			faceNormal:  fn,
			centroid:    p0.Scale(1.0 / 3.0).Add(p1.Scale(1.0 / 3.0)).Add(p2.Scale(1.0 / 3.0)),
			bounds:      math3d.AABBEmpty().ExpandPoint(p0).ExpandPoint(p1).ExpandPoint(p2),
			area:        0.5 * area2,
			minDet:      leastDet(e1, e2),
			doubleSided: true,
			origIdx:     t,
		})
	}
	return buildBVH(tris), nil
}

// leastDet returns the smallest determinant, twice the area of a triangle with edges e1 and e2 as a ray sees it, with which a ray meets the triangle: 1e-8 for edges over about 10 cm, and in proportion to them below, where 1e-8 can be more than the whole triangle.
func leastDet(e1, e2 math3d.Vec3) float32 { return min(1e-8, 1e-6*maxAbs(e1)*maxAbs(e2)) }

// degenerate reports whether a triangle with edges e1 and e2 and twice the area area2 is too thin or too large to trace.
func degenerate(e1, e2 math3d.Vec3, area2 float32) bool {
	return !(area2 > min(1e-10, 1e-6*maxAbs(e1)*maxAbs(e2))) || math.IsInf(float64(area2), 0)
}

func isFiniteVec3(v math3d.Vec3) bool {
	return isFinite32(v.X) && isFinite32(v.Y) && isFinite32(v.Z)
}

// buildBVH constructs a deterministic binned-SAH BVH over tris.
func buildBVH(tris []bvhTriangle) *BVH {
	b := newBVH(tris)
	b.build()
	return b
}

// newBVH returns a BVH that knows its triangles but cannot be traversed until build.
func newBVH(tris []bvhTriangle) *BVH {
	b := &BVH{tris: tris}
	for i := range tris {
		b.shadowFlagged = b.shadowFlagged || tris[i].noShadow || tris[i].shadowOnly || tris[i].hidden != 0
	}
	return b
}

func (b *BVH) build() {
	tris := b.tris
	if len(tris) == 0 {
		return
	}
	b.order = make([]int, len(tris))
	for i := range tris {
		b.order[i] = i
	}
	b.nodes = make([]bvhNode, 1, max(1, 2*len(tris)))
	b.nodes[0] = bvhNode{leftFirst: 0, triCount: uint32(len(tris))}
	b.updateBounds(0)
	b.subdivide(0, 0)
	// Pack leaf triangles contiguously in traversal order so Intersect/Occluded avoid indirect indexing.
	b.leafTris = make([]bvhTriangle, len(tris))
	for i, ti := range b.order {
		b.leafTris[i] = tris[ti]
	}
	b.order = nil
}

func (b *BVH) updateBounds(nodeIdx int) {
	n := &b.nodes[nodeIdx]
	box := math3d.AABBEmpty()
	end := n.leftFirst + n.triCount
	for i := n.leftFirst; i < end; i++ {
		box = box.Union(b.tris[b.order[i]].bounds)
	}
	n.bounds = box
}

const (
	bvhMaxLeafTris = 4
	bvhMaxDepth    = 32
	bvhNumBins     = 8
)

func (b *BVH) subdivide(nodeIdx, depth int) {
	n := b.nodes[nodeIdx]
	if n.triCount <= bvhMaxLeafTris || depth >= bvhMaxDepth {
		return
	}
	start := int(n.leftFirst)
	end := start + int(n.triCount)

	// Compute centroid bounds.
	cbox := math3d.AABBEmpty()
	for i := start; i < end; i++ {
		cbox = cbox.ExpandPoint(b.tris[b.order[i]].centroid)
	}
	ext := cbox.Size()
	parentArea := aabbSurfaceArea(n.bounds)
	bestCost := float32(n.triCount) * parentArea
	bestAxis := -1
	var bestSplit float32

	type bin struct {
		bounds math3d.AABB
		count  int
	}
	for axis := range 3 {
		axisLen := vec3Axis(ext, axis)
		if axisLen < 1e-6 {
			continue
		}
		cmin := vec3Axis(cbox.Min, axis)
		scale := float32(bvhNumBins) / axisLen
		var bins [bvhNumBins]bin
		for bi := range bins {
			bins[bi].bounds = math3d.AABBEmpty()
		}
		for i := start; i < end; i++ {
			t := &b.tris[b.order[i]]
			bi := int((vec3Axis(t.centroid, axis) - cmin) * scale)
			if bi < 0 {
				bi = 0
			}
			if bi >= bvhNumBins {
				bi = bvhNumBins - 1
			}
			bins[bi].count++
			bins[bi].bounds = bins[bi].bounds.Union(t.bounds)
		}
		var leftArea [bvhNumBins - 1]float32
		var leftCount [bvhNumBins - 1]int
		lbox := math3d.AABBEmpty()
		lcnt := 0
		for i := range bvhNumBins - 1 {
			lcnt += bins[i].count
			lbox = lbox.Union(bins[i].bounds)
			leftCount[i] = lcnt
			leftArea[i] = aabbSurfaceArea(lbox)
		}
		rbox := math3d.AABBEmpty()
		rcnt := 0
		for i := bvhNumBins - 1; i >= 1; i-- {
			rcnt += bins[i].count
			rbox = rbox.Union(bins[i].bounds)
			lc := leftCount[i-1]
			if lc == 0 || rcnt == 0 {
				continue
			}
			cost := parentArea*0.5 + float32(lc)*leftArea[i-1] + float32(rcnt)*aabbSurfaceArea(rbox)
			if cost < bestCost {
				bestCost = cost
				bestAxis = axis
				bestSplit = cmin + float32(i)*(axisLen/float32(bvhNumBins))
			}
		}
	}
	if bestAxis < 0 {
		// Fallback to longest centroid axis midpoint if leaf is still large.
		if n.triCount <= 8 {
			return
		}
		bestAxis = 0
		if ext.Y > ext.X {
			bestAxis = 1
		}
		if ext.Z > vec3Axis(ext, bestAxis) {
			bestAxis = 2
		}
		if vec3Axis(ext, bestAxis) < 1e-6 {
			return
		}
		bestSplit = vec3Axis(cbox.Min, bestAxis) + 0.5*vec3Axis(ext, bestAxis)
	}

	i, j := start, end-1
	for i <= j {
		if vec3Axis(b.tris[b.order[i]].centroid, bestAxis) < bestSplit {
			i++
		} else {
			b.order[i], b.order[j] = b.order[j], b.order[i]
			j--
		}
	}
	leftCount := i - start
	if leftCount == 0 || leftCount == int(n.triCount) {
		return
	}

	leftIdx := len(b.nodes)
	b.nodes = append(b.nodes,
		bvhNode{leftFirst: uint32(start), triCount: uint32(leftCount)},
		bvhNode{leftFirst: uint32(i), triCount: uint32(end - i)},
	)
	b.nodes[nodeIdx].leftFirst = uint32(leftIdx)
	b.nodes[nodeIdx].triCount = 0
	b.updateBounds(leftIdx)
	b.updateBounds(leftIdx + 1)
	b.subdivide(leftIdx, depth+1)
	b.subdivide(leftIdx+1, depth+1)
}

func aabbSurfaceArea(a math3d.AABB) float32 {
	if a.Empty() {
		return 0
	}
	s := a.Size()
	return 2 * (s.X*s.Y + s.Y*s.Z + s.Z*s.X)
}

func vec3Axis(v math3d.Vec3, axis int) float32 {
	switch axis {
	case 0:
		return v.X
	case 1:
		return v.Y
	default:
		return v.Z
	}
}

func invCoord(c float32) float32 {
	if c > -1e-12 && c < 1e-12 {
		if c < 0 {
			return -1e12
		}
		return 1e12
	}
	return 1 / c
}

func invRayDir(d math3d.Vec3) math3d.Vec3 {
	return math3d.Vec3{X: invCoord(d.X), Y: invCoord(d.Y), Z: invCoord(d.Z)}
}

func intersectAABB(box math3d.AABB, orig, invDir math3d.Vec3, tMin, tMax float32) (float32, bool) {
	tx1 := (box.Min.X - orig.X) * invDir.X
	tx2 := (box.Max.X - orig.X) * invDir.X
	tmin := max(tMin, min(tx1, tx2))
	tmax := min(tMax, max(tx1, tx2))

	ty1 := (box.Min.Y - orig.Y) * invDir.Y
	ty2 := (box.Max.Y - orig.Y) * invDir.Y
	tmin = max(tmin, min(ty1, ty2))
	tmax = min(tmax, max(ty1, ty2))

	tz1 := (box.Min.Z - orig.Z) * invDir.Z
	tz2 := (box.Max.Z - orig.Z) * invDir.Z
	tmin = max(tmin, min(tz1, tz2))
	tmax = min(tmax, max(tz1, tz2))

	return tmin, tmax >= tmin
}

func intersectTriangle(t *bvhTriangle, ray Ray, tMin, tMax float32) (dist, u, v float32, hit bool) {
	pvec := ray.Dir.Cross(t.e2)
	det := t.e1.Dot(pvec)
	if !isFinite32(det) {
		return 0, 0, 0, false
	}
	if !t.doubleSided {
		if !(det >= t.minDet) {
			return 0, 0, 0, false
		}
	} else if !(det >= t.minDet || det <= -t.minDet) {
		return 0, 0, 0, false
	}
	invDet := 1 / det
	tvec := ray.Origin.Sub(t.v0)
	u = tvec.Dot(pvec) * invDet
	if !(u >= 0 && u <= 1) {
		return 0, 0, 0, false
	}
	qvec := tvec.Cross(t.e1)
	v = ray.Dir.Dot(qvec) * invDet
	if !(v >= 0 && u+v <= 1) {
		return 0, 0, 0, false
	}
	dist = t.e2.Dot(qvec) * invDet
	if !(dist >= tMin && dist <= tMax) || !isFinite32(dist) {
		return 0, 0, 0, false
	}
	return dist, u, v, true
}

// Intersect finds the closest intersection of ray within [tMin, tMax], passing through shadow-only triangles.
func (b *BVH) Intersect(ray Ray, tMin, tMax float32) (Hit, bool) {
	hit, ok := b.intersect(ray, tMin, tMax, false)
	if b != nil && b.curves != nil {
		return b.curves.nearest(ray, tMin, tMax, 0, hit, ok)
	}
	return hit, ok
}

// intersectShadow finds the closest triangle within [tMin, tMax] that Occluded would see, so the emitters a sampled ray reaches are those light sampling finds unoccluded: it passes through effect and noShadow triangles and stops at shadowOnly ones.
func (b *BVH) intersectShadow(ray Ray, tMin, tMax float32) (Hit, bool) {
	hit, ok := b.intersect(ray, tMin, tMax, true)
	if b != nil && b.curves != nil {
		return b.curves.nearest(ray, tMin, tMax, scenemodel.RayShadow, hit, ok)
	}
	return hit, ok
}

func (b *BVH) intersect(ray Ray, tMin, tMax float32, shadowView bool) (Hit, bool) {
	if b != nil && b.motion != nil {
		view := viewCamera
		if shadowView {
			view = viewShadow
		}
		return b.motion.intersect(ray, tMin, tMax, view)
	}
	if b == nil || len(b.nodes) == 0 {
		return Hit{}, false
	}
	invDir := invRayDir(ray.Dir)
	if _, ok := intersectAABB(b.nodes[0].bounds, ray.Origin, invDir, tMin, tMax); !ok {
		return Hit{}, false
	}
	var stack [64]int
	sp := 1
	stack[0] = 0
	bestT := tMax
	bestTri := -1
	var bestU, bestV float32

	for sp > 0 {
		sp--
		n := &b.nodes[stack[sp]]
		if n.triCount > 0 {
			end := n.leftFirst + n.triCount
			for i := n.leftFirst; i < end; i++ {
				if d, u, v, ok := intersectTriangle(&b.leafTris[i], ray, tMin, bestT); ok {
					lt := &b.leafTris[i]
					if shadowView {
						if lt.effect || lt.noShadow {
							continue
						}
					} else if (lt.effect && b.seeThroughEffects) || lt.shadowOnly {
						continue
					}
					if b.leafTris[i].alphaTested && b.alpha != nil && b.alpha.passes(&b.leafTris[i], ray, u, v) {
						continue
					}
					bestT = d
					bestTri = int(i)
					bestU = u
					bestV = v
				}
			}
			continue
		}
		lIdx := int(n.leftFirst)
		rIdx := lIdx + 1
		tl, okL := intersectAABB(b.nodes[lIdx].bounds, ray.Origin, invDir, tMin, bestT)
		tr, okR := intersectAABB(b.nodes[rIdx].bounds, ray.Origin, invDir, tMin, bestT)
		if okL && okR {
			if tl < tr {
				stack[sp] = rIdx
				sp++
				stack[sp] = lIdx
				sp++
			} else {
				stack[sp] = lIdx
				sp++
				stack[sp] = rIdx
				sp++
			}
		} else if okL {
			stack[sp] = lIdx
			sp++
		} else if okR {
			stack[sp] = rIdx
			sp++
		}
	}
	if bestTri < 0 {
		return Hit{}, false
	}
	return b.leafTris[bestTri].surfaceHit(ray, bestT, bestU, bestV), true
}

// intersectTriangleDoubleSided intersects ray with t regardless of t.doubleSided and returns
// the Möller-Trumbore determinant det (det > 0 is a front-face hit, det < 0 is a back-face hit).
func intersectTriangleDoubleSided(t *bvhTriangle, ray Ray, tMin, tMax float32) (dist, u, v, det float32, hit bool) {
	pvec := ray.Dir.Cross(t.e2)
	det = t.e1.Dot(pvec)
	if !isFinite32(det) || !(det >= t.minDet || det <= -t.minDet) {
		return 0, 0, 0, 0, false
	}
	invDet := 1 / det
	tvec := ray.Origin.Sub(t.v0)
	u = tvec.Dot(pvec) * invDet
	if !(u >= 0 && u <= 1) {
		return 0, 0, 0, 0, false
	}
	qvec := tvec.Cross(t.e1)
	v = ray.Dir.Dot(qvec) * invDet
	if !(v >= 0 && u+v <= 1) {
		return 0, 0, 0, 0, false
	}
	dist = t.e2.Dot(qvec) * invDet
	if !(dist >= tMin && dist <= tMax) || !isFinite32(dist) {
		return 0, 0, 0, 0, false
	}
	return dist, u, v, det, true
}

// intersectMat finds the closest non-effect, non-shadowOnly triangle belonging to matIdx
// within [tMin, tMax], testing both faces regardless of tri.doubleSided, optionally skipping
// triangle origIdx == skipTriOrigIdx (pass -1 to skip none) and front-face hits within
// frontSkipEps. The returned Hit always carries the triangle's true outward Normal and
// FaceNormal (never flipped by surfaceHit), and backFace reports whether the ray hit from
// the inside (det < 0, ray.Dir . faceNormal > 0).
func (b *BVH) intersectMat(ray Ray, tMin, tMax float32, matIdx, skipTriOrigIdx int, frontSkipEps float32) (hit Hit, backFace, ok bool) {
	if b != nil && b.motion != nil {
		return b.motion.intersectMesh(ray, tMin, tMax, matIdx, skipTriOrigIdx, frontSkipEps)
	}
	if b == nil || len(b.nodes) == 0 {
		return Hit{}, false, false
	}
	invDir := invRayDir(ray.Dir)
	if _, hitBox := intersectAABB(b.nodes[0].bounds, ray.Origin, invDir, tMin, tMax); !hitBox {
		return Hit{}, false, false
	}
	var stack [64]int
	sp := 1
	stack[0] = 0
	bestT := tMax
	bestTri := -1
	var bestU, bestV float32
	bestBack := false

	for sp > 0 {
		sp--
		n := &b.nodes[stack[sp]]
		if n.triCount > 0 {
			end := n.leftFirst + n.triCount
			for i := n.leftFirst; i < end; i++ {
				lt := &b.leafTris[i]
				if lt.matIdx != matIdx || lt.origIdx == skipTriOrigIdx || lt.effect || lt.shadowOnly {
					continue
				}
				if d, u, v, det, hitTri := intersectTriangleDoubleSided(lt, ray, tMin, bestT); hitTri {
					if det > 0 && d <= frontSkipEps {
						continue
					}
					if lt.alphaTested && b.alpha != nil && b.alpha.passes(lt, ray, u, v) {
						continue
					}
					bestT = d
					bestTri = int(i)
					bestU = u
					bestV = v
					bestBack = det < 0
				}
			}
			continue
		}
		lIdx := int(n.leftFirst)
		rIdx := lIdx + 1
		tl, okL := intersectAABB(b.nodes[lIdx].bounds, ray.Origin, invDir, tMin, bestT)
		tr, okR := intersectAABB(b.nodes[rIdx].bounds, ray.Origin, invDir, tMin, bestT)
		if okL && okR {
			if tl < tr {
				stack[sp] = rIdx
				sp++
				stack[sp] = lIdx
				sp++
			} else {
				stack[sp] = lIdx
				sp++
				stack[sp] = rIdx
				sp++
			}
		} else if okL {
			stack[sp] = lIdx
			sp++
		} else if okR {
			stack[sp] = rIdx
			sp++
		}
	}
	if bestTri < 0 {
		return Hit{}, false, false
	}
	lt := &b.leafTris[bestTri]
	w := 1 - bestU - bestV
	n := lt.n0.Scale(w).Add(lt.n1.Scale(bestU)).Add(lt.n2.Scale(bestV))
	if nl := n.Len(); nl > 1e-8 {
		n = n.Scale(1 / nl)
	} else {
		n = lt.faceNormal
	}
	uv0 := math3d.Vec2{
		X: lt.uv0.X*w + lt.uv1.X*bestU + lt.uv2.X*bestV,
		Y: lt.uv0.Y*w + lt.uv1.Y*bestU + lt.uv2.Y*bestV,
	}
	return Hit{
		T:          bestT,
		TriIdx:     lt.origIdx,
		U:          bestU,
		V:          bestV,
		Pos:        ray.Origin.Add(ray.Dir.Scale(bestT)),
		Normal:     n,
		FaceNormal: lt.faceNormal,
		UV0:        uv0,
		MatIdx:     lt.matIdx,
		bias:       lt.rayBias(bestT),
	}, bestBack, true
}

func (t *bvhTriangle) surfaceHit(ray Ray, bestT, bestU, bestV float32) Hit {
	w := 1 - bestU - bestV
	n := t.n0.Scale(w).Add(t.n1.Scale(bestU)).Add(t.n2.Scale(bestV))
	if nl := n.Len(); nl > 1e-8 {
		n = n.Scale(1 / nl)
	} else {
		n = t.faceNormal
	}
	fn := t.faceNormal
	if t.doubleSided && fn.Dot(ray.Dir) > 0 {
		n = n.Scale(-1)
		fn = fn.Scale(-1)
	}
	uv0 := math3d.Vec2{
		X: t.uv0.X*w + t.uv1.X*bestU + t.uv2.X*bestV,
		Y: t.uv0.Y*w + t.uv1.Y*bestU + t.uv2.Y*bestV,
	}
	return Hit{
		T:          bestT,
		TriIdx:     t.origIdx,
		U:          bestU,
		V:          bestV,
		Pos:        ray.Origin.Add(ray.Dir.Scale(bestT)),
		Normal:     n,
		FaceNormal: fn,
		UV0:        uv0,
		MatIdx:     t.matIdx,
		bias:       t.rayBias(bestT),
	}
}

// Occluded reports whether any triangle blocks ray within [tMin, tMax], passing through effect triangles and those that cast no shadow.
func (b *BVH) Occluded(ray Ray, tMin, tMax float32) bool {
	if b != nil && b.motion != nil {
		return b.motion.occluded(ray, tMin, tMax)
	}
	if b != nil && b.curves != nil {
		if i, _ := b.curves.trace(ray, tMin, tMax, scenemodel.RayShadow, true, 0); i >= 0 {
			return true
		}
	}
	if b == nil || len(b.nodes) == 0 {
		return false
	}
	invDir := invRayDir(ray.Dir)
	if _, ok := intersectAABB(b.nodes[0].bounds, ray.Origin, invDir, tMin, tMax); !ok {
		return false
	}
	var stack [64]int
	sp := 1
	stack[0] = 0
	for sp > 0 {
		sp--
		n := &b.nodes[stack[sp]]
		if n.triCount > 0 {
			end := n.leftFirst + n.triCount
			for i := n.leftFirst; i < end; i++ {
				if _, u, v, ok := intersectTriangle(&b.leafTris[i], ray, tMin, tMax); ok {
					if b.leafTris[i].effect || b.leafTris[i].noShadow {
						continue
					}
					if b.leafTris[i].alphaTested && b.alpha != nil && b.alpha.passes(&b.leafTris[i], ray, u, v) {
						continue
					}
					return true
				}
			}
			continue
		}
		lIdx := int(n.leftFirst)
		rIdx := lIdx + 1
		if _, ok := intersectAABB(b.nodes[lIdx].bounds, ray.Origin, invDir, tMin, tMax); ok {
			stack[sp] = lIdx
			sp++
		}
		if _, ok := intersectAABB(b.nodes[rIdx].bounds, ray.Origin, invDir, tMin, tMax); ok {
			stack[sp] = rIdx
			sp++
		}
	}
	return false
}

// intersectAny finds the first triangle in preorder (matching gpuTree / traverseRange) that blocks ray within [tMin, tMax], applying the same filters as Occluded.
func (b *BVH) intersectAny(ray Ray, tMin, tMax float32) (Hit, bool) {
	if b == nil || len(b.nodes) == 0 {
		return Hit{TriIdx: -1}, false
	}
	invDir := invRayDir(ray.Dir)
	if _, ok := intersectAABB(b.nodes[0].bounds, ray.Origin, invDir, tMin, tMax); !ok {
		return Hit{TriIdx: -1}, false
	}
	var stack [64]int
	sp := 1
	stack[0] = 0
	for sp > 0 {
		sp--
		n := &b.nodes[stack[sp]]
		if n.triCount > 0 {
			end := n.leftFirst + n.triCount
			for i := n.leftFirst; i < end; i++ {
				if d, u, v, ok := intersectTriangle(&b.leafTris[i], ray, tMin, tMax); ok {
					lt := &b.leafTris[i]
					if lt.effect || lt.noShadow {
						continue
					}
					if lt.alphaTested && b.alpha != nil && b.alpha.passes(lt, ray, u, v) {
						continue
					}
					return lt.surfaceHit(ray, d, u, v), true
				}
			}
			continue
		}
		lIdx := int(n.leftFirst)
		rIdx := lIdx + 1
		// Push right before left so the LIFO stack pops left first, matching gpuTree preorder.
		if _, ok := intersectAABB(b.nodes[rIdx].bounds, ray.Origin, invDir, tMin, tMax); ok {
			stack[sp] = rIdx
			sp++
		}
		if _, ok := intersectAABB(b.nodes[lIdx].bounds, ray.Origin, invDir, tMin, tMax); ok {
			stack[sp] = lIdx
			sp++
		}
	}
	return Hit{TriIdx: -1}, false
}

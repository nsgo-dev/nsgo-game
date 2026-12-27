package scene3d

import (
	"math"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
)

const (
	pickBVHLeafMax   = 4
	pickBVHNumBins   = 12
	pickBVHBuildMin  = 8
	pickBVHStackSize = 64
)

// staticBVHNode is a 40-byte pointer-free flat BVH node for static local-space
// triangle, instance, line-segment, and point acceleration structures.
type staticBVHNode struct {
	min   math3d.Vec3
	left  int32 // -1 for leaf
	max   math3d.Vec3
	right int32 // -1 for leaf
	first int32 // offset into staticBVH.indices (leaf only)
	count int32 // primitive count (leaf only)
}

type staticBVHPrim struct {
	index    int32
	min      math3d.Vec3
	max      math3d.Vec3
	centroid math3d.Vec3
}

// staticBVH is an immutable, read-only binned SAH BVH built once per collider
// mutation and traversed concurrently with zero heap allocations.
type staticBVH struct {
	nodes   []staticBVHNode
	indices []int32
}

type pickBVHStackEntry struct {
	node  int32
	tNear float32
}

func buildStaticBVH(prims []staticBVHPrim) *staticBVH {
	n := len(prims)
	if n == 0 {
		return nil
	}
	b := &staticBVH{
		nodes:   make([]staticBVHNode, 0, max(1, 2*n/pickBVHLeafMax+2)),
		indices: make([]int32, n),
	}
	b.buildNode(prims, 0)
	return b
}

func (b *staticBVH) buildNode(prims []staticBVHPrim, offset int32) int32 {
	nodeIdx := int32(len(b.nodes))
	b.nodes = append(b.nodes, staticBVHNode{left: -1, right: -1})

	n := len(prims)
	bMin, bMax := prims[0].min, prims[0].max
	cMin, cMax := prims[0].centroid, prims[0].centroid
	for i := 1; i < n; i++ {
		p := &prims[i]
		bMin = bMin.Min(p.min)
		bMax = bMax.Max(p.max)
		cMin = cMin.Min(p.centroid)
		cMax = cMax.Max(p.centroid)
	}

	if n <= pickBVHLeafMax {
		for i := range n {
			b.indices[int(offset)+i] = prims[i].index
		}
		cur := &b.nodes[nodeIdx]
		cur.min = bMin
		cur.max = bMax
		cur.first = offset
		cur.count = int32(n)
		return nodeIdx
	}

	mid := partitionStaticBVH(prims, cMin, cMax)
	if mid <= 0 || mid >= n {
		mid = n / 2
	}

	leftIdx := b.buildNode(prims[:mid], offset)
	rightIdx := b.buildNode(prims[mid:], offset+int32(mid))
	cur := &b.nodes[nodeIdx]
	cur.min = bMin
	cur.max = bMax
	cur.left = leftIdx
	cur.right = rightIdx
	return nodeIdx
}

func partitionStaticBVH(prims []staticBVHPrim, cMin, cMax math3d.Vec3) int {
	n := len(prims)
	cMinArr := [3]float32{cMin.X, cMin.Y, cMin.Z}
	cMaxArr := [3]float32{cMax.X, cMax.Y, cMax.Z}

	posInf := float32(math.Inf(1))
	negInf := float32(math.Inf(-1))
	emptyMin := math3d.Vec3{X: posInf, Y: posInf, Z: posInf}
	emptyMax := math3d.Vec3{X: negInf, Y: negInf, Z: negInf}

	var bins [pickBVHNumBins]sahBin
	var leftAreas [pickBVHNumBins - 1]float32
	var leftCounts [pickBVHNumBins - 1]int

	bestAxis := -1
	bestSplit := 0
	bestCost := float32(math.Inf(1))
	var bestCMin, bestScale float32

	for axis := range 3 {
		ext := cMaxArr[axis] - cMinArr[axis]
		if !(ext > 1e-7) {
			continue
		}
		for i := range pickBVHNumBins {
			bins[i] = sahBin{minV: emptyMin, maxV: emptyMax}
		}
		scale := float32(pickBVHNumBins) / ext
		axisMin := cMinArr[axis]

		for i := range prims {
			p := &prims[i]
			bi := staticBVHBinIndex(vec3Axis(p.centroid, axis), axisMin, scale)
			bin := &bins[bi]
			bin.count++
			bin.minV = bin.minV.Min(p.min)
			bin.maxV = bin.maxV.Max(p.max)
		}

		lMin, lMax := emptyMin, emptyMax
		lCount := 0
		for i := range pickBVHNumBins - 1 {
			if bins[i].count > 0 {
				lCount += bins[i].count
				lMin = lMin.Min(bins[i].minV)
				lMax = lMax.Max(bins[i].maxV)
			}
			leftCounts[i] = lCount
			if lCount > 0 {
				leftAreas[i] = aabbHalfArea(lMin, lMax)
			} else {
				leftAreas[i] = 0
			}
		}

		rMin, rMax := emptyMin, emptyMax
		rCount := 0
		for i := pickBVHNumBins - 1; i >= 1; i-- {
			if bins[i].count > 0 {
				rCount += bins[i].count
				rMin = rMin.Min(bins[i].minV)
				rMax = rMax.Max(bins[i].maxV)
			}
			lc := leftCounts[i-1]
			if lc == 0 || rCount == 0 {
				continue
			}
			cost := float32(lc)*leftAreas[i-1] + float32(rCount)*aabbHalfArea(rMin, rMax)
			if cost < bestCost {
				bestCost = cost
				bestAxis = axis
				bestSplit = i
				bestCMin = axisMin
				bestScale = scale
			}
		}
	}

	if bestAxis < 0 {
		return n / 2
	}

	i, j := 0, n-1
	for i <= j {
		bi := staticBVHBinIndex(vec3Axis(prims[i].centroid, bestAxis), bestCMin, bestScale)
		if bi < bestSplit {
			i++
		} else {
			prims[i], prims[j] = prims[j], prims[i]
			j--
		}
	}
	return i
}

func staticBVHBinIndex(coord, axisMin, scale float32) int {
	bi := int((coord - axisMin) * scale)
	if bi < 0 {
		return 0
	}
	if bi >= pickBVHNumBins {
		return pickBVHNumBins - 1
	}
	return bi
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

// rayAABBSlab tests ray (orig + t*dir, t in [0, maxT]) against [minV, maxV]
// using an exact per-axis slab check that explicitly handles dir == 0 on any
// axis (so flat axis-aligned quads and exact AABB boundaries never miss) and
// applies a tiny ULP margin on the far bound to prevent float32 rounding misses.
func rayAABBSlab(orig, dir, minV, maxV math3d.Vec3, maxT float32) (tNear float32, hit bool) {
	t0 := float32(0)
	t1 := maxT

	if dir.X == 0 {
		if !(orig.X >= minV.X && orig.X <= maxV.X) {
			return 0, false
		}
	} else {
		inv := 1 / dir.X
		near := (minV.X - orig.X) * inv
		far := (maxV.X - orig.X) * inv
		if near > far {
			near, far = far, near
		}
		if near > t0 {
			t0 = near
		}
		if far < t1 {
			t1 = far
		}
		if !(t0 <= t1+1e-6*(1+abs32Pick(t1))) {
			return 0, false
		}
	}

	if dir.Y == 0 {
		if !(orig.Y >= minV.Y && orig.Y <= maxV.Y) {
			return 0, false
		}
	} else {
		inv := 1 / dir.Y
		near := (minV.Y - orig.Y) * inv
		far := (maxV.Y - orig.Y) * inv
		if near > far {
			near, far = far, near
		}
		if near > t0 {
			t0 = near
		}
		if far < t1 {
			t1 = far
		}
		if !(t0 <= t1+1e-6*(1+abs32Pick(t1))) {
			return 0, false
		}
	}

	if dir.Z == 0 {
		if !(orig.Z >= minV.Z && orig.Z <= maxV.Z) {
			return 0, false
		}
	} else {
		inv := 1 / dir.Z
		near := (minV.Z - orig.Z) * inv
		far := (maxV.Z - orig.Z) * inv
		if near > far {
			near, far = far, near
		}
		if near > t0 {
			t0 = near
		}
		if far < t1 {
			t1 = far
		}
		if !(t0 <= t1+1e-6*(1+abs32Pick(t1))) {
			return 0, false
		}
	}

	if !(t0 <= maxT) {
		return 0, false
	}
	return t0, true
}

// worldRayProj holds precomputed linear projection terms from local space onto
// a world-space ray under worldMat:
//
//	(worldMat * p_local - worldRay.Origin) · worldRay.Dir == p_local · projDir + projBase.
//
// This yields an exact upper bound on the world ray parameter t for any local
// AABB even under arbitrary non-uniform scale or shear.
type worldRayProj struct {
	dir         math3d.Vec3 // M_3x3^T * worldRay.Dir
	base        float32     // (M_trans - worldRay.Origin) · worldRay.Dir
	invDirLenSq float32     // 1 / worldRay.Dir.LenSq()
}

func makeWorldRayProj(worldMat math3d.Mat4, worldRay math3d.Ray, worldDirLenSq float32) worldRayProj {
	c0 := math3d.Vec3{X: worldMat[0], Y: worldMat[1], Z: worldMat[2]}
	c1 := math3d.Vec3{X: worldMat[4], Y: worldMat[5], Z: worldMat[6]}
	c2 := math3d.Vec3{X: worldMat[8], Y: worldMat[9], Z: worldMat[10]}
	trans := math3d.Vec3{X: worldMat[12], Y: worldMat[13], Z: worldMat[14]}
	return worldRayProj{
		dir: math3d.Vec3{
			X: c0.Dot(worldRay.Dir),
			Y: c1.Dot(worldRay.Dir),
			Z: c2.Dot(worldRay.Dir),
		},
		base:        trans.Sub(worldRay.Origin).Dot(worldRay.Dir),
		invDirLenSq: 1 / worldDirLenSq,
	}
}

// rayAABBExpandedSlab tests ray against [minV, maxV] expanded by a ray-parameter
// dependent radius r(t) = r0 + k * t (with r0 >= 0, k >= 0), computing the
// exact world-space projection upper bound tProj in [0, maxT] via proj so
// non-uniform scale and shear never cause false-negative pruning.
func rayAABBExpandedSlab(orig, dir, minV, maxV math3d.Vec3, r0, k float32, proj worldRayProj, maxT float32) (float32, bool) {
	pad := r0
	if k > 0 && proj.invDirLenSq > 0 {
		cx := 0.5 * (minV.X + maxV.X)
		cy := 0.5 * (minV.Y + maxV.Y)
		cz := 0.5 * (minV.Z + maxV.Z)
		ex := 0.5 * (maxV.X - minV.X)
		ey := 0.5 * (maxV.Y - minV.Y)
		ez := 0.5 * (maxV.Z - minV.Z)
		tProj := (cx*proj.dir.X + cy*proj.dir.Y + cz*proj.dir.Z +
			ex*abs32Pick(proj.dir.X) + ey*abs32Pick(proj.dir.Y) + ez*abs32Pick(proj.dir.Z) +
			proj.base) * proj.invDirLenSq
		if tProj < 0 {
			tProj = 0
		}
		if tProj > maxT {
			tProj = maxT
		}
		pad += k * tProj
	}
	if pad > 0 {
		ext := math3d.Vec3{X: pad, Y: pad, Z: pad}
		minV = minV.Sub(ext)
		maxV = maxV.Add(ext)
	}
	return rayAABBSlab(orig, dir, minV, maxV, maxT)
}

type pickFastRay struct {
	ox, oy, oz       float32
	dx, dy, dz       float32
	invX, invY, invZ float32
}

func makePickFastRay(orig, dir math3d.Vec3) pickFastRay {
	r := pickFastRay{
		ox: orig.X, oy: orig.Y, oz: orig.Z,
		dx: dir.X, dy: dir.Y, dz: dir.Z,
	}
	if dir.X != 0 {
		r.invX = 1 / dir.X
	}
	if dir.Y != 0 {
		r.invY = 1 / dir.Y
	}
	if dir.Z != 0 {
		r.invZ = 1 / dir.Z
	}
	return r
}

func (r *pickFastRay) slab(minV, maxV math3d.Vec3, maxT float32) (tNear float32, hit bool) {
	t0 := float32(0)
	t1 := maxT

	if r.dx == 0 {
		if !(r.ox >= minV.X && r.ox <= maxV.X) {
			return 0, false
		}
	} else {
		near := (minV.X - r.ox) * r.invX
		far := (maxV.X - r.ox) * r.invX
		if near > far {
			near, far = far, near
		}
		if near > t0 {
			t0 = near
		}
		if far < t1 {
			t1 = far
		}
		if !(t0 <= t1+1e-6*(1+abs32Pick(t1))) {
			return 0, false
		}
	}

	if r.dy == 0 {
		if !(r.oy >= minV.Y && r.oy <= maxV.Y) {
			return 0, false
		}
	} else {
		near := (minV.Y - r.oy) * r.invY
		far := (maxV.Y - r.oy) * r.invY
		if near > far {
			near, far = far, near
		}
		if near > t0 {
			t0 = near
		}
		if far < t1 {
			t1 = far
		}
		if !(t0 <= t1+1e-6*(1+abs32Pick(t1))) {
			return 0, false
		}
	}

	if r.dz == 0 {
		if !(r.oz >= minV.Z && r.oz <= maxV.Z) {
			return 0, false
		}
	} else {
		near := (minV.Z - r.oz) * r.invZ
		far := (maxV.Z - r.oz) * r.invZ
		if near > far {
			near, far = far, near
		}
		if near > t0 {
			t0 = near
		}
		if far < t1 {
			t1 = far
		}
		if !(t0 <= t1+1e-6*(1+abs32Pick(t1))) {
			return 0, false
		}
	}

	if !(t0 <= maxT) {
		return 0, false
	}
	return t0, true
}

// traverseRay visits leaves of b intersecting ray (orig, dir) in near-to-far
// order, dynamically pruning subtrees whose entry parameter exceeds the bestT
// returned by visitLeaf. Returns the number of BVH nodes visited.
func (b *staticBVH) traverseRay(orig, dir math3d.Vec3, maxT float32, visitLeaf func(indices []int32, bestT float32) float32) int {
	if b == nil || len(b.nodes) == 0 {
		return 0
	}
	fr := makePickFastRay(orig, dir)
	root := &b.nodes[0]
	tRoot, ok := fr.slab(root.min, root.max, maxT)
	if !ok {
		return 1
	}

	var fixed [pickBVHStackSize]pickBVHStackEntry
	stack := fixed[:0]
	stack = append(stack, pickBVHStackEntry{node: 0, tNear: tRoot})
	bestT := maxT
	visited := 0

	for len(stack) > 0 {
		top := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		if top.tNear > bestT {
			continue
		}
		visited++
		nd := &b.nodes[top.node]
		if nd.left < 0 {
			bestT = visitLeaf(b.indices[nd.first:nd.first+nd.count], bestT)
			continue
		}
		l := &b.nodes[nd.left]
		r := &b.nodes[nd.right]
		tL, hitL := fr.slab(l.min, l.max, bestT)
		tR, hitR := fr.slab(r.min, r.max, bestT)
		if hitL && hitR {
			if tL <= tR {
				stack = append(stack, pickBVHStackEntry{node: nd.right, tNear: tR})
				stack = append(stack, pickBVHStackEntry{node: nd.left, tNear: tL})
			} else {
				stack = append(stack, pickBVHStackEntry{node: nd.left, tNear: tL})
				stack = append(stack, pickBVHStackEntry{node: nd.right, tNear: tR})
			}
		} else if hitL {
			stack = append(stack, pickBVHStackEntry{node: nd.left, tNear: tL})
		} else if hitR {
			stack = append(stack, pickBVHStackEntry{node: nd.right, tNear: tR})
		}
	}
	return visited
}

// traverseRayExpanded visits leaves of b whose boxes expanded by r(t) = r0 + k*t
// intersect ray (orig, dir) in near-to-far order with dynamic bestT + tieEps
// pruning so near-tie leaves eligible for distance tie-breaking are never
// pruned prematurely.
func (b *staticBVH) traverseRayExpanded(orig, dir math3d.Vec3, r0, k float32, proj worldRayProj, maxT, tieEps float32, visitLeaf func(indices []int32, bestT float32) float32) int {
	if b == nil || len(b.nodes) == 0 {
		return 0
	}
	pruneLimit := func(bt float32) float32 {
		if math.IsInf(float64(bt), 1) {
			return bt
		}
		return bt + tieEps
	}
	root := &b.nodes[0]
	tRoot, ok := rayAABBExpandedSlab(orig, dir, root.min, root.max, r0, k, proj, pruneLimit(maxT))
	if !ok {
		return 1
	}

	var fixed [pickBVHStackSize]pickBVHStackEntry
	stack := fixed[:0]
	stack = append(stack, pickBVHStackEntry{node: 0, tNear: tRoot})
	bestT := maxT
	visited := 0

	for len(stack) > 0 {
		top := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		limit := pruneLimit(bestT)
		if top.tNear > limit {
			continue
		}
		visited++
		nd := &b.nodes[top.node]
		if nd.left < 0 {
			bestT = visitLeaf(b.indices[nd.first:nd.first+nd.count], bestT)
			continue
		}
		limit = pruneLimit(bestT)
		l := &b.nodes[nd.left]
		r := &b.nodes[nd.right]
		tL, hitL := rayAABBExpandedSlab(orig, dir, l.min, l.max, r0, k, proj, limit)
		tR, hitR := rayAABBExpandedSlab(orig, dir, r.min, r.max, r0, k, proj, limit)
		if hitL && hitR {
			if tL <= tR {
				stack = append(stack, pickBVHStackEntry{node: nd.right, tNear: tR})
				stack = append(stack, pickBVHStackEntry{node: nd.left, tNear: tL})
			} else {
				stack = append(stack, pickBVHStackEntry{node: nd.left, tNear: tL})
				stack = append(stack, pickBVHStackEntry{node: nd.right, tNear: tR})
			}
		} else if hitL {
			stack = append(stack, pickBVHStackEntry{node: nd.left, tNear: tL})
		} else if hitR {
			stack = append(stack, pickBVHStackEntry{node: nd.right, tNear: tR})
		}
	}
	return visited
}

func abs32Pick(v float32) float32 {
	if v < 0 {
		return -v
	}
	return v
}

func finite32Pick(v float32) bool {
	return !math.IsNaN(float64(v)) && !math.IsInf(float64(v), 0)
}

func rayFinite(r math3d.Ray) bool {
	return r.Origin.IsFinite() && r.Dir.IsFinite()
}

func mat4Finite(m math3d.Mat4) bool {
	for _, v := range m {
		if !finite32Pick(v) {
			return false
		}
	}
	return true
}

// transformNormalMat4 transforms localN by the inverse-transpose of m's
// upper-left 3x3 (cofactor / det) in float64 after normalizing by the maximum
// element magnitude. This preserves the sign of det < 0 (keeping outward
// normals oriented outward under mirrored transforms) and prevents underflow
// at small scales such as 0.001 where float32 det^3 drops below 1e-12.
func transformNormalMat4(m math3d.Mat4, localN math3d.Vec3) (math3d.Vec3, bool) {
	a00, a10, a20 := float64(m[0]), float64(m[1]), float64(m[2])
	a01, a11, a21 := float64(m[4]), float64(m[5]), float64(m[6])
	a02, a12, a22 := float64(m[8]), float64(m[9]), float64(m[10])

	scale := math.Max(math.Max(math.Abs(a00), math.Abs(a10)), math.Abs(a20))
	scale = math.Max(scale, math.Max(math.Max(math.Abs(a01), math.Abs(a11)), math.Abs(a21)))
	scale = math.Max(scale, math.Max(math.Max(math.Abs(a02), math.Abs(a12)), math.Abs(a22)))
	if scale == 0 || math.IsNaN(scale) || math.IsInf(scale, 0) {
		return math3d.Vec3{}, false
	}
	invS := 1.0 / scale
	a00 *= invS
	a10 *= invS
	a20 *= invS
	a01 *= invS
	a11 *= invS
	a21 *= invS
	a02 *= invS
	a12 *= invS
	a22 *= invS

	c00 := a11*a22 - a12*a21
	c10 := -(a01*a22 - a02*a21)
	c20 := a01*a12 - a02*a11

	c01 := -(a10*a22 - a12*a20)
	c11 := a00*a22 - a02*a20
	c21 := -(a00*a12 - a02*a10)

	c02 := a10*a21 - a11*a20
	c12 := -(a00*a21 - a01*a20)
	c22 := a00*a11 - a01*a10

	det := a00*c00 + a01*c01 + a02*c02
	if det == 0 || math.IsNaN(det) || math.IsInf(det, 0) {
		return math3d.Vec3{}, false
	}

	// Since the output normal is normalized, dividing by |det| cancels out;
	// multiplying only by sign(det) preserves det < 0 outward orientation while
	// supporting strongly anisotropic invertible scales such as (1000, 0.001, 0.001).
	sign := 1.0
	if det < 0 {
		sign = -1.0
	}
	nx, ny, nz := float64(localN.X), float64(localN.Y), float64(localN.Z)
	wx := (c00*nx + c01*ny + c02*nz) * sign
	wy := (c10*nx + c11*ny + c12*nz) * sign
	wz := (c20*nx + c21*ny + c22*nz) * sign

	l := math.Sqrt(wx*wx + wy*wy + wz*wz)
	if l == 0 || math.IsNaN(l) || math.IsInf(l, 0) {
		return math3d.Vec3{}, false
	}
	return math3d.Vec3{X: float32(wx / l), Y: float32(wy / l), Z: float32(wz / l)}, true
}

// mat4Upper3DetSign returns the determinant of the upper-left 3x3 of m in float64.
func mat4Upper3Det(m math3d.Mat4) float64 {
	a00, a10, a20 := float64(m[0]), float64(m[1]), float64(m[2])
	a01, a11, a21 := float64(m[4]), float64(m[5]), float64(m[6])
	a02, a12, a22 := float64(m[8]), float64(m[9]), float64(m[10])
	return a00*(a11*a22-a12*a21) - a01*(a10*a22-a12*a20) + a02*(a10*a21-a11*a20)
}

// mat4Upper3Frobenius returns the Frobenius norm of m's upper-left 3x3, which is
// a guaranteed upper bound on its spectral norm ||M||_2.
func mat4Upper3Frobenius(m math3d.Mat4) float32 {
	var sum float64
	for _, idx := range [9]int{0, 1, 2, 4, 5, 6, 8, 9, 10} {
		v := float64(m[idx])
		sum += v * v
	}
	return float32(math.Sqrt(sum))
}

// mat4Upper3MaxColLen returns the maximum Euclidean length among the three
// columns of m's upper-left 3x3.
func mat4Upper3MaxColLen(m math3d.Mat4) float32 {
	c0 := float64(m[0])*float64(m[0]) + float64(m[1])*float64(m[1]) + float64(m[2])*float64(m[2])
	c1 := float64(m[4])*float64(m[4]) + float64(m[5])*float64(m[5]) + float64(m[6])*float64(m[6])
	c2 := float64(m[8])*float64(m[8]) + float64(m[9])*float64(m[9]) + float64(m[10])*float64(m[10])
	return float32(math.Sqrt(math.Max(c0, math.Max(c1, c2))))
}

// intersectTriangleMT performs Möller–Trumbore ray-triangle intersection with
// optional backface culling. When cullBackfaces is true, only hits with
// det > tol (ray approaching the front face opposite to (v1-v0)x(v2-v0)) pass.
func intersectTriangleMT(ray math3d.Ray, v0, v1, v2 math3d.Vec3, cullBackfaces bool) (t, u, v float32, hit bool) {
	e1 := v1.Sub(v0)
	e2 := v2.Sub(v0)
	h := ray.Dir.Cross(e2)
	det := e1.Dot(h)
	tol := 1e-7 * e1.Len() * e2.Len() * ray.Dir.Len()
	if cullBackfaces {
		if !(det > tol) {
			return 0, 0, 0, false
		}
	} else {
		if !(abs32Pick(det) > tol) || det == 0 {
			return 0, 0, 0, false
		}
	}
	invDet := 1 / det
	s := ray.Origin.Sub(v0)
	u = invDet * s.Dot(h)
	if !(u >= 0 && u <= 1) {
		return 0, 0, 0, false
	}
	q := s.Cross(e1)
	v = invDet * ray.Dir.Dot(q)
	if !(v >= 0 && u+v <= 1) {
		return 0, 0, 0, false
	}
	t = invDet * e2.Dot(q)
	if !(t >= 0) {
		return 0, 0, 0, false
	}
	return t, u, v, true
}

package render3d

import (
	"math"
	"runtime"
	"sort"
	"sync"
	"sync/atomic"
	"unsafe"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo/core"
)

// CoplanarResolveOptions configures [ResolveStaticCoplanarConflicts] and automatic Z-fighting
// resolution during [BuildStaticMegaBatch].
type CoplanarResolveOptions struct {
	// PlaneTolerance is the maximum world-space perpendicular distance between triangles considered
	// coplanar. Values <= 0 default to 0.008 (8 mm on meter-scale scenes, absorbing 16-bit quantized
	// mesh normal jitter while staying well below physical architectural standoffs).
	PlaneTolerance float32
	// SelfOverlapOffset is the normal displacement magnitude applied in opposite directions to
	// self-overlapping coplanar patches sharing the same material (for example crossing diagrid
	// beams). Values <= 0 default to 0.005 (±5 mm, 10 mm total separation).
	SelfOverlapOffset float32
	// LayerStep is the [StaticPaletteSlot.DepthLayer] increment assigned per cross-material coplanar
	// overlay tier. Values <= 0 default to 1.0.
	LayerStep float32
	// DisableClosedDoubleSidedPromotion disables automatic promotion of closed, outward-wound
	// [StaticPipeDoubleSided] manifold meshes to [StaticPipeOpaque].
	DisableClosedDoubleSidedPromotion bool
}

func (o CoplanarResolveOptions) normalized() CoplanarResolveOptions {
	if o.PlaneTolerance <= 0 || !finite(o.PlaneTolerance) {
		o.PlaneTolerance = 0.008
	}
	if o.SelfOverlapOffset <= 0 || !finite(o.SelfOverlapOffset) {
		o.SelfOverlapOffset = 0.005
	}
	if o.LayerStep <= 0 || !finite(o.LayerStep) {
		o.LayerStep = 1.0
	}
	return o
}

type coplanarMeshKey struct {
	posPtr uintptr
	posLen int
	idxPtr uintptr
	idxLen int
}

func makeCoplanarMeshKey(m Mesh) coplanarMeshKey {
	var posPtr, idxPtr uintptr
	if len(m.Positions) > 0 {
		posPtr = uintptr(unsafe.Pointer(unsafe.SliceData(m.Positions)))
	}
	if len(m.Indices) > 0 {
		idxPtr = uintptr(unsafe.Pointer(unsafe.SliceData(m.Indices)))
	}
	return coplanarMeshKey{
		posPtr: posPtr,
		posLen: len(m.Positions),
		idxPtr: idxPtr,
		idxLen: len(m.Indices),
	}
}

type metricBucketKey struct {
	qLen  [3]int16
	qCos  [3]int16
	flip  bool
	degen bool
}

func makeMetricBucketKey(m math3d.Mat4) metricBucketKey {
	c0 := math3d.Vec3{X: m[0], Y: m[1], Z: m[2]}
	c1 := math3d.Vec3{X: m[4], Y: m[5], Z: m[6]}
	c2 := math3d.Vec3{X: m[8], Y: m[9], Z: m[10]}
	l0, l1, l2 := c0.Len(), c1.Len(), c2.Len()
	if !finite(l0) || !finite(l1) || !finite(l2) || l0 < 1e-8 || l1 < 1e-8 || l2 < 1e-8 {
		return metricBucketKey{degen: true}
	}
	qL := func(l float32) int16 {
		return int16(math.Round(math.Log2(float64(l)) * 8.0))
	}
	u0 := c0.Scale(1.0 / l0)
	u1 := c1.Scale(1.0 / l1)
	u2 := c2.Scale(1.0 / l2)
	qC := func(d float32) int16 {
		return int16(math.Round(float64(d) * 64.0))
	}
	return metricBucketKey{
		qLen: [3]int16{qL(l0), qL(l1), qL(l2)},
		qCos: [3]int16{qC(u0.Dot(u1)), qC(u0.Dot(u2)), qC(u1.Dot(u2))},
		flip: mat3Det(m) < 0,
	}
}

func triVertices(m Mesh, t int) (uint32, uint32, uint32) {
	if len(m.Indices) > 0 {
		return m.Indices[t*3], m.Indices[t*3+1], m.Indices[t*3+2]
	}
	b := uint32(t * 3)
	return b, b + 1, b + 2
}

func triCountOfMesh(m Mesh) int {
	if len(m.Indices) > 0 {
		return len(m.Indices) / 3
	}
	return len(m.Positions) / 3
}

func mat3Det(m math3d.Mat4) float32 {
	return m[0]*(m[5]*m[10]-m[9]*m[6]) -
		m[4]*(m[1]*m[10]-m[9]*m[2]) +
		m[8]*(m[1]*m[6]-m[5]*m[2])
}

func transformLinear(m math3d.Mat4, v math3d.Vec3) math3d.Vec3 {
	return math3d.Vec3{
		X: m[0]*v.X + m[4]*v.Y + m[8]*v.Z,
		Y: m[1]*v.X + m[5]*v.Y + m[9]*v.Z,
		Z: m[2]*v.X + m[6]*v.Y + m[10]*v.Z,
	}
}

func invertLinear3x3(m math3d.Mat4) (math3d.Mat4, bool) {
	a00, a01, a02 := float64(m[0]), float64(m[4]), float64(m[8])
	a10, a11, a12 := float64(m[1]), float64(m[5]), float64(m[9])
	a20, a21, a22 := float64(m[2]), float64(m[6]), float64(m[10])

	c00 := a11*a22 - a12*a21
	c01 := -(a10*a22 - a12*a20)
	c02 := a10*a21 - a11*a20
	det := a00*c00 + a01*c01 + a02*c02
	if math.Abs(det) < 1e-18 {
		return math3d.Mat4{}, false
	}
	invDet := 1.0 / det
	return math3d.Mat4{
		float32(c00 * invDet),
		float32(c01 * invDet),
		float32(c02 * invDet),
		0,
		float32(-(a01*a22 - a02*a21) * invDet),
		float32((a00*a22 - a02*a20) * invDet),
		float32(-(a00*a21 - a01*a20) * invDet),
		0,
		float32((a01*a12 - a02*a11) * invDet),
		float32(-(a00*a12 - a02*a10) * invDet),
		float32((a00*a11 - a01*a10) * invDet),
		0,
		0, 0, 0, 1,
	}, true
}

func tangentBasis(n math3d.Vec3) (h, u math3d.Vec3) {
	if math.Abs(float64(n.Y)) < 0.9 {
		h = math3d.Vec3{Y: 1}.Cross(n).Norm()
	} else {
		h = math3d.Vec3{Z: 1}.Cross(n).Norm()
	}
	u = n.Cross(h)
	return h, u
}

func dominantAxis6(n math3d.Vec3) int {
	ax, ay, az := math.Abs(float64(n.X)), math.Abs(float64(n.Y)), math.Abs(float64(n.Z))
	if ax >= ay && ax >= az {
		if n.X < 0 {
			return 1
		}
		return 0
	}
	if ay >= az {
		if n.Y < 0 {
			return 3
		}
		return 2
	}
	if n.Z < 0 {
		return 5
	}
	return 4
}

// IsClosedOutwardMesh reports whether m forms one or more closed (watertight), 2-manifold,
// outward-wound shells with strictly positive enclosed volume. Double-sided rendering on such
// meshes leaks back faces through thin sub-pixel beams under MSAA and can be safely promoted
// to back-face-culled opaque rendering ([StaticPipeOpaque]).
func IsClosedOutwardMesh(m Mesh) bool {
	triCount := triCountOfMesh(m)
	if triCount < 4 || len(m.Positions) < 4 {
		return false
	}
	minP, maxP := m.Positions[0], m.Positions[0]
	if !finiteVec3(minP) {
		return false
	}
	for _, p := range m.Positions[1:] {
		if !finiteVec3(p) {
			return false
		}
		if p.X < minP.X {
			minP.X = p.X
		}
		if p.Y < minP.Y {
			minP.Y = p.Y
		}
		if p.Z < minP.Z {
			minP.Z = p.Z
		}
		if p.X > maxP.X {
			maxP.X = p.X
		}
		if p.Y > maxP.Y {
			maxP.Y = p.Y
		}
		if p.Z > maxP.Z {
			maxP.Z = p.Z
		}
	}
	diag := maxP.Sub(minP).Len()
	if diag <= 1e-6 || !finite(diag) {
		return false
	}
	eps := max(diag*1e-5, 1e-6)
	invEps := 1.0 / float64(eps)

	type qKey struct{ x, y, z int64 }
	vertIDs := make([]uint32, len(m.Positions))
	qMap := make(map[qKey]uint32, len(m.Positions))
	for i, p := range m.Positions {
		k := qKey{
			x: int64(math.Round(float64(p.X-minP.X) * invEps)),
			y: int64(math.Round(float64(p.Y-minP.Y) * invEps)),
			z: int64(math.Round(float64(p.Z-minP.Z) * invEps)),
		}
		id, ok := qMap[k]
		if !ok {
			id = uint32(len(qMap))
			qMap[k] = id
		}
		vertIDs[i] = id
	}

	type halfEdgeTri struct {
		q [3]uint32
		i [3]uint32
	}
	tris := make([]halfEdgeTri, 0, triCount)
	edgeToTri := make(map[uint64]int, triCount*3)
	edgeKey := func(a, b uint32) uint64 { return (uint64(a) << 32) | uint64(b) }

	for t := range triCount {
		i0, i1, i2 := triVertices(m, t)
		if int(i0) >= len(vertIDs) || int(i1) >= len(vertIDs) || int(i2) >= len(vertIDs) {
			return false
		}
		q0, q1, q2 := vertIDs[i0], vertIDs[i1], vertIDs[i2]
		if q0 == q1 || q1 == q2 || q2 == q0 {
			continue
		}
		tIdx := len(tris)
		tris = append(tris, halfEdgeTri{q: [3]uint32{q0, q1, q2}, i: [3]uint32{i0, i1, i2}})
		for e := range 3 {
			ek := edgeKey(tris[tIdx].q[e], tris[tIdx].q[(e+1)%3])
			if _, dup := edgeToTri[ek]; dup {
				return false
			}
			edgeToTri[ek] = tIdx
		}
	}
	if len(tris) < 4 {
		return false
	}

	// Verify every half-edge has an opposite twin (closed 2-manifold).
	for t := range tris {
		for e := range 3 {
			rev := edgeKey(tris[t].q[(e+1)%3], tris[t].q[e])
			if _, ok := edgeToTri[rev]; !ok {
				return false
			}
		}
	}

	// Verify every connected shell has strictly positive signed enclosed volume.
	visited := make([]bool, len(tris))
	queue := make([]int, 0, 64)
	minVol6 := 1e-9 * float64(diag) * float64(diag) * float64(diag)
	if minVol6 < 1e-12 {
		minVol6 = 1e-12
	}
	for start := range tris {
		if visited[start] {
			continue
		}
		visited[start] = true
		queue = append(queue[:0], start)
		ref := m.Positions[tris[start].i[0]]
		var vol6 float64
		compFaces := 0
		for head := 0; head < len(queue); head++ {
			t := queue[head]
			compFaces++
			p0 := m.Positions[tris[t].i[0]].Sub(ref)
			p1 := m.Positions[tris[t].i[1]].Sub(ref)
			p2 := m.Positions[tris[t].i[2]].Sub(ref)
			e1 := p1.Sub(p0)
			e2 := p2.Sub(p0)
			vol6 += float64(p0.Dot(e1.Cross(e2)))
			for e := range 3 {
				nb := edgeToTri[edgeKey(tris[t].q[(e+1)%3], tris[t].q[e])]
				if !visited[nb] {
					visited[nb] = true
					queue = append(queue, nb)
				}
			}
		}
		if compFaces < 4 || !(vol6 > minVol6) {
			return false
		}
	}
	return true
}

// ResolveStaticCoplanarConflicts automatically resolves coplanar Z-fighting across static batch
// sources without mutating the caller's input slice or shared [Mesh] buffers:
//
//  1. Closed outward-wound [StaticPipeDoubleSided] manifolds are promoted to [StaticPipeOpaque].
//  2. Same-material crossing coplanar patches within a mesh (for example '/' vs '\' diagonal
//     facade mullions or lattice beams) are separated along their surface normal by ±SelfOverlapOffset.
//  3. When len(slots) > 0, strictly coplanar surfaces belonging to different material slots are
//     detected in world space and ordered into deterministic [StaticPaletteSlot.DepthLayer] tiers
//     while preserving any non-zero slot DepthLayer already set by the caller or glTF asset.
func ResolveStaticCoplanarConflicts(sources []StaticBatchSource, slots []StaticPaletteSlot, opts CoplanarResolveOptions) []StaticBatchSource {
	if len(sources) == 0 {
		return nil
	}
	opts = opts.normalized()
	out := make([]StaticBatchSource, len(sources))
	copy(out, sources)

	// Stage A: Promote closed outward double-sided meshes to back-face-culled opaque.
	if !opts.DisableClosedDoubleSidedPromotion {
		closedCache := make(map[coplanarMeshKey]bool, 64)
		for i := range out {
			if out[i].Pipeline != StaticPipeDoubleSided {
				continue
			}
			key := makeCoplanarMeshKey(out[i].Mesh)
			closed, ok := closedCache[key]
			if !ok {
				closed = IsClosedOutwardMesh(out[i].Mesh)
				closedCache[key] = closed
			}
			if closed {
				out[i].Pipeline = StaticPipeOpaque
			}
		}
	}

	// Stage C: Cross-material coplanar DepthLayer inference (run before Stage B so Stage C hashes
	// the compact indexed Mesh buffers before any modified mesh is rebuilt).
	if len(slots) > 0 {
		inferCrossMaterialDepthLayers(out, slots, opts)
	}

	// Stage B: Separate intra-mesh self-overlapping coplanar patches (same mesh & material).
	// Coplanar overlap under uniform rotation + scale is invariant to 3D rotation SO(3), so
	// we cache results by (mesh, metricBucketKey) across rotated/jittered instances.
	smallOverlapCache := make(map[coplanarMeshKey]bool, 256)
	type intraKey struct {
		mesh   coplanarMeshKey
		metric metricBucketKey
	}
	type intraResult struct {
		modified bool
		local    bool
		mesh     Mesh
		bounds   math3d.AABB
	}
	type intraJob struct {
		key   intraKey
		mesh  Mesh
		world math3d.Mat4
		res   intraResult
	}
	jobIdxMap := make(map[intraKey]int, 1024)
	var jobs []intraJob
	sourceJobIdx := make([]int, len(out))
	for i := range sourceJobIdx {
		sourceJobIdx[i] = -1
	}
	for i := range out {
		src := &out[i]
		if src.Pipeline == StaticPipeAlphaBlend || src.Pipeline == StaticPipeAdditive {
			continue
		}
		tc := triCountOfMesh(src.Mesh)
		if tc < 4 {
			continue
		}
		mk := makeCoplanarMeshKey(src.Mesh)
		if tc <= 32 {
			hasOverlap, checked := smallOverlapCache[mk]
			if !checked {
				hasOverlap = smallMeshHasLocalCoplanarOverlap(src.Mesh)
				smallOverlapCache[mk] = hasOverlap
			}
			if !hasOverlap {
				continue
			}
		}
		world := src.World
		if world == (math3d.Mat4{}) {
			world = math3d.Mat4Identity()
		}
		mb := makeMetricBucketKey(world)
		if mb.degen {
			var scDeg intraScratch
			m, b, loc, mod := resolveIntraMeshCoplanar(src.Mesh, world, opts, &scDeg)
			if mod {
				src.Mesh = m
				src.LocalBounds = b
				if !loc {
					src.World = math3d.Mat4Identity()
				}
			}
			continue
		}
		ik := intraKey{mesh: mk, metric: mb}
		jIdx, exists := jobIdxMap[ik]
		if !exists {
			jIdx = len(jobs)
			jobIdxMap[ik] = jIdx
			jobs = append(jobs, intraJob{key: ik, mesh: src.Mesh, world: world})
		}
		sourceJobIdx[i] = jIdx
	}
	if len(jobs) > 0 {
		workers := min(runtime.GOMAXPROCS(0), 8)
		if len(jobs) < 32 || workers <= 1 {
			var sc intraScratch
			for j := range jobs {
				jb := &jobs[j]
				jb.res.mesh, jb.res.bounds, jb.res.local, jb.res.modified = resolveIntraMeshCoplanar(jb.mesh, jb.world, opts, &sc)
			}
		} else {
			var nextIdx atomic.Int64
			var wg sync.WaitGroup
			wg.Add(workers)
			for range workers {
				go func() {
					defer wg.Done()
					var sc intraScratch
					for {
						j := int(nextIdx.Add(1) - 1)
						if j >= len(jobs) {
							return
						}
						jb := &jobs[j]
						jb.res.mesh, jb.res.bounds, jb.res.local, jb.res.modified = resolveIntraMeshCoplanar(jb.mesh, jb.world, opts, &sc)
					}
				}()
			}
			wg.Wait()
		}
		for i := range out {
			jIdx := sourceJobIdx[i]
			if jIdx < 0 {
				continue
			}
			res := &jobs[jIdx].res
			if !res.modified {
				continue
			}
			if !res.local {
				world := out[i].World
				if world == (math3d.Mat4{}) {
					world = math3d.Mat4Identity()
				}
				var scDeg intraScratch
				m, b, _, mod := resolveIntraMeshCoplanar(out[i].Mesh, world, opts, &scDeg)
				if mod {
					out[i].Mesh = m
					out[i].LocalBounds = b
					out[i].World = math3d.Mat4Identity()
				}
				continue
			}
			out[i].Mesh = res.mesh
			out[i].LocalBounds = res.bounds
		}
	}

	return out
}

func smallMeshHasLocalCoplanarOverlap(m Mesh) bool {
	triCount := triCountOfMesh(m)
	if triCount < 4 || triCount > 32 || len(m.Positions) < 4 {
		return false
	}
	minP, maxP := m.Positions[0], m.Positions[0]
	if !finiteVec3(minP) {
		return false
	}
	for _, p := range m.Positions[1:] {
		if !finiteVec3(p) {
			return false
		}
		if p.X < minP.X {
			minP.X = p.X
		}
		if p.Y < minP.Y {
			minP.Y = p.Y
		}
		if p.Z < minP.Z {
			minP.Z = p.Z
		}
		if p.X > maxP.X {
			maxP.X = p.X
		}
		if p.Y > maxP.Y {
			maxP.Y = p.Y
		}
		if p.Z > maxP.Z {
			maxP.Z = p.Z
		}
	}
	diag := maxP.Sub(minP).Len()
	if diag <= 1e-6 || !finite(diag) {
		return false
	}
	localTol := min(max(diag*5e-4, 1e-6), 0.05)

	// Stack-only O(T^2) check for small instanced primitives (zero heap allocations).
	var nrm [32]math3d.Vec3
	var cen [32]math3d.Vec3
	var area [32]float32
	var valid [32]bool
	var qv [32][3][3]int64
	invEps := 1.0 / float64(max(diag*1e-4, 1e-6))

	for t := range triCount {
		i0, i1, i2 := triVertices(m, t)
		if int(i0) >= len(m.Positions) || int(i1) >= len(m.Positions) || int(i2) >= len(m.Positions) {
			continue
		}
		p0, p1, p2 := m.Positions[i0], m.Positions[i1], m.Positions[i2]
		fn := p1.Sub(p0).Cross(p2.Sub(p0))
		lsq := fn.LenSq()
		if lsq < 1e-14 {
			continue
		}
		l := float32(math.Sqrt(float64(lsq)))
		nrm[t] = fn.Scale(1.0 / l)
		cen[t] = p0.Add(p1).Add(p2).Scale(1.0 / 3.0)
		area[t] = l * 0.5
		valid[t] = true
		pts := [3]math3d.Vec3{p0, p1, p2}
		for k := range 3 {
			qv[t][k] = [3]int64{
				int64(math.Round(float64(pts[k].X-minP.X) * invEps)),
				int64(math.Round(float64(pts[k].Y-minP.Y) * invEps)),
				int64(math.Round(float64(pts[k].Z-minP.Z) * invEps)),
			}
		}
	}

	for a := 0; a < triCount; a++ {
		if !valid[a] {
			continue
		}
		ia0, ia1, ia2 := triVertices(m, a)
		pa := [3]math3d.Vec3{m.Positions[ia0], m.Positions[ia1], m.Positions[ia2]}
		for b := a + 1; b < triCount; b++ {
			if !valid[b] {
				continue
			}
			if nrm[a].Dot(nrm[b]) < 0.990 {
				continue
			}
			if math.Abs(float64(nrm[a].Dot(cen[b].Sub(cen[a])))) > float64(localTol) ||
				math.Abs(float64(nrm[b].Dot(cen[a].Sub(cen[b])))) > float64(localTol) {
				continue
			}
			shared := 0
			for ka := range 3 {
				for kb := range 3 {
					if qv[a][ka] == qv[b][kb] {
						shared++
						break
					}
				}
			}
			if shared >= 2 {
				continue
			}
			ib0, ib1, ib2 := triVertices(m, b)
			pb := [3]math3d.Vec3{m.Positions[ib0], m.Positions[ib1], m.Positions[ib2]}
			h, u := tangentBasis(nrm[a])
			uvA := [3][2]float32{
				{pa[0].Dot(h), pa[0].Dot(u)},
				{pa[1].Dot(h), pa[1].Dot(u)},
				{pa[2].Dot(h), pa[2].Dot(u)},
			}
			uvB := [3][2]float32{
				{pb[0].Dot(h), pb[0].Dot(u)},
				{pb[1].Dot(h), pb[1].Dot(u)},
				{pb[2].Dot(h), pb[2].Dot(u)},
			}
			if clippedArea2D(uvA, uvB) > max(0.01*min(area[a], area[b]), 1e-9) {
				return true
			}
		}
	}
	return false
}

// ---------------------------------------------------------------------------
// Stage B: Translation- & quantization-invariant intra-mesh patch separation
// ---------------------------------------------------------------------------

type intraTriRec struct {
	triIdx   int
	p        [3]math3d.Vec3
	c        math3d.Vec3
	n        math3d.Vec3
	area     float32
	box      math3d.AABB
	vID      [3]uint32
	maxEdge  math3d.Vec3
	maxLenSq float32
}

type intraPatch struct {
	n        math3d.Vec3
	c        math3d.Vec3
	box      math3d.AABB
	maxEdge  math3d.Vec3
	triStart int32
	triLen   int32
}

const numNormBuckets = 13 * 13 * 13

type intraScratch struct {
	linPos        []math3d.Vec3
	vertID        []uint32
	qMap          map[[3]int64]uint32
	qMapPeak      int
	tris          []intraTriRec
	edgeHead      map[uint64]int32
	edgeHeadPeak  int
	edgeNext      []int32
	patchOf       []int
	patches       []intraPatch
	patchTris     []int32
	queue         []int
	patchBucket   []int16
	bucketCnt     [numNormBuckets]int32
	bucketOff     [numNormBuckets + 1]int32
	bucketCursor  [numNormBuckets]int32
	activeBuckets []int16
	bucketItems   []int32
	candA         []int32
	candB         []int32
	cell2D        map[uint64][]int32
	cell2DPeak    int
	largeA        []int32
	testedStamp   []uint32
}

func resolveIntraMeshCoplanar(m Mesh, world math3d.Mat4, opts CoplanarResolveOptions, sc *intraScratch) (Mesh, math3d.AABB, bool, bool) {
	triCount := triCountOfMesh(m)
	if triCount < 4 || len(m.Positions) < 3 {
		return m, math3d.AABB{}, true, false
	}
	if sc == nil {
		sc = &intraScratch{}
	}

	flipped := mat3Det(world) < 0
	const qStep = 1e3 // 1 mm weld tolerance for quantized seams
	if cap(sc.linPos) < len(m.Positions) {
		sc.linPos = make([]math3d.Vec3, len(m.Positions))
	} else {
		sc.linPos = sc.linPos[:len(m.Positions)]
	}
	linPos := sc.linPos
	minLP := math3d.Vec3{X: math.MaxFloat32, Y: math.MaxFloat32, Z: math.MaxFloat32}
	maxLP := math3d.Vec3{X: -math.MaxFloat32, Y: -math.MaxFloat32, Z: -math.MaxFloat32}
	for i, p := range m.Positions {
		lp := transformLinear(world, p)
		linPos[i] = lp
		if lp.X < minLP.X {
			minLP.X = lp.X
		}
		if lp.Y < minLP.Y {
			minLP.Y = lp.Y
		}
		if lp.Z < minLP.Z {
			minLP.Z = lp.Z
		}
		if lp.X > maxLP.X {
			maxLP.X = lp.X
		}
		if lp.Y > maxLP.Y {
			maxLP.Y = lp.Y
		}
		if lp.Z > maxLP.Z {
			maxLP.Z = lp.Z
		}
	}
	midLP := minLP.Add(maxLP).Scale(0.5)
	if cap(sc.vertID) < len(m.Positions) {
		sc.vertID = make([]uint32, len(m.Positions))
	} else {
		sc.vertID = sc.vertID[:len(m.Positions)]
	}
	vertID := sc.vertID
	if sc.qMap == nil || sc.qMapPeak > max(len(m.Positions)*4, 256) {
		sc.qMap = make(map[[3]int64]uint32, max(len(m.Positions), 64))
		sc.qMapPeak = max(len(m.Positions), 64)
	} else {
		clear(sc.qMap)
		if len(m.Positions) > sc.qMapPeak {
			sc.qMapPeak = len(m.Positions)
		}
	}
	qMap := sc.qMap
	for i, lp := range linPos {
		lp = lp.Sub(midLP)
		linPos[i] = lp
		qk := [3]int64{
			int64(math.Round(float64(lp.X) * qStep)),
			int64(math.Round(float64(lp.Y) * qStep)),
			int64(math.Round(float64(lp.Z) * qStep)),
		}
		id, ok := qMap[qk]
		if !ok {
			id = uint32(len(qMap))
			qMap[qk] = id
		}
		vertID[i] = id
	}

	tris := sc.tris[:0]
	for t := range triCount {
		i0, i1, i2 := triVertices(m, t)
		if int(i0) >= len(linPos) || int(i1) >= len(linPos) || int(i2) >= len(linPos) {
			continue
		}
		v0, v1, v2 := vertID[i0], vertID[i1], vertID[i2]
		if v0 == v1 || v1 == v2 || v2 == v0 {
			continue
		}
		p0, p1, p2 := linPos[i0], linPos[i1], linPos[i2]
		if flipped {
			p1, p2 = p2, p1
			v1, v2 = v2, v1
		}
		fn := p1.Sub(p0).Cross(p2.Sub(p0))
		lsq := fn.LenSq()
		if lsq < 1e-12 {
			continue
		}
		l := float32(math.Sqrt(float64(lsq)))
		n := fn.Scale(1.0 / l)
		box := math3d.AABB{
			Min: math3d.Vec3{X: min(p0.X, min(p1.X, p2.X)), Y: min(p0.Y, min(p1.Y, p2.Y)), Z: min(p0.Z, min(p1.Z, p2.Z))},
			Max: math3d.Vec3{X: max(p0.X, max(p1.X, p2.X)), Y: max(p0.Y, max(p1.Y, p2.Y)), Z: max(p0.Z, max(p1.Z, p2.Z))},
		}
		rec := intraTriRec{
			triIdx: t,
			p:      [3]math3d.Vec3{p0, p1, p2},
			c:      p0.Add(p1).Add(p2).Scale(1.0 / 3.0),
			n:      n,
			area:   l * 0.5,
			box:    box,
			vID:    [3]uint32{v0, v1, v2},
		}
		for k := range 3 {
			dv := rec.p[(k+1)%3].Sub(rec.p[k])
			if dl := dv.LenSq(); dl > rec.maxLenSq {
				rec.maxLenSq = dl
				rec.maxEdge = dv
			}
		}
		tris = append(tris, rec)
	}
	sc.tris = tris
	if len(tris) < 2 {
		return m, math3d.AABB{}, true, false
	}

	// Group edge-connected coplanar triangles into rigid patches via a zero-slice CSR edge table.
	if sc.edgeHead == nil || sc.edgeHeadPeak > max(len(tris)*8, 512) {
		sc.edgeHead = make(map[uint64]int32, max(len(tris)*2, 64))
		sc.edgeHeadPeak = max(len(tris)*2, 64)
	} else {
		clear(sc.edgeHead)
		if len(tris)*2 > sc.edgeHeadPeak {
			sc.edgeHeadPeak = len(tris) * 2
		}
	}
	edgeHead := sc.edgeHead
	needEdgeNext := len(tris) * 3
	if cap(sc.edgeNext) < needEdgeNext {
		sc.edgeNext = make([]int32, needEdgeNext)
	} else {
		sc.edgeNext = sc.edgeNext[:needEdgeNext]
	}
	edgeNext := sc.edgeNext
	for ti := range tris {
		v := tris[ti].vID
		for e := range 3 {
			a, b := v[e], v[(e+1)%3]
			if a > b {
				a, b = b, a
			}
			ek := (uint64(a) << 32) | uint64(b)
			slot := ti*3 + e
			edgeNext[slot] = edgeHead[ek] - 1
			edgeHead[ek] = int32(slot + 1)
		}
	}

	if cap(sc.patchOf) < len(tris) {
		sc.patchOf = make([]int, len(tris))
	} else {
		sc.patchOf = sc.patchOf[:len(tris)]
	}
	patchOf := sc.patchOf
	for i := range patchOf {
		patchOf[i] = -1
	}
	planeTol := opts.PlaneTolerance
	patches := sc.patches[:0]
	patchTris := sc.patchTris[:0]
	queue := sc.queue[:0]
	pad := math3d.Vec3{X: planeTol, Y: planeTol, Z: planeTol}

	for start := range tris {
		if patchOf[start] >= 0 {
			continue
		}
		pid := len(patches)
		patchOf[start] = pid
		queue = append(queue[:0], start)
		seedN := tris[start].n
		seedP0 := tris[start].p[0]

		var areaSum float32
		var nSum, cSum, maxEdge math3d.Vec3
		var maxLenSq float32
		pBox := math3d.AABB{
			Min: math3d.Vec3{X: math.MaxFloat32, Y: math.MaxFloat32, Z: math.MaxFloat32},
			Max: math3d.Vec3{X: -math.MaxFloat32, Y: -math.MaxFloat32, Z: -math.MaxFloat32},
		}

		for head := 0; head < len(queue); head++ {
			cur := queue[head]
			tr := &tris[cur]
			areaSum += tr.area
			nSum = nSum.Add(tr.n.Scale(tr.area))
			cSum = cSum.Add(tr.c.Scale(tr.area))
			pBox = pBox.Union(tr.box)
			if tr.maxLenSq > maxLenSq {
				maxLenSq = tr.maxLenSq
				maxEdge = tr.maxEdge
			}
			v := tr.vID
			for e := range 3 {
				a, b := v[e], v[(e+1)%3]
				if a > b {
					a, b = b, a
				}
				ek := (uint64(a) << 32) | uint64(b)
				for s := edgeHead[ek] - 1; s >= 0; s = edgeNext[s] {
					nb := int(s / 3)
					if patchOf[nb] < 0 &&
						tris[nb].n.Dot(tr.n) >= 0.992 &&
						tris[nb].n.Dot(seedN) >= 0.992 &&
						math.Abs(float64(seedN.Dot(tris[nb].c.Sub(seedP0)))) <= float64(planeTol)*2.0 {
						patchOf[nb] = pid
						queue = append(queue, nb)
					}
				}
			}
		}

		if nSum.LenSq() < 1e-12 || areaSum <= 0 {
			for _, cur := range queue {
				patchOf[cur] = -1
			}
			continue
		}
		pN := nSum.Norm()
		pC := cSum.Scale(1.0 / areaSum)
		pBox.Min = pBox.Min.Sub(pad)
		pBox.Max = pBox.Max.Add(pad)
		triStart := int32(len(patchTris))
		for _, cur := range queue {
			patchTris = append(patchTris, int32(cur))
		}
		patches = append(patches, intraPatch{
			n:        pN,
			c:        pC,
			box:      pBox,
			maxEdge:  maxEdge,
			triStart: triStart,
			triLen:   int32(len(queue)),
		})
	}
	sc.patches = patches
	sc.patchTris = patchTris
	sc.queue = queue
	if len(patches) < 2 {
		return m, math3d.AABB{}, true, false
	}

	// Flat [2197] CSR normal-bucket + 1D X-interval sweep-and-prune over patches (zero map/slice churn).
	normCoord := func(v float32) int {
		return min(max(int(math.Floor(float64(v)*6.0))+6, 0), 12)
	}
	clear(sc.bucketCnt[:])
	if cap(sc.patchBucket) < len(patches) {
		sc.patchBucket = make([]int16, len(patches))
	} else {
		sc.patchBucket = sc.patchBucket[:len(patches)]
	}
	sc.activeBuckets = sc.activeBuckets[:0]
	for pid := range patches {
		n := patches[pid].n
		bIdx := (normCoord(n.Z)*13+normCoord(n.Y))*13 + normCoord(n.X)
		sc.patchBucket[pid] = int16(bIdx)
		if sc.bucketCnt[bIdx] == 0 {
			sc.activeBuckets = append(sc.activeBuckets, int16(bIdx))
		}
		sc.bucketCnt[bIdx]++
	}
	var runningOff int32
	for _, bk := range sc.activeBuckets {
		bIdx := int(bk)
		sc.bucketOff[bIdx] = runningOff
		sc.bucketCursor[bIdx] = runningOff
		runningOff += sc.bucketCnt[bIdx]
	}
	if cap(sc.bucketItems) < len(patches) {
		sc.bucketItems = make([]int32, len(patches))
	} else {
		sc.bucketItems = sc.bucketItems[:len(patches)]
	}
	for pid := range patches {
		bIdx := int(sc.patchBucket[pid])
		pos := sc.bucketCursor[bIdx]
		sc.bucketItems[pos] = int32(pid)
		sc.bucketCursor[bIdx] = pos + 1
	}
	for _, bk := range sc.activeBuckets {
		bIdx := int(bk)
		cnt := sc.bucketCnt[bIdx]
		if cnt > 1 {
			off := sc.bucketOff[bIdx]
			list := sc.bucketItems[off : off+cnt]
			sort.Slice(list, func(i, j int) bool {
				return patches[list[i]].box.Min.X < patches[list[j]].box.Min.X
			})
		}
	}

	adj := make([][]int, len(patches))
	hasConflict := false
	candA := sc.candA[:0]
	candB := sc.candB[:0]
	var curStamp uint32
	tol := float64(planeTol)

	trisOverlapCoplanar := func(ta, tb *intraTriRec) bool {
		if ta.box.Max.X+planeTol < tb.box.Min.X || tb.box.Max.X+planeTol < ta.box.Min.X ||
			ta.box.Max.Y+planeTol < tb.box.Min.Y || tb.box.Max.Y+planeTol < ta.box.Min.Y ||
			ta.box.Max.Z+planeTol < tb.box.Min.Z || tb.box.Max.Z+planeTol < ta.box.Min.Z {
			return false
		}
		if ta.area < tb.area {
			ta, tb = tb, ta
		}
		if ta.n.Dot(tb.n) < 0.990 {
			return false
		}
		if math.Abs(float64(ta.n.Dot(tb.p[0].Sub(ta.p[0])))) > tol ||
			math.Abs(float64(ta.n.Dot(tb.p[1].Sub(ta.p[0])))) > tol ||
			math.Abs(float64(ta.n.Dot(tb.p[2].Sub(ta.p[0])))) > tol {
			return false
		}
		h, u := tangentBasis(ta.n)
		uvA := [3][2]float32{
			{ta.p[0].Dot(h), ta.p[0].Dot(u)},
			{ta.p[1].Dot(h), ta.p[1].Dot(u)},
			{ta.p[2].Dot(h), ta.p[2].Dot(u)},
		}
		uvB := [3][2]float32{
			{tb.p[0].Dot(h), tb.p[0].Dot(u)},
			{tb.p[1].Dot(h), tb.p[1].Dot(u)},
			{tb.p[2].Dot(h), tb.p[2].Dot(u)},
		}
		return clippedArea2D(uvA, uvB) > max(0.01*tb.area, 1e-6)
	}

	patchesConflict := func(pa, pb int) bool {
		pA, pB := &patches[pa], &patches[pb]
		interMin := math3d.Vec3{
			X: max(pA.box.Min.X, pB.box.Min.X),
			Y: max(pA.box.Min.Y, pB.box.Min.Y),
			Z: max(pA.box.Min.Z, pB.box.Min.Z),
		}
		interMax := math3d.Vec3{
			X: min(pA.box.Max.X, pB.box.Max.X),
			Y: min(pA.box.Max.Y, pB.box.Max.Y),
			Z: min(pA.box.Max.Z, pB.box.Max.Z),
		}
		if interMin.X > interMax.X || interMin.Y > interMax.Y || interMin.Z > interMax.Z {
			return false
		}
		if pA.n.Dot(pB.n) < 0.990 {
			return false
		}
		if math.Abs(float64(pA.n.Dot(pB.c.Sub(pA.c)))) > float64(planeTol)*3.0+0.16*float64(pA.c.Sub(pB.c).Len()) {
			return false
		}
		candA = candA[:0]
		aEnd := pA.triStart + pA.triLen
		for k := pA.triStart; k < aEnd; k++ {
			ti := patchTris[k]
			tb := &tris[ti].box
			if tb.Max.X+planeTol < interMin.X || tb.Min.X-planeTol > interMax.X ||
				tb.Max.Y+planeTol < interMin.Y || tb.Min.Y-planeTol > interMax.Y ||
				tb.Max.Z+planeTol < interMin.Z || tb.Min.Z-planeTol > interMax.Z {
				continue
			}
			candA = append(candA, ti)
		}
		if len(candA) == 0 {
			return false
		}
		candB = candB[:0]
		bEnd := pB.triStart + pB.triLen
		for k := pB.triStart; k < bEnd; k++ {
			ti := patchTris[k]
			tb := &tris[ti].box
			if tb.Max.X+planeTol < interMin.X || tb.Min.X-planeTol > interMax.X ||
				tb.Max.Y+planeTol < interMin.Y || tb.Min.Y-planeTol > interMax.Y ||
				tb.Max.Z+planeTol < interMin.Z || tb.Min.Z-planeTol > interMax.Z {
				continue
			}
			candB = append(candB, ti)
		}
		if len(candB) == 0 {
			return false
		}
		if len(candA)*len(candB) <= 128 {
			for _, tia := range candA {
				ta := &tris[tia]
				for _, tib := range candB {
					if trisOverlapCoplanar(ta, &tris[tib]) {
						return true
					}
				}
			}
			return false
		}

		// Sub-quadratic 2D tangent-plane grid for large multi-triangle overlapping patches.
		h, u := tangentBasis(pA.n)
		cSize := max(interMax.Sub(interMin).Len()/16.0, 0.25)
		invCell := 1.0 / float64(cSize)
		if sc.cell2D == nil || (len(candA) < 64 && sc.cell2DPeak > 512) {
			sc.cell2D = make(map[uint64][]int32, 64)
			sc.cell2DPeak = len(candA)
		} else {
			clear(sc.cell2D)
			if len(candA) > sc.cell2DPeak {
				sc.cell2DPeak = len(candA)
			}
		}
		cell2D := sc.cell2D
		largeA := sc.largeA[:0]
		if cap(sc.testedStamp) < len(candA) {
			sc.testedStamp = make([]uint32, len(candA))
		} else {
			sc.testedStamp = sc.testedStamp[:len(candA)]
		}
		testedStamp := sc.testedStamp
		triBounds2D := func(tr *intraTriRec) (x0, x1, y0, y1 int32) {
			u0, v0 := tr.p[0].Dot(h), tr.p[0].Dot(u)
			u1, v1 := tr.p[1].Dot(h), tr.p[1].Dot(u)
			u2, v2 := tr.p[2].Dot(h), tr.p[2].Dot(u)
			minU := min(u0, min(u1, u2)) - planeTol
			maxU := max(u0, max(u1, u2)) + planeTol
			minV := min(v0, min(v1, v2)) - planeTol
			maxV := max(v0, max(v1, v2)) + planeTol
			x0 = int32(math.Floor(float64(minU) * invCell))
			x1 = int32(math.Floor(float64(maxU) * invCell))
			y0 = int32(math.Floor(float64(minV) * invCell))
			y1 = int32(math.Floor(float64(maxV) * invCell))
			return x0, x1, y0, y1
		}
		for idxA, tia := range candA {
			x0, x1, y0, y1 := triBounds2D(&tris[tia])
			if int64(x1-x0+1)*int64(y1-y0+1) > 64 {
				largeA = append(largeA, int32(idxA))
				continue
			}
			for cy := y0; cy <= y1; cy++ {
				for cx := x0; cx <= x1; cx++ {
					ck := (uint64(uint32(cx)) << 32) | uint64(uint32(cy))
					cell2D[ck] = append(cell2D[ck], int32(idxA))
				}
			}
		}
		sc.largeA = largeA
		for _, tib := range candB {
			tb := &tris[tib]
			for _, idxA := range largeA {
				if trisOverlapCoplanar(&tris[candA[idxA]], tb) {
					return true
				}
			}
			x0, x1, y0, y1 := triBounds2D(tb)
			if int64(x1-x0+1)*int64(y1-y0+1) > 64 {
				for _, tia := range candA {
					if trisOverlapCoplanar(&tris[tia], tb) {
						return true
					}
				}
				continue
			}
			curStamp++
			if curStamp == 0 {
				clear(testedStamp)
				curStamp = 1
			}
			for cy := y0; cy <= y1; cy++ {
				for cx := x0; cx <= x1; cx++ {
					ck := (uint64(uint32(cx)) << 32) | uint64(uint32(cy))
					for _, idxA := range cell2D[ck] {
						if testedStamp[idxA] == curStamp {
							continue
						}
						testedStamp[idxA] = curStamp
						if trisOverlapCoplanar(&tris[candA[idxA]], tb) {
							return true
						}
					}
				}
			}
		}
		return false
	}

	recordConflict := func(pa, pb int) {
		adj[pa] = append(adj[pa], pb)
		adj[pb] = append(adj[pb], pa)
		hasConflict = true
	}

	for _, bk := range sc.activeBuckets {
		bIdx := int(bk)
		listA := sc.bucketItems[sc.bucketOff[bIdx] : sc.bucketOff[bIdx]+sc.bucketCnt[bIdx]]
		// Intra-bucket interval sweep on sorted box.Min.X.
		for i := 0; i < len(listA); i++ {
			pa := int(listA[i])
			maxXA := patches[pa].box.Max.X
			for j := i + 1; j < len(listA); j++ {
				pb := int(listA[j])
				if patches[pb].box.Min.X > maxXA {
					break
				}
				if patchesConflict(pa, pb) {
					recordConflict(pa, pb)
				}
			}
		}
		bx := bIdx % 13
		by := (bIdx / 13) % 13
		bz := bIdx / (13 * 13)
		// Neighbor normal-bucket two-pointer sweep (13 forward neighbors in 3x3x3 cube).
		for dz := -1; dz <= 1; dz++ {
			nz := bz + dz
			if nz < 0 || nz >= 13 {
				continue
			}
			for dy := -1; dy <= 1; dy++ {
				ny := by + dy
				if ny < 0 || ny >= 13 {
					continue
				}
				for dx := -1; dx <= 1; dx++ {
					nx := bx + dx
					if nx < 0 || nx >= 13 {
						continue
					}
					nbIdx := (nz*13+ny)*13 + nx
					if nbIdx <= bIdx || sc.bucketCnt[nbIdx] == 0 {
						continue
					}
					listB := sc.bucketItems[sc.bucketOff[nbIdx] : sc.bucketOff[nbIdx]+sc.bucketCnt[nbIdx]]
					ia, ib := 0, 0
					for ia < len(listA) && ib < len(listB) {
						pa := int(listA[ia])
						pb := int(listB[ib])
						if patches[pa].box.Min.X <= patches[pb].box.Min.X {
							maxXA := patches[pa].box.Max.X
							for j := ib; j < len(listB); j++ {
								pbj := int(listB[j])
								if patches[pbj].box.Min.X > maxXA {
									break
								}
								if patchesConflict(pa, pbj) {
									recordConflict(pa, pbj)
								}
							}
							ia++
						} else {
							maxXB := patches[pb].box.Max.X
							for i := ia; i < len(listA); i++ {
								pai := int(listA[i])
								if patches[pai].box.Min.X > maxXB {
									break
								}
								if patchesConflict(pai, pb) {
									recordConflict(pai, pb)
								}
							}
							ib++
						}
					}
				}
			}
		}
	}
	sc.candA = candA
	sc.candB = candB

	if !hasConflict {
		return m, math3d.AABB{}, true, false
	}

	// Color connected conflict components and record per-triangle normal displacement.
	triBias := make([]math3d.Vec3, triCount)
	compID := make([]int, len(patches))
	for i := range compID {
		compID[i] = -1
	}
	compQueue := make([]int, 0, 8)
	tiers := make([]float32, len(patches))

	for start := range patches {
		if len(adj[start]) == 0 || compID[start] >= 0 {
			continue
		}
		compQueue = append(compQueue[:0], start)
		compID[start] = 0
		bipartite := true
		var compN math3d.Vec3
		for head := 0; head < len(compQueue); head++ {
			cur := compQueue[head]
			compN = compN.Add(patches[cur].n)
			for _, nb := range adj[cur] {
				if compID[nb] < 0 {
					compID[nb] = 1 - compID[cur]
					compQueue = append(compQueue, nb)
				} else if compID[nb] == compID[cur] {
					bipartite = false
				}
			}
		}
		if compN.LenSq() < 1e-10 {
			compN = patches[start].n
		} else {
			compN = compN.Norm()
		}
		h, u := tangentBasis(compN)

		patchDir := func(pid int) (eh, eu float32, theta float64) {
			me := patches[pid].maxEdge
			eh = me.Dot(h)
			eu = me.Dot(u)
			if eu < -1e-6 || (math.Abs(float64(eu)) <= 1e-6 && eh < 0) {
				eh = -eh
				eu = -eu
			}
			theta = math.Atan2(float64(eu), float64(eh))
			return eh, eu, theta
		}

		if bipartite {
			var lean0, lean1 float32
			var th0, th1 float64
			var c0, c1 int
			for _, pid := range compQueue {
				eh, eu, theta := patchDir(pid)
				lean := eh * eu
				if compID[pid] == 0 {
					lean0 += lean
					th0 += theta
					c0++
				} else {
					lean1 += lean
					th1 += theta
					c1++
				}
			}
			// Prefer '/' (eh*eu > 0) = +1 and '\' (eh*eu < 0) = -1 so curved diagrids stay consistent across facets.
			zeroTier := float32(1)
			if lean0*lean1 < 0 {
				if lean0 < 0 {
					zeroTier = -1
				}
			} else if c0 > 0 && c1 > 0 && th0/float64(c0) > th1/float64(c1) {
				zeroTier = -1
			}
			for _, pid := range compQueue {
				if compID[pid] == 0 {
					tiers[pid] = zeroTier
				} else {
					tiers[pid] = -zeroTier
				}
			}
		} else {
			sorted := make([]int, len(compQueue))
			copy(sorted, compQueue)
			sort.Slice(sorted, func(i, j int) bool {
				_, _, ti := patchDir(sorted[i])
				_, _, tj := patchDir(sorted[j])
				return ti < tj
			})
			gColor := make(map[int]int, len(sorted))
			maxC := 0
			for _, pid := range sorted {
				var used uint64
				for _, nb := range adj[pid] {
					if c, ok := gColor[nb]; ok && c < 64 {
						used |= 1 << uint(c)
					}
				}
				c := 0
				for (used & (1 << uint(c))) != 0 {
					c++
				}
				gColor[pid] = c
				if c > maxC {
					maxC = c
				}
			}
			mid := float32(maxC) * 0.5
			for _, pid := range sorted {
				tiers[pid] = float32(gColor[pid]) - mid
			}
		}

	}
	for ti := range tris {
		pid := patchOf[ti]
		if pid >= 0 && tiers[pid] != 0 {
			triBias[tris[ti].triIdx] = patches[pid].n.Scale(tiers[pid] * opts.SelfOverlapOffset)
		}
	}

	invLin, hasInv := invertLinear3x3(world)
	if hasInv {
		// Keep mesh indexed and share vertices in-place whenever all incident triangles have the same offset.
		vState := make([]uint8, len(m.Positions))
		vOff := make([]math3d.Vec3, len(m.Positions))
		var zeroOff math3d.Vec3
		extraVerts := 0
		for t := range triCount {
			i0, i1, i2 := triVertices(m, t)
			if int(i0) >= len(m.Positions) || int(i1) >= len(m.Positions) || int(i2) >= len(m.Positions) {
				continue
			}
			lOff := zeroOff
			if triBias[t] != zeroOff {
				lOff = transformLinear(invLin, triBias[t])
			}
			for _, vi := range [3]uint32{i0, i1, i2} {
				switch vState[vi] {
				case 0:
					vState[vi] = 1
					vOff[vi] = lOff
				case 1:
					if vOff[vi] != lOff {
						vState[vi] = 2
						extraVerts++
					}
				case 2:
					if lOff != zeroOff {
						extraVerts++
					}
				}
			}
		}

		newPos := make([]math3d.Vec3, len(m.Positions), len(m.Positions)+extraVerts)
		copy(newPos, m.Positions)
		var newNrm []math3d.Vec3
		if len(m.Normals) == len(m.Positions) {
			newNrm = make([]math3d.Vec3, len(m.Normals), len(m.Normals)+extraVerts)
			copy(newNrm, m.Normals)
		}
		var newUV []math3d.Vec2
		if len(m.UVs) == len(m.Positions) {
			newUV = make([]math3d.Vec2, len(m.UVs), len(m.UVs)+extraVerts)
			copy(newUV, m.UVs)
		}
		var newColors []core.Color
		if len(m.Colors) == len(m.Positions) {
			newColors = make([]core.Color, len(m.Colors), len(m.Colors)+extraVerts)
			copy(newColors, m.Colors)
		}
		var newLinearColors []math3d.Vec4
		if len(m.LinearColors) == len(m.Positions) {
			newLinearColors = make([]math3d.Vec4, len(m.LinearColors), len(m.LinearColors)+extraVerts)
			copy(newLinearColors, m.LinearColors)
		}
		var newTangents []math3d.Vec4
		if len(m.Tangents) == len(m.Positions) {
			newTangents = make([]math3d.Vec4, len(m.Tangents), len(m.Tangents)+extraVerts)
			copy(newTangents, m.Tangents)
		}
		var newUV2 []math3d.Vec2
		if len(m.UV2s) == len(m.Positions) {
			newUV2 = make([]math3d.Vec2, len(m.UV2s), len(m.UV2s)+extraVerts)
			copy(newUV2, m.UV2s)
		}
		for vi, st := range vState {
			if st == 1 && vOff[vi] != zeroOff {
				newPos[vi] = newPos[vi].Add(vOff[vi])
			}
		}

		newIdx := make([]uint32, 0, triCount*3)
		for t := range triCount {
			i0, i1, i2 := triVertices(m, t)
			if int(i0) >= len(m.Positions) || int(i1) >= len(m.Positions) || int(i2) >= len(m.Positions) {
				continue
			}
			if triBias[t] == zeroOff {
				newIdx = append(newIdx, i0, i1, i2)
				continue
			}
			lOff := transformLinear(invLin, triBias[t])
			corners := [3]uint32{i0, i1, i2}
			for k, ci := range corners {
				if vState[ci] == 2 {
					nv := uint32(len(newPos))
					newPos = append(newPos, m.Positions[ci].Add(lOff))
					if newNrm != nil {
						newNrm = append(newNrm, m.Normals[ci])
					}
					if newUV != nil {
						newUV = append(newUV, m.UVs[ci])
					}
					if newColors != nil {
						newColors = append(newColors, m.Colors[ci])
					}
					if newLinearColors != nil {
						newLinearColors = append(newLinearColors, m.LinearColors[ci])
					}
					if newTangents != nil {
						newTangents = append(newTangents, m.Tangents[ci])
					}
					if newUV2 != nil {
						newUV2 = append(newUV2, m.UV2s[ci])
					}
					corners[k] = nv
				}
			}
			newIdx = append(newIdx, corners[0], corners[1], corners[2])
		}

		bounds := math3d.AABB{
			Min: math3d.Vec3{X: math.MaxFloat32, Y: math.MaxFloat32, Z: math.MaxFloat32},
			Max: math3d.Vec3{X: -math.MaxFloat32, Y: -math.MaxFloat32, Z: -math.MaxFloat32},
		}
		for _, p := range newPos {
			bounds = bounds.ExpandPoint(p)
		}
		return Mesh{
			Positions:    newPos,
			Normals:      newNrm,
			UVs:          newUV,
			Indices:      newIdx,
			Colors:       newColors,
			LinearColors: newLinearColors,
			Tangents:     newTangents,
			UV2s:         newUV2,
		}, bounds, true, true
	}

	// Fallback for singular world matrices: unshared world-space triangle soup.
	newPos := make([]math3d.Vec3, 0, triCount*3)
	var newNrm []math3d.Vec3
	if len(m.Normals) == len(m.Positions) {
		newNrm = make([]math3d.Vec3, 0, triCount*3)
	}
	var newUV []math3d.Vec2
	if len(m.UVs) == len(m.Positions) {
		newUV = make([]math3d.Vec2, 0, triCount*3)
	}
	var newColors []core.Color
	if len(m.Colors) == len(m.Positions) {
		newColors = make([]core.Color, 0, triCount*3)
	}
	var newLinearColors []math3d.Vec4
	if len(m.LinearColors) == len(m.Positions) {
		newLinearColors = make([]math3d.Vec4, 0, triCount*3)
	}
	var newTangents []math3d.Vec4
	if len(m.Tangents) == len(m.Positions) {
		newTangents = make([]math3d.Vec4, 0, triCount*3)
	}
	var newUV2 []math3d.Vec2
	if len(m.UV2s) == len(m.Positions) {
		newUV2 = make([]math3d.Vec2, 0, triCount*3)
	}
	bounds := math3d.AABB{
		Min: math3d.Vec3{X: math.MaxFloat32, Y: math.MaxFloat32, Z: math.MaxFloat32},
		Max: math3d.Vec3{X: -math.MaxFloat32, Y: -math.MaxFloat32, Z: -math.MaxFloat32},
	}
	nm4 := math3d.Mat4Identity()
	hasNM := false
	if nm, ok := math3d.NormalMatrix(world); ok {
		hasNM = true
		nm4 = math3d.Mat4{
			nm[0], nm[1], nm[2], 0,
			nm[3], nm[4], nm[5], 0,
			nm[6], nm[7], nm[8], 0,
			0, 0, 0, 1,
		}
	}

	for t := range triCount {
		i0, i1, i2 := triVertices(m, t)
		if int(i0) >= len(m.Positions) || int(i1) >= len(m.Positions) || int(i2) >= len(m.Positions) {
			continue
		}
		off := triBias[t]
		corners := [3]uint32{i0, i1, i2}
		if flipped {
			corners[1], corners[2] = corners[2], corners[1]
		}
		for _, ci := range corners {
			p := world.TransformPoint(m.Positions[ci]).Add(off)
			newPos = append(newPos, p)
			bounds = bounds.ExpandPoint(p)
			if newNrm != nil {
				n := m.Normals[ci]
				if hasNM {
					n = nm4.TransformDir(n).Norm()
				}
				newNrm = append(newNrm, n)
			}
			if newUV != nil {
				newUV = append(newUV, m.UVs[ci])
			}
			if newColors != nil {
				newColors = append(newColors, m.Colors[ci])
			}
			if newLinearColors != nil {
				newLinearColors = append(newLinearColors, m.LinearColors[ci])
			}
			if newTangents != nil {
				newTangents = append(newTangents, m.Tangents[ci])
			}
			if newUV2 != nil {
				newUV2 = append(newUV2, m.UV2s[ci])
			}
		}
	}

	return Mesh{
		Positions:    newPos,
		Normals:      newNrm,
		UVs:          newUV,
		Colors:       newColors,
		LinearColors: newLinearColors,
		Tangents:     newTangents,
		UV2s:         newUV2,
	}, bounds, false, true
}

// clippedArea2D computes the exact intersection area of two 2D triangles using
// stack-allocated Sutherland-Hodgman polygon clipping (zero heap allocations).
func clippedArea2D(a, b [3][2]float32) float32 {
	var poly [8][2]float32
	poly[0], poly[1], poly[2] = a[0], a[1], a[2]
	n := 3

	bSigned := (b[1][0]-b[0][0])*(b[2][1]-b[0][1]) - (b[1][1]-b[0][1])*(b[2][0]-b[0][0])
	if bSigned == 0 {
		return 0
	}
	var clipTri [3][2]float32
	if bSigned > 0 {
		clipTri = b
	} else {
		clipTri = [3][2]float32{b[0], b[2], b[1]}
	}

	var next [8][2]float32
	for e := range 3 {
		if n == 0 {
			return 0
		}
		p0 := clipTri[e]
		p1 := clipTri[(e+1)%3]
		ex := p1[0] - p0[0]
		ey := p1[1] - p0[1]

		outN := 0
		prev := poly[n-1]
		prevIn := ex*(prev[1]-p0[1])-ey*(prev[0]-p0[0]) >= 0
		for i := range n {
			cur := poly[i]
			curIn := ex*(cur[1]-p0[1])-ey*(cur[0]-p0[0]) >= 0
			if curIn != prevIn {
				sx := cur[0] - prev[0]
				sy := cur[1] - prev[1]
				denom := sx*ey - sy*ex
				if denom != 0 {
					t := ((p0[0]-prev[0])*ey - (p0[1]-prev[1])*ex) / denom
					if outN < 8 {
						next[outN] = [2]float32{prev[0] + t*sx, prev[1] + t*sy}
						outN++
					}
				}
			}
			if curIn && outN < 8 {
				next[outN] = cur
				outN++
			}
			prev = cur
			prevIn = curIn
		}
		n = outN
		for i := range n {
			poly[i] = next[i]
		}
	}
	if n < 3 {
		return 0
	}
	var area2 float32
	p0 := poly[0]
	for i := 1; i+1 < n; i++ {
		area2 += (poly[i][0]-p0[0])*(poly[i+1][1]-p0[1]) - (poly[i][1]-p0[1])*(poly[i+1][0]-p0[0])
	}
	if area2 < 0 {
		area2 = -area2
	}
	return area2 * 0.5
}

// ---------------------------------------------------------------------------
// Stage C: Translation-invariant cross-material DepthLayer inference
// ---------------------------------------------------------------------------

type worldTri3D struct {
	slot uint16
	p    [3]math3d.Vec3
	c    math3d.Vec3
	n    math3d.Vec3
	area float32
	box  math3d.AABB
}

type slotCell3DKey struct {
	slot uint16
	cx   int32
	cy   int32
	cz   int32
}

type triArenaBucket struct {
	total uint8
	count [6]uint8
	idx   [6][2]uint32
}

type meshLocalStats struct {
	bounds    math3d.AABB
	localArea float64
}

func computeMeshLocalStats(m Mesh) meshLocalStats {
	var st meshLocalStats
	pos := m.Positions
	if len(pos) > 0 {
		st.bounds.Min, st.bounds.Max = pos[0], pos[0]
		for _, p := range pos[1:] {
			st.bounds = st.bounds.ExpandPoint(p)
		}
	}
	tc := triCountOfMesh(m)
	for t := range tc {
		i0, i1, i2 := triVertices(m, t)
		if int(i0) >= len(pos) || int(i1) >= len(pos) || int(i2) >= len(pos) {
			continue
		}
		p0, p1, p2 := pos[i0], pos[i1], pos[i2]
		st.localArea += float64(p1.Sub(p0).Cross(p2.Sub(p0)).Len()) * 0.5
	}
	return st
}

func finiteVec3(v math3d.Vec3) bool {
	return finite(v.X) && finite(v.Y) && finite(v.Z)
}

func finiteAABB(b math3d.AABB) bool {
	return finiteVec3(b.Min) && finiteVec3(b.Max) &&
		b.Min.X <= b.Max.X && b.Min.Y <= b.Max.Y && b.Min.Z <= b.Max.Z
}

// buildInstancedMeshSampleTris selects up to 2 largest-area triangles per 8x8x8 local cell and
// 6 signed dominant normal axes so heavily-instanced high-poly prototypes stay O(1) in Pass 2.
func buildInstancedMeshSampleTris(m Mesh, bounds math3d.AABB) []uint32 {
	const gridRes = 8
	const numBuckets = gridRes * gridRes * gridRes * 6
	var bestArea [numBuckets][2]float32
	var bestTri [numBuckets][2]uint32
	var bestCnt [numBuckets]uint8

	spanX := bounds.Max.X - bounds.Min.X
	spanY := bounds.Max.Y - bounds.Min.Y
	spanZ := bounds.Max.Z - bounds.Min.Z
	invX, invY, invZ := float32(0), float32(0), float32(0)
	if spanX > 1e-6 {
		invX = float32(gridRes) / spanX
	}
	if spanY > 1e-6 {
		invY = float32(gridRes) / spanY
	}
	if spanZ > 1e-6 {
		invZ = float32(gridRes) / spanZ
	}

	pos := m.Positions
	tc := triCountOfMesh(m)
	for t := range tc {
		i0, i1, i2 := triVertices(m, t)
		if int(i0) >= len(pos) || int(i1) >= len(pos) || int(i2) >= len(pos) {
			continue
		}
		p0, p1, p2 := pos[i0], pos[i1], pos[i2]
		fn := p1.Sub(p0).Cross(p2.Sub(p0))
		lsq := fn.LenSq()
		if lsq < 1e-14 || !finite(lsq) {
			continue
		}
		area := float32(math.Sqrt(float64(lsq))) * 0.5
		ax := math.Abs(float64(fn.X))
		ay := math.Abs(float64(fn.Y))
		az := math.Abs(float64(fn.Z))
		axis := 0
		if ax >= ay && ax >= az {
			if fn.X < 0 {
				axis = 1
			}
		} else if ay >= az {
			axis = 2
			if fn.Y < 0 {
				axis = 3
			}
		} else {
			axis = 4
			if fn.Z < 0 {
				axis = 5
			}
		}

		cx := (p0.X + p1.X + p2.X) * (1.0 / 3.0)
		cy := (p0.Y + p1.Y + p2.Y) * (1.0 / 3.0)
		cz := (p0.Z + p1.Z + p2.Z) * (1.0 / 3.0)
		gx := min(max(int((cx-bounds.Min.X)*invX), 0), gridRes-1)
		gy := min(max(int((cy-bounds.Min.Y)*invY), 0), gridRes-1)
		gz := min(max(int((cz-bounds.Min.Z)*invZ), 0), gridRes-1)
		b := ((gx*gridRes+gy)*gridRes+gz)*6 + axis

		cnt := bestCnt[b]
		if cnt == 0 {
			bestTri[b][0] = uint32(t)
			bestArea[b][0] = area
			bestCnt[b] = 1
		} else if cnt == 1 {
			bestTri[b][1] = uint32(t)
			bestArea[b][1] = area
			bestCnt[b] = 2
		} else if area > bestArea[b][0] || area > bestArea[b][1] {
			if bestArea[b][0] <= bestArea[b][1] {
				bestTri[b][0] = uint32(t)
				bestArea[b][0] = area
			} else {
				bestTri[b][1] = uint32(t)
				bestArea[b][1] = area
			}
		}
	}

	out := make([]uint32, 0, 512)
	for b := range numBuckets {
		c := int(bestCnt[b])
		for k := range c {
			out = append(out, bestTri[b][k])
		}
	}
	return out
}

func inferCrossMaterialDepthLayers(sources []StaticBatchSource, slots []StaticPaletteSlot, opts CoplanarResolveOptions) {
	numSlots := len(slots)
	slotArea := make([]float64, numSlots)
	slotVol := make([]float64, numSlots)
	slotAlphaMask := make([]bool, numSlots)

	type srcBounds struct {
		box    math3d.AABB
		active bool
	}
	sBounds := make([]srcBounds, len(sources))
	planeTol := opts.PlaneTolerance

	// Pre-pass: keep voxelSlots strictly <=8-voxel and collect largeTris directly in Pass 1.
	const voxXZ = 8.0
	const voxY = 4.0
	const smallSpanXZ = 24.0
	const smallSpanY = 12.0
	const hugeGridXZ = 512.0
	const globalSpanXZ = 4096.0
	type voxKey [3]int32
	voxelSlots := make(map[voxKey]uint32, 16384)
	largeOverlap64 := make(map[voxKey]uint32, 2048)
	const multiSlotSentinel = ^uint32(0)

	markMap := func(m map[voxKey]uint32, vk voxKey, tag uint32) {
		cur, exists := m[vk]
		if !exists {
			m[vk] = tag
		} else if cur != tag {
			m[vk] = multiSlotSentinel
		}
	}

	var largeTris []worldTri3D
	largeCountBySlot := make(map[uint16]int, 32)
	hasGlobalLarge := false
	globalSlotTag := uint32(0)
	globalLargeBox := math3d.AABB{
		Min: math3d.Vec3{X: math.MaxFloat32, Y: math.MaxFloat32, Z: math.MaxFloat32},
		Max: math3d.Vec3{X: -math.MaxFloat32, Y: -math.MaxFloat32, Z: -math.MaxFloat32},
	}

	type xzKey [2]int32
	type ySpan struct {
		minY, maxY float32
		tag        uint32
	}
	globalSectorY := make(map[xzKey]ySpan, 256)

	addLargeTri := func(wt worldTri3D) {
		if largeCountBySlot[wt.slot] >= 16384 {
			return
		}
		largeCountBySlot[wt.slot]++
		largeTris = append(largeTris, wt)
		tag := uint32(wt.slot) + 1

		mergeGlobal := func() {
			if wt.box.Max.X-wt.box.Min.X <= 65536 && wt.box.Max.Z-wt.box.Min.Z <= 65536 {
				sx0 := int32(math.Floor(float64(wt.box.Min.X)/voxXZ)) >> 6
				sx1 := int32(math.Floor(float64(wt.box.Max.X)/voxXZ)) >> 6
				sz0 := int32(math.Floor(float64(wt.box.Min.Z)/voxXZ)) >> 6
				sz1 := int32(math.Floor(float64(wt.box.Max.Z)/voxXZ)) >> 6
				if int64(sx1-sx0+1)*int64(sz1-sz0+1) <= 4096 {
					for sz := sz0; sz <= sz1; sz++ {
						for sx := sx0; sx <= sx1; sx++ {
							k := xzKey{sx, sz}
							sp, ok := globalSectorY[k]
							if !ok {
								globalSectorY[k] = ySpan{minY: wt.box.Min.Y, maxY: wt.box.Max.Y, tag: tag}
							} else {
								if wt.box.Min.Y < sp.minY {
									sp.minY = wt.box.Min.Y
								}
								if wt.box.Max.Y > sp.maxY {
									sp.maxY = wt.box.Max.Y
								}
								if sp.tag != tag {
									sp.tag = multiSlotSentinel
								}
								globalSectorY[k] = sp
							}
						}
					}
					return
				}
			}
			if !hasGlobalLarge {
				hasGlobalLarge = true
				globalLargeBox = wt.box
				globalSlotTag = tag
				return
			}
			globalLargeBox = globalLargeBox.Union(wt.box)
			if globalSlotTag != tag {
				globalSlotTag = multiSlotSentinel
			}
		}

		if wt.box.Max.X-wt.box.Min.X > globalSpanXZ || wt.box.Max.Z-wt.box.Min.Z > globalSpanXZ {
			mergeGlobal()
			return
		}
		cx0 := int32(math.Floor(float64(wt.box.Min.X)/voxXZ)) >> 2
		cx1 := int32(math.Floor(float64(wt.box.Max.X)/voxXZ)) >> 2
		cy0 := int32(math.Floor(float64(wt.box.Min.Y) / voxY))
		cy1 := int32(math.Floor(float64(wt.box.Max.Y) / voxY))
		cz0 := int32(math.Floor(float64(wt.box.Min.Z)/voxXZ)) >> 2
		cz1 := int32(math.Floor(float64(wt.box.Max.Z)/voxXZ)) >> 2
		if int64(cx1-cx0+1)*int64(cy1-cy0+1)*int64(cz1-cz0+1) > 1024 {
			mergeGlobal()
			return
		}
		for cz := cz0; cz <= cz1; cz++ {
			for cy := cy0; cy <= cy1; cy++ {
				for cx := cx0; cx <= cx1; cx++ {
					markMap(largeOverlap64, voxKey{cx, cy, cz}, tag)
				}
			}
		}
	}

	meshStatsCache := make(map[coplanarMeshKey]meshLocalStats, 256)
	meshInstCount := make(map[coplanarMeshKey]int, 256)
	instSampleCache := make(map[coplanarMeshKey][]uint32, 64)

	for i := range sources {
		src := &sources[i]
		if src.Pipeline == StaticPipeAlphaBlend || src.Pipeline == StaticPipeAdditive {
			continue
		}
		slot := int(src.MaterialSlot)
		if slot < 0 || slot >= numSlots || triCountOfMesh(src.Mesh) == 0 {
			continue
		}
		meshInstCount[makeCoplanarMeshKey(src.Mesh)]++
	}

	getSampleTris := func(mk coplanarMeshKey, m Mesh, bounds math3d.AABB, tc int) []uint32 {
		if meshInstCount[mk] < 4 || tc <= 256 {
			return nil
		}
		if s, ok := instSampleCache[mk]; ok {
			return s
		}
		s := buildInstancedMeshSampleTris(m, bounds)
		instSampleCache[mk] = s
		return s
	}

	for i := range sources {
		src := &sources[i]
		if src.Pipeline == StaticPipeAlphaBlend || src.Pipeline == StaticPipeAdditive {
			continue
		}
		slot := int(src.MaterialSlot)
		if slot < 0 || slot >= numSlots || triCountOfMesh(src.Mesh) == 0 {
			continue
		}
		if src.Pipeline == StaticPipeAlphaMask {
			slotAlphaMask[slot] = true
		}

		world := src.World
		if world == (math3d.Mat4{}) {
			world = math3d.Mat4Identity()
		}
		mk := makeCoplanarMeshKey(src.Mesh)
		st, ok := meshStatsCache[mk]
		if !ok {
			st = computeMeshLocalStats(src.Mesh)
			meshStatsCache[mk] = st
		}
		lb := src.LocalBounds
		if lb == (math3d.AABB{}) || lb.Empty() {
			lb = st.bounds
		}
		wb := transformAABBMat4(world, lb)
		pad := math3d.Vec3{X: planeTol, Y: planeTol, Z: planeTol}
		wb.Min = wb.Min.Sub(pad)
		wb.Max = wb.Max.Add(pad)
		if !finiteAABB(wb) {
			continue
		}
		sBounds[i] = srcBounds{box: wb, active: true}

		dx := float64(wb.Max.X - wb.Min.X)
		dy := float64(wb.Max.Y - wb.Min.Y)
		dz := float64(wb.Max.Z - wb.Min.Z)
		slotVol[slot] += dx * dy * dz

		c0 := math3d.Vec3{X: world[0], Y: world[1], Z: world[2]}
		c1 := math3d.Vec3{X: world[4], Y: world[5], Z: world[6]}
		c2 := math3d.Vec3{X: world[8], Y: world[9], Z: world[10]}
		areaScale := (float64(c0.Cross(c1).Len()) + float64(c1.Cross(c2).Len()) + float64(c2.Cross(c0).Len())) / 3.0
		slotArea[slot] += st.localArea * areaScale

		vx0 := int32(math.Floor(float64(wb.Min.X) / voxXZ))
		vx1 := int32(math.Floor(float64(wb.Max.X) / voxXZ))
		vy0 := int32(math.Floor(float64(wb.Min.Y) / voxY))
		vy1 := int32(math.Floor(float64(wb.Max.Y) / voxY))
		vz0 := int32(math.Floor(float64(wb.Min.Z) / voxXZ))
		vz1 := int32(math.Floor(float64(wb.Max.Z) / voxXZ))
		voxCount := int64(vx1-vx0+1) * int64(vy1-vy0+1) * int64(vz1-vz0+1)
		tag := uint32(slot) + 1

		if dx <= smallSpanXZ && dy <= smallSpanY && dz <= smallSpanXZ && voxCount > 0 && voxCount <= 27 {
			for vz := vz0; vz <= vz1; vz++ {
				for vy := vy0; vy <= vy1; vy++ {
					for vx := vx0; vx <= vx1; vx++ {
						markMap(voxelSlots, voxKey{vx, vy, vz}, tag)
					}
				}
			}
			continue
		}

		// Medium or wide source: classify each triangle as small (<=27 voxels in voxelSlots) or large (largeTris).
		pos := src.Mesh.Positions
		tc := triCountOfMesh(src.Mesh)
		sampleTris := getSampleTris(mk, src.Mesh, st.bounds, tc)
		triIterCount := tc
		if sampleTris != nil {
			triIterCount = len(sampleTris)
		}
		for tiIter := range triIterCount {
			t := tiIter
			if sampleTris != nil {
				t = int(sampleTris[tiIter])
			}
			i0, i1, i2 := triVertices(src.Mesh, t)
			if int(i0) >= len(pos) || int(i1) >= len(pos) || int(i2) >= len(pos) {
				continue
			}
			wp0 := world.TransformPoint(pos[i0])
			wp1 := world.TransformPoint(pos[i1])
			wp2 := world.TransformPoint(pos[i2])
			if !finiteVec3(wp0) || !finiteVec3(wp1) || !finiteVec3(wp2) {
				continue
			}
			fn := wp1.Sub(wp0).Cross(wp2.Sub(wp0))
			lsq := fn.LenSq()
			if lsq < 1e-10 {
				continue
			}
			tbox := math3d.AABB{
				Min: math3d.Vec3{
					X: min(wp0.X, min(wp1.X, wp2.X)) - planeTol,
					Y: min(wp0.Y, min(wp1.Y, wp2.Y)) - planeTol,
					Z: min(wp0.Z, min(wp1.Z, wp2.Z)) - planeTol,
				},
				Max: math3d.Vec3{
					X: max(wp0.X, max(wp1.X, wp2.X)) + planeTol,
					Y: max(wp0.Y, max(wp1.Y, wp2.Y)) + planeTol,
					Z: max(wp0.Z, max(wp1.Z, wp2.Z)) + planeTol,
				},
			}
			tx0 := int32(math.Floor(float64(tbox.Min.X) / voxXZ))
			tx1 := int32(math.Floor(float64(tbox.Max.X) / voxXZ))
			ty0 := int32(math.Floor(float64(tbox.Min.Y) / voxY))
			ty1 := int32(math.Floor(float64(tbox.Max.Y) / voxY))
			tz0 := int32(math.Floor(float64(tbox.Min.Z) / voxXZ))
			tz1 := int32(math.Floor(float64(tbox.Max.Z) / voxXZ))
			tVoxCount := int64(tx1-tx0+1) * int64(ty1-ty0+1) * int64(tz1-tz0+1)
			if tbox.Max.X-tbox.Min.X > smallSpanXZ || tbox.Max.Y-tbox.Min.Y > smallSpanY || tbox.Max.Z-tbox.Min.Z > smallSpanXZ || tVoxCount > 27 {
				l := float32(math.Sqrt(float64(lsq)))
				addLargeTri(worldTri3D{
					slot: uint16(slot),
					p:    [3]math3d.Vec3{wp0, wp1, wp2},
					c:    wp0.Add(wp1).Add(wp2).Scale(1.0 / 3.0),
					n:    fn.Scale(1.0 / l),
					area: l * 0.5,
					box:  tbox,
				})
				continue
			}
			for vz := tz0; vz <= tz1; vz++ {
				for vy := ty0; vy <= ty1; vy++ {
					for vx := tx0; vx <= tx1; vx++ {
						markMap(voxelSlots, voxKey{vx, vy, vz}, tag)
					}
				}
			}
		}
	}

	voxelNeedsSmallSample := func(vk voxKey, yMin, yMax float32, tag uint32) bool {
		if voxelSlots[vk] == multiSlotSentinel {
			return true
		}
		if v32 := largeOverlap64[voxKey{vk[0] >> 2, vk[1], vk[2] >> 2}]; v32 != 0 && v32 != tag {
			return true
		}
		if sp, ok := globalSectorY[xzKey{vk[0] >> 6, vk[2] >> 6}]; ok && sp.tag != tag &&
			yMax >= sp.minY && yMin <= sp.maxY {
			return true
		}
		if hasGlobalLarge && globalSlotTag != tag &&
			yMax >= globalLargeBox.Min.Y && yMin <= globalLargeBox.Max.Y {
			return true
		}
		return false
	}

	// Pass 2: Index only small (<=27-voxel) triangles inside genuinely multi-slot or large-overlapped voxels.
	var arena []worldTri3D
	triGrid := make(map[slotCell3DKey]triArenaBucket, 4096)
	cellSlotHead := make(map[voxKey]int32, 2048)
	var cellSlotVal []uint16
	var cellSlotNext []int32

	for i := range sources {
		if !sBounds[i].active {
			continue
		}
		src := &sources[i]
		slot := src.MaterialSlot
		wb := sBounds[i].box
		vx0 := int32(math.Floor(float64(wb.Min.X) / voxXZ))
		vx1 := int32(math.Floor(float64(wb.Max.X) / voxXZ))
		vy0 := int32(math.Floor(float64(wb.Min.Y) / voxY))
		vy1 := int32(math.Floor(float64(wb.Max.Y) / voxY))
		vz0 := int32(math.Floor(float64(wb.Min.Z) / voxXZ))
		vz1 := int32(math.Floor(float64(wb.Max.Z) / voxXZ))
		voxCount := int64(vx1-vx0+1) * int64(vy1-vy0+1) * int64(vz1-vz0+1)
		tag := uint32(slot) + 1

		useActiveVox := voxCount > 0 && voxCount <= 64
		var activeVox [64]bool
		remainingActive := 0
		var nx, ny int32
		if useActiveVox {
			nx = vx1 - vx0 + 1
			ny = vy1 - vy0 + 1
			for vz := vz0; vz <= vz1; vz++ {
				for vy := vy0; vy <= vy1; vy++ {
					yCellMin := max(wb.Min.Y, float32(vy)*voxY)
					yCellMax := min(wb.Max.Y, float32(vy+1)*voxY)
					for vx := vx0; vx <= vx1; vx++ {
						vk := voxKey{vx, vy, vz}
						if !voxelNeedsSmallSample(vk, yCellMin, yCellMax, tag) {
							continue
						}
						if triGrid[slotCell3DKey{slot: slot, cx: vx, cy: vy, cz: vz}].total >= 12 {
							continue
						}
						vIdx := int((vz-vz0)*ny*nx + (vy-vy0)*nx + (vx - vx0))
						activeVox[vIdx] = true
						remainingActive++
					}
				}
			}
			if remainingActive == 0 {
				continue
			}
		}

		world := src.World
		if world == (math3d.Mat4{}) {
			world = math3d.Mat4Identity()
		}
		pos := src.Mesh.Positions
		tc := triCountOfMesh(src.Mesh)
		mk := makeCoplanarMeshKey(src.Mesh)
		sampleTris := getSampleTris(mk, src.Mesh, meshStatsCache[mk].bounds, tc)
		triIterCount := tc
		if sampleTris != nil {
			triIterCount = len(sampleTris)
		}

		for tiIter := range triIterCount {
			t := tiIter
			if sampleTris != nil {
				t = int(sampleTris[tiIter])
			}
			i0, i1, i2 := triVertices(src.Mesh, t)
			if int(i0) >= len(pos) || int(i1) >= len(pos) || int(i2) >= len(pos) {
				continue
			}
			wp0 := world.TransformPoint(pos[i0])
			wp1 := world.TransformPoint(pos[i1])
			wp2 := world.TransformPoint(pos[i2])
			if !finiteVec3(wp0) || !finiteVec3(wp1) || !finiteVec3(wp2) {
				continue
			}
			fn := wp1.Sub(wp0).Cross(wp2.Sub(wp0))
			lsq := fn.LenSq()
			if lsq < 1e-10 {
				continue
			}
			tbox := math3d.AABB{
				Min: math3d.Vec3{
					X: min(wp0.X, min(wp1.X, wp2.X)) - planeTol,
					Y: min(wp0.Y, min(wp1.Y, wp2.Y)) - planeTol,
					Z: min(wp0.Z, min(wp1.Z, wp2.Z)) - planeTol,
				},
				Max: math3d.Vec3{
					X: max(wp0.X, max(wp1.X, wp2.X)) + planeTol,
					Y: max(wp0.Y, max(wp1.Y, wp2.Y)) + planeTol,
					Z: max(wp0.Z, max(wp1.Z, wp2.Z)) + planeTol,
				},
			}
			tx0 := int32(math.Floor(float64(tbox.Min.X) / voxXZ))
			tx1 := int32(math.Floor(float64(tbox.Max.X) / voxXZ))
			ty0 := int32(math.Floor(float64(tbox.Min.Y) / voxY))
			ty1 := int32(math.Floor(float64(tbox.Max.Y) / voxY))
			tz0 := int32(math.Floor(float64(tbox.Min.Z) / voxXZ))
			tz1 := int32(math.Floor(float64(tbox.Max.Z) / voxXZ))
			tVoxCount := int64(tx1-tx0+1) * int64(ty1-ty0+1) * int64(tz1-tz0+1)
			if tbox.Max.X-tbox.Min.X > smallSpanXZ || tbox.Max.Y-tbox.Min.Y > smallSpanY || tbox.Max.Z-tbox.Min.Z > smallSpanXZ || tVoxCount > 27 {
				continue
			}

			l := float32(math.Sqrt(float64(lsq)))
			wt := worldTri3D{
				slot: slot,
				p:    [3]math3d.Vec3{wp0, wp1, wp2},
				c:    wp0.Add(wp1).Add(wp2).Scale(1.0 / 3.0),
				n:    fn.Scale(1.0 / l),
				area: l * 0.5,
				box:  tbox,
			}

			ax := dominantAxis6(wt.n)
			if useActiveVox {
				cx0, cx1 := max(tx0, vx0), min(tx1, vx1)
				cy0, cy1 := max(ty0, vy0), min(ty1, vy1)
				cz0, cz1 := max(tz0, vz0), min(tz1, vz1)
				aIdx := ^uint32(0)
				for vz := cz0; vz <= cz1; vz++ {
					for vy := cy0; vy <= cy1; vy++ {
						for vx := cx0; vx <= cx1; vx++ {
							vIdx := int((vz-vz0)*ny*nx + (vy-vy0)*nx + (vx - vx0))
							if !activeVox[vIdx] {
								continue
							}
							sk := slotCell3DKey{slot: slot, cx: vx, cy: vy, cz: vz}
							bkt := triGrid[sk]
							c := int(bkt.count[ax])
							dstSlot := c
							if c >= 2 {
								a0 := arena[bkt.idx[ax][0]].area
								a1 := arena[bkt.idx[ax][1]].area
								minK, minA := 0, a0
								if a1 < a0 {
									minK, minA = 1, a1
								}
								if wt.area <= minA {
									continue
								}
								dstSlot = minK
							}
							if aIdx == ^uint32(0) {
								aIdx = uint32(len(arena))
								arena = append(arena, wt)
							}
							vk := voxKey{vx, vy, vz}
							if bkt.total == 0 {
								cellSlotVal = append(cellSlotVal, slot)
								cellSlotNext = append(cellSlotNext, cellSlotHead[vk]-1)
								cellSlotHead[vk] = int32(len(cellSlotVal))
							}
							bkt.idx[ax][dstSlot] = aIdx
							if c < 2 {
								bkt.count[ax] = uint8(c + 1)
								bkt.total++
							}
							triGrid[sk] = bkt
							if bkt.total >= 12 {
								activeVox[vIdx] = false
								remainingActive--
							}
						}
					}
				}
				if remainingActive == 0 {
					break
				}
				continue
			}

			aIdx := ^uint32(0)
			for vz := tz0; vz <= tz1; vz++ {
				for vy := ty0; vy <= ty1; vy++ {
					for vx := tx0; vx <= tx1; vx++ {
						vk := voxKey{vx, vy, vz}
						if !voxelNeedsSmallSample(vk, tbox.Min.Y, tbox.Max.Y, tag) {
							continue
						}
						sk := slotCell3DKey{slot: slot, cx: vx, cy: vy, cz: vz}
						bkt := triGrid[sk]
						c := int(bkt.count[ax])
						dstSlot := c
						if c >= 2 {
							a0 := arena[bkt.idx[ax][0]].area
							a1 := arena[bkt.idx[ax][1]].area
							minK, minA := 0, a0
							if a1 < a0 {
								minK, minA = 1, a1
							}
							if wt.area <= minA {
								continue
							}
							dstSlot = minK
						}
						if aIdx == ^uint32(0) {
							aIdx = uint32(len(arena))
							arena = append(arena, wt)
						}
						if bkt.total == 0 {
							cellSlotVal = append(cellSlotVal, slot)
							cellSlotNext = append(cellSlotNext, cellSlotHead[vk]-1)
							cellSlotHead[vk] = int32(len(cellSlotVal))
						}
						bkt.idx[ax][dstSlot] = aIdx
						if c < 2 {
							bkt.count[ax] = uint8(c + 1)
							bkt.total++
						}
						triGrid[sk] = bkt
					}
				}
			}
		}
	}

	type slotPair struct{ a, b uint16 }
	confirmed := make(map[slotPair]bool, 64)
	confirmPair := func(a, b uint16) {
		if a == b {
			return
		}
		if a > b {
			a, b = b, a
		}
		confirmed[slotPair{a: a, b: b}] = true
	}
	isConfirmed := func(a, b uint16) bool {
		if a == b {
			return true
		}
		if a > b {
			a, b = b, a
		}
		return confirmed[slotPair{a: a, b: b}]
	}

	testSmallPair := func(a, b *worldTri3D) {
		if isConfirmed(a.slot, b.slot) {
			return
		}
		if math.Abs(float64(a.n.Dot(b.n))) < 0.990 {
			return
		}
		if a.box.Max.X < b.box.Min.X || b.box.Max.X < a.box.Min.X ||
			a.box.Max.Y < b.box.Min.Y || b.box.Max.Y < a.box.Min.Y ||
			a.box.Max.Z < b.box.Min.Z || b.box.Max.Z < a.box.Min.Z {
			return
		}
		if math.Abs(float64(a.n.Dot(b.c.Sub(a.c)))) > float64(planeTol) ||
			math.Abs(float64(b.n.Dot(a.c.Sub(b.c)))) > float64(planeTol) {
			return
		}
		h, u := tangentBasis(a.n)
		uvA := [3][2]float32{
			{a.p[0].Dot(h), a.p[0].Dot(u)},
			{a.p[1].Dot(h), a.p[1].Dot(u)},
			{a.p[2].Dot(h), a.p[2].Dot(u)},
		}
		uvB := [3][2]float32{
			{b.p[0].Dot(h), b.p[0].Dot(u)},
			{b.p[1].Dot(h), b.p[1].Dot(u)},
			{b.p[2].Dot(h), b.p[2].Dot(u)},
		}
		thresh := max(0.01*min(a.area, b.area), 1e-5)
		if clippedArea2D(uvA, uvB) > thresh {
			confirmPair(a.slot, b.slot)
		}
	}

	// Test small-vs-small inside every multi-slot 3D voxel.
	var slotScratch []uint16
	for cc, headPlus1 := range cellSlotHead {
		slotScratch = slotScratch[:0]
		for s := headPlus1 - 1; s >= 0; s = cellSlotNext[s] {
			slotScratch = append(slotScratch, cellSlotVal[s])
		}
		if len(slotScratch) < 2 {
			continue
		}
		for ia := 0; ia < len(slotScratch); ia++ {
			sa := slotScratch[ia]
			bktA := triGrid[slotCell3DKey{slot: sa, cx: cc[0], cy: cc[1], cz: cc[2]}]
			for ib := ia + 1; ib < len(slotScratch); ib++ {
				sb := slotScratch[ib]
				if isConfirmed(sa, sb) {
					continue
				}
				bktB := triGrid[slotCell3DKey{slot: sb, cx: cc[0], cy: cc[1], cz: cc[2]}]
				for axA := range 6 {
					cA := bktA.count[axA]
					if cA == 0 {
						continue
					}
					for axB := range 6 {
						cB := bktB.count[axB]
						if cB == 0 {
							continue
						}
						for i := uint8(0); i < cA; i++ {
							for j := uint8(0); j < cB; j++ {
								testSmallPair(&arena[bktA.idx[axA][i]], &arena[bktB.idx[axB][j]])
								if isConfirmed(sa, sb) {
									break
								}
							}
							if isConfirmed(sa, sb) {
								break
							}
						}
						if isConfirmed(sa, sb) {
							break
						}
					}
					if isConfirmed(sa, sb) {
						break
					}
				}
			}
		}
	}

	// Test large-vs-small (vertex-to-plane distance against large triangle's plane so km-wide
	// terrain triangles match decals accurately regardless of centroid separation) and large-vs-large.
	testLargeVsSmall := func(la, tb *worldTri3D) {
		if isConfirmed(la.slot, tb.slot) {
			return
		}
		if la.box.Max.X < tb.box.Min.X || tb.box.Max.X < la.box.Min.X ||
			la.box.Max.Y < tb.box.Min.Y || tb.box.Max.Y < la.box.Min.Y ||
			la.box.Max.Z < tb.box.Min.Z || tb.box.Max.Z < la.box.Min.Z {
			return
		}
		if math.Abs(float64(la.n.Dot(tb.n))) < 0.990 {
			return
		}
		tol := float64(planeTol)
		if math.Abs(float64(la.n.Dot(tb.p[0].Sub(la.p[0])))) > tol ||
			math.Abs(float64(la.n.Dot(tb.p[1].Sub(la.p[0])))) > tol ||
			math.Abs(float64(la.n.Dot(tb.p[2].Sub(la.p[0])))) > tol {
			return
		}
		h, u := tangentBasis(la.n)
		uvA := [3][2]float32{
			{la.p[0].Dot(h), la.p[0].Dot(u)},
			{la.p[1].Dot(h), la.p[1].Dot(u)},
			{la.p[2].Dot(h), la.p[2].Dot(u)},
		}
		uvB := [3][2]float32{
			{tb.p[0].Dot(h), tb.p[0].Dot(u)},
			{tb.p[1].Dot(h), tb.p[1].Dot(u)},
			{tb.p[2].Dot(h), tb.p[2].Dot(u)},
		}
		thresh := max(0.01*min(la.area, tb.area), 1e-5)
		if clippedArea2D(uvA, uvB) > thresh {
			confirmPair(la.slot, tb.slot)
		}
	}

	type largeSlotBucket struct {
		total uint8
		count [6]uint8
		idx   [6][2]uint32
	}
	addToLargeBucket := func(b *largeSlotBucket, ax int, triIdx uint32) bool {
		wasEmpty := b.total == 0
		c := b.count[ax]
		if c < 2 {
			b.idx[ax][c] = triIdx
			b.count[ax] = c + 1
			b.total++
		} else {
			aNew := largeTris[triIdx].area
			a0 := largeTris[b.idx[ax][0]].area
			a1 := largeTris[b.idx[ax][1]].area
			if a0 <= a1 {
				if aNew > a0 {
					b.idx[ax][0] = triIdx
				}
			} else if aNew > a1 {
				b.idx[ax][1] = triIdx
			}
		}
		return wasEmpty
	}

	globalBuckets := make(map[uint16]largeSlotBucket, 8)
	var globalSlots []uint16

	midGrid := make(map[slotCell3DKey]largeSlotBucket, 128)
	midHead := make(map[voxKey]int32, 64)
	var midSlotVal []uint16
	var midSlotNext []int32

	coarseGrid := make(map[slotCell3DKey]largeSlotBucket, 1024)
	coarseHead := make(map[voxKey]int32, 512)
	var coarseSlotVal []uint16
	var coarseSlotNext []int32

	addGlobalLarge := func(slot uint16, ax int, triIdx uint32) {
		b := globalBuckets[slot]
		if addToLargeBucket(&b, ax, triIdx) {
			globalSlots = append(globalSlots, slot)
		}
		globalBuckets[slot] = b
	}
	addMidLarge := func(slot uint16, ax int, triIdx uint32, lb math3d.AABB) {
		hx0 := int32(math.Floor(float64(lb.Min.X)/voxXZ)) >> 6
		hx1 := int32(math.Floor(float64(lb.Max.X)/voxXZ)) >> 6
		hy0 := int32(math.Floor(float64(lb.Min.Y)/voxY)) >> 4
		hy1 := int32(math.Floor(float64(lb.Max.Y)/voxY)) >> 4
		hz0 := int32(math.Floor(float64(lb.Min.Z)/voxXZ)) >> 6
		hz1 := int32(math.Floor(float64(lb.Max.Z)/voxXZ)) >> 6
		if int64(hx1-hx0+1)*int64(hy1-hy0+1)*int64(hz1-hz0+1) > 64 {
			addGlobalLarge(slot, ax, triIdx)
			return
		}
		for hz := hz0; hz <= hz1; hz++ {
			for hy := hy0; hy <= hy1; hy++ {
				for hx := hx0; hx <= hx1; hx++ {
					sk := slotCell3DKey{slot: slot, cx: hx, cy: hy, cz: hz}
					b := midGrid[sk]
					if addToLargeBucket(&b, ax, triIdx) {
						hk := voxKey{hx, hy, hz}
						midSlotVal = append(midSlotVal, slot)
						midSlotNext = append(midSlotNext, midHead[hk]-1)
						midHead[hk] = int32(len(midSlotVal))
					}
					midGrid[sk] = b
				}
			}
		}
	}

	for i := range largeTris {
		lt := &largeTris[i]
		lb := lt.box
		ax := dominantAxis6(lt.n)
		ldx := lb.Max.X - lb.Min.X
		ldz := lb.Max.Z - lb.Min.Z
		if ldx > globalSpanXZ || ldz > globalSpanXZ {
			addGlobalLarge(lt.slot, ax, uint32(i))
			continue
		}
		if ldx > hugeGridXZ || ldz > hugeGridXZ {
			addMidLarge(lt.slot, ax, uint32(i), lb)
			continue
		}
		cx0 := int32(math.Floor(float64(lb.Min.X)/voxXZ)) >> 3
		cx1 := int32(math.Floor(float64(lb.Max.X)/voxXZ)) >> 3
		cy0 := int32(math.Floor(float64(lb.Min.Y)/voxY)) >> 2
		cy1 := int32(math.Floor(float64(lb.Max.Y)/voxY)) >> 2
		cz0 := int32(math.Floor(float64(lb.Min.Z)/voxXZ)) >> 3
		cz1 := int32(math.Floor(float64(lb.Max.Z)/voxXZ)) >> 3
		if int64(cx1-cx0+1)*int64(cy1-cy0+1)*int64(cz1-cz0+1) > 64 {
			addMidLarge(lt.slot, ax, uint32(i), lb)
			continue
		}
		for cz := cz0; cz <= cz1; cz++ {
			for cy := cy0; cy <= cy1; cy++ {
				for cx := cx0; cx <= cx1; cx++ {
					sk := slotCell3DKey{slot: lt.slot, cx: cx, cy: cy, cz: cz}
					b := coarseGrid[sk]
					if addToLargeBucket(&b, ax, uint32(i)) {
						ck := voxKey{cx, cy, cz}
						coarseSlotVal = append(coarseSlotVal, lt.slot)
						coarseSlotNext = append(coarseSlotNext, coarseHead[ck]-1)
						coarseHead[ck] = int32(len(coarseSlotVal))
					}
					coarseGrid[sk] = b
				}
			}
		}
	}

	testBucketVsTri := func(sa uint16, ba *largeSlotBucket, tb *worldTri3D) {
		if isConfirmed(sa, tb.slot) {
			return
		}
		for axA := range 6 {
			cA := int(ba.count[axA])
			for kA := range cA {
				la := &largeTris[ba.idx[axA][kA]]
				if la.area >= tb.area {
					testLargeVsSmall(la, tb)
				} else {
					testLargeVsSmall(tb, la)
				}
				if isConfirmed(sa, tb.slot) {
					return
				}
			}
		}
	}
	testBucketVsBucket := func(sa, sb uint16, ba, bb *largeSlotBucket) {
		if isConfirmed(sa, sb) {
			return
		}
		for axA := range 6 {
			cA := int(ba.count[axA])
			if cA == 0 {
				continue
			}
			for axB := range 6 {
				cB := int(bb.count[axB])
				if cB == 0 {
					continue
				}
				for kA := range cA {
					la := &largeTris[ba.idx[axA][kA]]
					for kB := range cB {
						lb := &largeTris[bb.idx[axB][kB]]
						if la.area >= lb.area {
							testLargeVsSmall(la, lb)
						} else {
							testLargeVsSmall(lb, la)
						}
						if isConfirmed(sa, sb) {
							return
						}
					}
				}
			}
		}
	}

	// Global-vs-All
	for ia := 0; ia < len(globalSlots); ia++ {
		sa := globalSlots[ia]
		bktA := globalBuckets[sa]
		for ib := ia + 1; ib < len(globalSlots); ib++ {
			sb := globalSlots[ib]
			bktB := globalBuckets[sb]
			testBucketVsBucket(sa, sb, &bktA, &bktB)
		}
	}
	if len(globalSlots) > 0 {
		for _, gs := range globalSlots {
			gb := globalBuckets[gs]
			for i := range largeTris {
				tb := &largeTris[i]
				if !isConfirmed(gs, tb.slot) {
					testBucketVsTri(gs, &gb, tb)
				}
			}
		}
	}

	// Mid-vs-Mid
	for hk, headPlus1 := range midHead {
		slotScratch = slotScratch[:0]
		for s := headPlus1 - 1; s >= 0; s = midSlotNext[s] {
			slotScratch = append(slotScratch, midSlotVal[s])
		}
		if len(slotScratch) < 2 {
			continue
		}
		for ia := 0; ia < len(slotScratch); ia++ {
			sa := slotScratch[ia]
			bktA := midGrid[slotCell3DKey{slot: sa, cx: hk[0], cy: hk[1], cz: hk[2]}]
			for ib := ia + 1; ib < len(slotScratch); ib++ {
				sb := slotScratch[ib]
				if isConfirmed(sa, sb) {
					continue
				}
				bktB := midGrid[slotCell3DKey{slot: sb, cx: hk[0], cy: hk[1], cz: hk[2]}]
				testBucketVsBucket(sa, sb, &bktA, &bktB)
			}
		}
	}

	// Coarse-vs-Coarse and Mid-vs-Coarse
	var midScratch []uint16
	for ck, headPlus1 := range coarseHead {
		slotScratch = slotScratch[:0]
		for s := headPlus1 - 1; s >= 0; s = coarseSlotNext[s] {
			slotScratch = append(slotScratch, coarseSlotVal[s])
		}
		if len(slotScratch) >= 2 {
			for ia := 0; ia < len(slotScratch); ia++ {
				sa := slotScratch[ia]
				bktA := coarseGrid[slotCell3DKey{slot: sa, cx: ck[0], cy: ck[1], cz: ck[2]}]
				for ib := ia + 1; ib < len(slotScratch); ib++ {
					sb := slotScratch[ib]
					if isConfirmed(sa, sb) {
						continue
					}
					bktB := coarseGrid[slotCell3DKey{slot: sb, cx: ck[0], cy: ck[1], cz: ck[2]}]
					testBucketVsBucket(sa, sb, &bktA, &bktB)
				}
			}
		}
		hk := voxKey{ck[0] >> 3, ck[1] >> 2, ck[2] >> 3}
		if mh := midHead[hk]; mh > 0 {
			midScratch = midScratch[:0]
			for s := mh - 1; s >= 0; s = midSlotNext[s] {
				midScratch = append(midScratch, midSlotVal[s])
			}
			for _, ms := range midScratch {
				bktM := midGrid[slotCell3DKey{slot: ms, cx: hk[0], cy: hk[1], cz: hk[2]}]
				for _, cs := range slotScratch {
					if isConfirmed(ms, cs) {
						continue
					}
					bktC := coarseGrid[slotCell3DKey{slot: cs, cx: ck[0], cy: ck[1], cz: ck[2]}]
					testBucketVsBucket(ms, cs, &bktM, &bktC)
				}
			}
		}
	}

	// Large-vs-Small
	for cc, headPlus1 := range cellSlotHead {
		slotScratch = slotScratch[:0]
		for s := headPlus1 - 1; s >= 0; s = cellSlotNext[s] {
			slotScratch = append(slotScratch, cellSlotVal[s])
		}
		if len(slotScratch) == 0 {
			continue
		}

		testLargeBucketAgainstSmallCell := func(laSlot uint16, lbkt *largeSlotBucket) {
			for _, sb := range slotScratch {
				if isConfirmed(laSlot, sb) {
					continue
				}
				bktB := triGrid[slotCell3DKey{slot: sb, cx: cc[0], cy: cc[1], cz: cc[2]}]
				for axB := range 6 {
					cB := bktB.count[axB]
					for k := uint8(0); k < cB; k++ {
						testBucketVsTri(laSlot, lbkt, &arena[bktB.idx[axB][k]])
						if isConfirmed(laSlot, sb) {
							break
						}
					}
					if isConfirmed(laSlot, sb) {
						break
					}
				}
			}
		}

		ck := voxKey{cc[0] >> 3, cc[1] >> 2, cc[2] >> 3}
		for s := coarseHead[ck] - 1; s >= 0; s = coarseSlotNext[s] {
			sa := coarseSlotVal[s]
			bktL := coarseGrid[slotCell3DKey{slot: sa, cx: ck[0], cy: ck[1], cz: ck[2]}]
			testLargeBucketAgainstSmallCell(sa, &bktL)
		}
		hk := voxKey{cc[0] >> 6, cc[1] >> 4, cc[2] >> 6}
		for s := midHead[hk] - 1; s >= 0; s = midSlotNext[s] {
			sa := midSlotVal[s]
			bktL := midGrid[slotCell3DKey{slot: sa, cx: hk[0], cy: hk[1], cz: hk[2]}]
			testLargeBucketAgainstSmallCell(sa, &bktL)
		}
		for _, sa := range globalSlots {
			bktL := globalBuckets[sa]
			testLargeBucketAgainstSmallCell(sa, &bktL)
		}
	}

	if len(confirmed) == 0 {
		return
	}

	// Strict total order over per-slot scalar keys for substrate -> overlay orientation
	// (lexicographic order on per-slot tuples guarantees an acyclic DAG with zero cycles):
	//  1. Larger effective world surface area (AlphaMask weighted 0.25x so cutouts layer over up to 4x substrates)
	//  2. Non-cutout substrate before AlphaMask cutout overlay on equal effective area
	//  3. Larger total world AABB volume before smaller volume
	//  4. Lower material slot index before higher index
	quantLogKey := func(v float64) int64 {
		if !(v > 0) || math.IsInf(v, 0) || math.IsNaN(v) {
			return math.MinInt64
		}
		return int64(math.Round(math.Log2(v) * 1024.0))
	}
	slotAreaKey := make([]int64, numSlots)
	slotVolKey := make([]int64, numSlots)
	for s := range numSlots {
		effArea := slotArea[s]
		if slotAlphaMask[s] {
			effArea *= 0.25
		}
		slotAreaKey[s] = quantLogKey(effArea)
		slotVolKey[s] = quantLogKey(slotVol[s])
	}
	substrateBefore := func(a, b uint16) bool {
		if slotAreaKey[a] != slotAreaKey[b] {
			return slotAreaKey[a] > slotAreaKey[b]
		}
		if slotAlphaMask[a] != slotAlphaMask[b] {
			return !slotAlphaMask[a]
		}
		if slotVolKey[a] != slotVolKey[b] {
			return slotVolKey[a] > slotVolKey[b]
		}
		return a < b
	}

	dagAdj := make([][]uint16, numSlots)
	inDeg := make([]int, numSlots)
	involved := make([]bool, numSlots)
	for p := range confirmed {
		u, v := p.a, p.b
		if !substrateBefore(u, v) {
			u, v = v, u
		}
		dagAdj[u] = append(dagAdj[u], v)
		inDeg[v]++
		involved[u] = true
		involved[v] = true
	}

	pinned := make([]bool, numSlots)
	layers := make([]float32, numSlots)
	for s := range slots {
		if eff := slots[s].EffectiveDepthLayer(); eff != 0 {
			pinned[s] = true
			layers[s] = eff
		}
	}

	queue := make([]uint16, 0, len(confirmed)*2)
	for s := range numSlots {
		if involved[s] && inDeg[s] == 0 {
			queue = append(queue, uint16(s))
		}
	}
	step := opts.LayerStep
	var maxInferred float32
	for head := 0; head < len(queue); head++ {
		u := queue[head]
		uLayer := layers[u]
		for _, v := range dagAdj[u] {
			if !pinned[v] {
				cand := uLayer + step
				if cand > layers[v] {
					layers[v] = cand
				}
				if layers[v] > maxInferred {
					maxInferred = layers[v]
				}
			}
			inDeg[v]--
			if inDeg[v] == 0 {
				queue = append(queue, v)
			}
		}
	}

	scale := float32(1)
	if maxInferred > MaxDepthLayer {
		scale = MaxDepthLayer / maxInferred
	}
	for s := range slots {
		if pinned[s] || !involved[s] || layers[s] == 0 {
			continue
		}
		v := float32(math.Round(float64(layers[s]*scale)*4.0) * 0.25)
		if v == 0 && layers[s] > 0 {
			v = 0.25
		}
		slots[s].DepthLayer = ClampDepthLayer(v)
	}
}

func transformAABBMat4(m math3d.Mat4, lb math3d.AABB) math3d.AABB {
	corners := [8]math3d.Vec3{
		{X: lb.Min.X, Y: lb.Min.Y, Z: lb.Min.Z},
		{X: lb.Max.X, Y: lb.Min.Y, Z: lb.Min.Z},
		{X: lb.Min.X, Y: lb.Max.Y, Z: lb.Min.Z},
		{X: lb.Max.X, Y: lb.Max.Y, Z: lb.Min.Z},
		{X: lb.Min.X, Y: lb.Min.Y, Z: lb.Max.Z},
		{X: lb.Max.X, Y: lb.Min.Y, Z: lb.Max.Z},
		{X: lb.Min.X, Y: lb.Max.Y, Z: lb.Max.Z},
		{X: lb.Max.X, Y: lb.Max.Y, Z: lb.Max.Z},
	}
	p0 := m.TransformPoint(corners[0])
	out := math3d.AABB{Min: p0, Max: p0}
	for _, c := range corners[1:] {
		out = out.ExpandPoint(m.TransformPoint(c))
	}
	return out
}

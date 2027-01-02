package render3d

import (
	"math"
	"slices"
	"sync"
	"sync/atomic"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
)

const (
	// simplifyParallelMinTris is the minimum triangle count for spatial-clustered decimation.
	// Smaller meshes run the single-pass path with zero clustering overhead.
	simplifyParallelMinTris = 16384

	// simplifyClusterTrisPerBorder is how many triangles Pass 1 leaves a cluster for each vertex locked on its border. The n vertices of a rim need about n triangles of their own, and rings that halve their vertices on the way inwards add up to 3n. With fewer the interior is spent while the rim stays: what is left are slivers from the middle of the cluster to its rim, and the surface between is gone.
	simplifyClusterTrisPerBorder = 4

	simplifyParallelFilterMinTris = 16384
	simplifyParallelQuadricMinPos = 8192
	simplifyParallelHeapMinPos    = 8192
)

// buildNonDegenerateTris builds the non-degenerate triangle list (and optional BVH triangles)
// in deterministic input order. When rawTriCount is large and workers > 1, contiguous ranges
// are filtered in parallel and concatenated in ascending range order so the result is bit-identical
// to sequential filtering.
func buildNonDegenerateTris(
	in simplifyInput,
	srcToWedge []int32,
	wedges []simpWedge,
	positions []vec3d,
	positions32 []math3d.Vec3,
	rawTriCount int,
	wantBVH bool,
	workers int,
) ([]simpTri, []bvhTri) {
	if workers <= 1 || rawTriCount < simplifyParallelFilterMinTris {
		tris := make([]simpTri, 0, rawTriCount)
		var bvhTris []bvhTri
		if wantBVH {
			bvhTris = make([]bvhTri, 0, rawTriCount)
		}
		tris, bvhTris = appendNonDegenerateRange(tris, bvhTris, in.indices, srcToWedge, wedges, positions, positions32, 0, rawTriCount, wantBVH)
		return tris, bvhTris
	}

	chunkSize := max(4096, (rawTriCount+workers*2-1)/(workers*2))
	numChunks := (rawTriCount + chunkSize - 1) / chunkSize
	triChunks := make([][]simpTri, numChunks)
	var bvhChunks [][]bvhTri
	if wantBVH {
		bvhChunks = make([][]bvhTri, numChunks)
	}

	var next atomic.Int64
	var wg sync.WaitGroup
	nWorkers := min(workers, numChunks)
	wg.Add(nWorkers)
	for range nWorkers {
		go func() {
			defer wg.Done()
			for {
				c := int(next.Add(1) - 1)
				if c >= numChunks {
					return
				}
				lo := c * chunkSize
				hi := min(lo+chunkSize, rawTriCount)
				lt := make([]simpTri, 0, hi-lo)
				var lb []bvhTri
				if wantBVH {
					lb = make([]bvhTri, 0, hi-lo)
				}
				lt, lb = appendNonDegenerateRange(lt, lb, in.indices, srcToWedge, wedges, positions, positions32, lo, hi, wantBVH)
				triChunks[c] = lt
				if wantBVH {
					bvhChunks[c] = lb
				}
			}
		}()
	}
	wg.Wait()

	total := 0
	for _, ch := range triChunks {
		total += len(ch)
	}
	tris := make([]simpTri, 0, total)
	for _, ch := range triChunks {
		tris = append(tris, ch...)
	}
	var bvhTris []bvhTri
	if wantBVH {
		bvhTris = make([]bvhTri, 0, total)
		for _, ch := range bvhChunks {
			bvhTris = append(bvhTris, ch...)
		}
	}
	return tris, bvhTris
}

func appendNonDegenerateRange(
	tris []simpTri,
	bvhTris []bvhTri,
	indices []uint32,
	srcToWedge []int32,
	wedges []simpWedge,
	positions []vec3d,
	positions32 []math3d.Vec3,
	start, end int,
	wantBVH bool,
) ([]simpTri, []bvhTri) {
	hasIndices := len(indices) > 0
	for t := start; t < end; t++ {
		var i0, i1, i2 uint32
		if hasIndices {
			i0, i1, i2 = indices[t*3], indices[t*3+1], indices[t*3+2]
		} else {
			i0, i1, i2 = uint32(t*3), uint32(t*3+1), uint32(t*3+2)
		}
		w0, w1, w2 := srcToWedge[i0], srcToWedge[i1], srcToWedge[i2]
		p0, p1, p2 := wedges[w0].posID, wedges[w1].posID, wedges[w2].posID
		if p0 == p1 || p1 == p2 || p2 == p0 {
			continue
		}
		a, b, c := positions[p0], positions[p1], positions[p2]
		if b.sub(a).cross(c.sub(a)).lenSq() <= 1e-24 {
			continue
		}
		a32, b32, c32 := positions32[p0], positions32[p1], positions32[p2]
		if b32.Sub(a32).Cross(c32.Sub(a32)).LenSq() == 0 {
			continue
		}
		tris = append(tris, simpTri{w: [3]int32{w0, w1, w2}, p: [3]int32{p0, p1, p2}})
		if wantBVH {
			bvhTris = append(bvhTris, bvhTri{
				a: a, b: b, c: c,
				minP:     vec3d{min(a.x, b.x, c.x), min(a.y, b.y, c.y), min(a.z, b.z, c.z)},
				maxP:     vec3d{max(a.x, b.x, c.x), max(a.y, b.y, c.y), max(a.z, b.z, c.z)},
				centroid: vec3d{(a.x + b.x + c.x) / 3, (a.y + b.y + c.y) / 3, (a.z + b.z + c.z) / 3},
			})
		}
	}
	return tris, bvhTris
}

// simplifyClusterCount returns a deterministic power-of-2 cluster count that depends solely
// on liveTris (never on GOMAXPROCS/workers) so spatial partitioning is identical across worker counts.
func simplifyClusterCount(liveTris int) int {
	switch {
	case liveTris < 32768:
		return 4
	case liveTris < 65536:
		return 8
	case liveTris < 262144:
		return 32
	case liveTris < 1048576:
		return 64
	case liveTris < 4194304:
		return 128
	default:
		return 256
	}
}

type triCentroidItem struct {
	ti      int32
	x, y, z float64
}

func (it triCentroidItem) coord(axis int) float64 {
	switch axis {
	case 0:
		return it.x
	case 1:
		return it.y
	default:
		return it.z
	}
}

func triCentroidLess(a, b triCentroidItem, axis int) bool {
	ca, cb := a.coord(axis), b.coord(axis)
	if ca != cb {
		return ca < cb
	}
	return a.ti < b.ti
}

// nthElementTri partitions items so that items[:k] <= items[k] <= items[k+1:]
// under the strict total order triCentroidLess(axis). Because the order is total,
// the resulting left/right sets are uniquely determined regardless of pivot choice.
func nthElementTri(items []triCentroidItem, k, axis int) {
	lo, hi := 0, len(items)-1
	for lo < hi {
		// Median-of-three pivot selection.
		mid := lo + (hi-lo)/2
		if triCentroidLess(items[mid], items[lo], axis) {
			items[lo], items[mid] = items[mid], items[lo]
		}
		if triCentroidLess(items[hi], items[lo], axis) {
			items[lo], items[hi] = items[hi], items[lo]
		}
		if triCentroidLess(items[hi], items[mid], axis) {
			items[mid], items[hi] = items[hi], items[mid]
		}
		pivot := items[mid]
		items[mid], items[hi] = items[hi], items[mid]

		store := lo
		for i := lo; i < hi; i++ {
			if triCentroidLess(items[i], pivot, axis) {
				items[store], items[i] = items[i], items[store]
				store++
			}
		}
		items[store], items[hi] = items[hi], items[store]

		if store == k {
			return
		}
		if k < store {
			hi = store - 1
		} else {
			lo = store + 1
		}
	}
}

// partitionTrianglesKD partitions tris into numClusters (a power of 2) spatially compact,
// balanced clusters using a deterministic median-split KD-tree on triangle centroids.
// Each cluster's triangle IDs are sorted in ascending original index order.
func partitionTrianglesKD(tris []simpTri, positions []vec3d, numClusters, workers int) [][]int32 {
	n := len(tris)
	items := make([]triCentroidItem, n)
	if workers > 1 && n >= simplifyParallelFilterMinTris {
		chunk := (n + workers - 1) / workers
		var wg sync.WaitGroup
		for w := range workers {
			lo := w * chunk
			if lo >= n {
				break
			}
			hi := min(lo+chunk, n)
			wg.Add(1)
			go func(lo, hi int) {
				defer wg.Done()
				for i := lo; i < hi; i++ {
					tp := tris[i].p
					a, b, c := positions[tp[0]], positions[tp[1]], positions[tp[2]]
					items[i] = triCentroidItem{
						ti: int32(i),
						x:  (a.x + b.x + c.x) * (1.0 / 3.0),
						y:  (a.y + b.y + c.y) * (1.0 / 3.0),
						z:  (a.z + b.z + c.z) * (1.0 / 3.0),
					}
				}
			}(lo, hi)
		}
		wg.Wait()
	} else {
		for i := range n {
			tp := tris[i].p
			a, b, c := positions[tp[0]], positions[tp[1]], positions[tp[2]]
			items[i] = triCentroidItem{
				ti: int32(i),
				x:  (a.x + b.x + c.x) * (1.0 / 3.0),
				y:  (a.y + b.y + c.y) * (1.0 / 3.0),
				z:  (a.z + b.z + c.z) * (1.0 / 3.0),
			}
		}
	}

	clusters := make([][]int32, numClusters)
	var split func(sub []triCentroidItem, cStart, cCount, availWorkers int)
	split = func(sub []triCentroidItem, cStart, cCount, availWorkers int) {
		if cCount == 1 {
			ids := make([]int32, len(sub))
			for i := range sub {
				ids[i] = sub[i].ti
			}
			slices.Sort(ids)
			clusters[cStart] = ids
			return
		}
		minX, maxX := sub[0].x, sub[0].x
		minY, maxY := sub[0].y, sub[0].y
		minZ, maxZ := sub[0].z, sub[0].z
		for i := 1; i < len(sub); i++ {
			it := sub[i]
			minX, maxX = min(minX, it.x), max(maxX, it.x)
			minY, maxY = min(minY, it.y), max(maxY, it.y)
			minZ, maxZ = min(minZ, it.z), max(maxZ, it.z)
		}
		extX, extY, extZ := maxX-minX, maxY-minY, maxZ-minZ
		axis := 0
		if extY > extX && extY >= extZ {
			axis = 1
		} else if extZ > extX && extZ > extY {
			axis = 2
		}
		mid := len(sub) / 2
		nthElementTri(sub, mid, axis)

		halfC := cCount / 2
		if availWorkers > 1 && len(sub) >= 4096 {
			leftW := availWorkers / 2
			rightW := availWorkers - leftW
			var wg sync.WaitGroup
			wg.Add(1)
			go func() {
				defer wg.Done()
				split(sub[:mid], cStart, halfC, leftW)
			}()
			split(sub[mid:], cStart+halfC, halfC, rightW)
			wg.Wait()
		} else {
			split(sub[:mid], cStart, halfC, 1)
			split(sub[mid:], cStart+halfC, halfC, 1)
		}
	}
	split(items, 0, numClusters, workers)
	return clusters
}

type clusterResult struct {
	state              *simplifyMeshState
	localToGlobalPos   []int32
	localToGlobalWedge []int32
}

// simplifyClustered decimates a dense mesh in two deterministic passes:
//  1. Partition triangles into K spatial clusters (K depends only on liveTris), lock all
//     cluster-boundary vertices, and decimate all K clusters in parallel.
//  2. Merge the surviving clusters in deterministic cluster order (preserving accumulated
//     quadrics across cluster boundaries), unlock cluster-boundary vertices, and finish
//     globally to targetTris.
//
// Clusters whose share of targetTris is less than their locked borders need keep more (simplifyClusterTrisPerBorder). A mesh that is still dense after that goes through both passes again, with fewer clusters and borders, before it is finished.
//
// Output is bit-for-bit identical regardless of workers.
func (s *simplifyMeshState) simplifyClustered(targetTris, workers int) *simplifyMeshState {
	numPos := len(s.positions)
	numWedges := len(s.wedges)
	k := simplifyClusterCount(s.liveTris)
	clusters := partitionTrianglesKD(s.tris, s.positions, k, workers)

	// Mark spatial vertices shared by more than one cluster.
	posCluster := make([]int32, numPos)
	for i := range posCluster {
		posCluster[i] = -1
	}
	isClusterBorder := make([]bool, numPos)
	for c, triIDs := range clusters {
		ci := int32(c)
		for _, ti := range triIDs {
			tp := s.tris[ti].p
			for j := range 3 {
				p := tp[j]
				if posCluster[p] == -1 {
					posCluster[p] = ci
				} else if posCluster[p] != ci {
					isClusterBorder[p] = true
				}
			}
		}
	}

	// Count the vertices locked on each cluster's border.
	borderVerts := make([]int, k)
	countedIn := make([]int32, numPos)
	for c, triIDs := range clusters {
		for _, ti := range triIDs {
			for _, p := range s.tris[ti].p {
				if isClusterBorder[p] && countedIn[p] != int32(c)+1 {
					countedIn[p] = int32(c) + 1
					borderVerts[c]++
				}
			}
		}
	}

	// Compute Pass 1 triangle budget with margin so Pass 1 never overshoots targetTris
	// (each cluster can overshoot its own target by at most 1 triangle on a 2-tri collapse)
	// and leaves a global seam/refinement budget for Pass 2.
	totalReduction := s.liveTris - targetTris
	pass1Margin := min(totalReduction/10, targetTris/5)
	if pass1Margin < k {
		pass1Margin = min(k, totalReduction/2)
	}
	pass1Target := targetTris + pass1Margin

	clusterTargets := make([]int, k)
	raised := false
	rem := pass1Target
	remSrc := s.liveTris
	for c := range k {
		cLen := len(clusters[c])
		var ct int
		if c == k-1 || remSrc <= 0 {
			ct = rem
		} else {
			ct = int(math.Round(float64(rem) * float64(cLen) / float64(remSrc)))
		}
		if ct < 1 {
			ct = 1
		}
		if ct > cLen {
			ct = cLen
		}
		rem -= ct
		remSrc -= cLen
		if least := min(simplifyClusterTrisPerBorder*borderVerts[c], cLen); ct < least {
			ct = least
			raised = true
		}
		clusterTargets[c] = ct
	}

	// Pass 1 only reads s, so the cap is the same whichever cluster asks first. Most meshes without hard edges never ask.
	featureCap := sync.OnceValue(func() float64 { return s.clusterFeatureCap(targetTris) })

	// Where each position and wedge is in its cluster, plus one. Those on cluster borders are in several, which look them up in maps of their own; the others belong to one cluster, so the clusters fill these in side by side.
	localPos := make([]int32, numPos)
	localWedge := make([]int32, numWedges)

	// Pass 1: Decimate each cluster independently in parallel.
	results := make([]clusterResult, k)
	runCluster := func(c int) {
		triIDs := clusters[c]
		if len(triIDs) == 0 {
			return
		}
		estVerts := len(triIDs)/2 + 32
		borderPos := make(map[int32]int32, borderVerts[c])
		borderWedge := make(map[int32]int32, borderVerts[c])
		l2gPos := make([]int32, 0, estVerts)
		l2gWedge := make([]int32, 0, estVerts)

		localPositions := make([]vec3d, 0, estVerts)
		localPositions32 := make([]math3d.Vec3, 0, estVerts)
		localWedges := make([]simpWedge, 0, estVerts)
		var localWedgeCustom []float64
		if s.flags.hasCustom {
			localWedgeCustom = make([]float64, 0, estVerts*s.flags.customStride)
		}
		localFaceQ := make([]symQuadric, 0, estVerts)
		localFaceArea := make([]float64, 0, estVerts)
		localBorderQ := make([]symQuadric, 0, estVerts)
		localKinds := make([]vtxKind, 0, estVerts)
		localStrips := make([]stripMark, 0, estVerts)
		localBorder := make([]bool, 0, estVerts)
		var localLocked []bool
		if s.lockedPos != nil {
			localLocked = make([]bool, 0, estVerts)
		}
		localTris := make([]simpTri, len(triIDs))

		for li, ti := range triIDs {
			tr := s.tris[ti]
			var lp [3]int32
			var lw [3]int32
			for j := range 3 {
				gp := tr.p[j]
				cb := isClusterBorder[gp]
				pIdx, ok := localPos[gp]-1, false
				if cb {
					pIdx, ok = borderPos[gp]
				} else {
					ok = pIdx >= 0
				}
				if !ok {
					pIdx = int32(len(localPositions))
					if cb {
						borderPos[gp] = pIdx
					} else {
						localPos[gp] = pIdx + 1
					}
					l2gPos = append(l2gPos, gp)
					localPositions = append(localPositions, s.positions[gp])
					localPositions32 = append(localPositions32, s.positions32[gp])
					localFaceQ = append(localFaceQ, s.faceQ[gp])
					localFaceArea = append(localFaceArea, s.faceArea[gp])
					localBorderQ = append(localBorderQ, s.borderQ[gp])
					localStrips = append(localStrips, s.strips[gp])
					if localLocked != nil {
						localLocked = append(localLocked, s.lockedPos[gp])
					}
					localBorder = append(localBorder, cb)
					if cb || (localLocked != nil && s.lockedPos[gp]) {
						localKinds = append(localKinds, vtxLocked)
					} else {
						localKinds = append(localKinds, s.kinds[gp])
					}
				}
				lp[j] = pIdx

				gw := tr.w[j]
				wIdx := localWedge[gw] - 1
				if cb {
					wIdx, ok = borderWedge[gw]
				} else {
					ok = wIdx >= 0
				}
				if !ok {
					wIdx = int32(len(localWedges))
					if cb {
						borderWedge[gw] = wIdx
					} else {
						localWedge[gw] = wIdx + 1
					}
					l2gWedge = append(l2gWedge, gw)
					sw := s.wedges[gw]
					sw.posID = pIdx
					localWedges = append(localWedges, sw)
					if s.flags.hasCustom {
						st := s.flags.customStride
						localWedgeCustom = append(localWedgeCustom, s.wedgeCustom[int(gw)*st:int(gw+1)*st]...)
					}
				}
				lw[j] = wIdx
			}
			localTris[li] = simpTri{w: lw, p: lp}
		}

		nLocalPos := len(localPositions)
		ls := &simplifyMeshState{
			flags:         s.flags,
			positions:     localPositions,
			positions32:   localPositions32,
			wedges:        localWedges,
			wedgeCustom:   localWedgeCustom,
			tris:          localTris,
			liveTris:      len(localTris),
			diagSq:        s.diagSq,
			roundingSq:    s.roundingSq,
			faceQ:         localFaceQ,
			faceArea:      localFaceArea,
			borderQ:       localBorderQ,
			kinds:         localKinds,
			strips:        localStrips,
			deadPos:       make([]bool, nLocalPos),
			ver:           make([]uint32, nLocalPos),
			clusterBorder: localBorder,
			deltaFaceQ:    make([]symQuadric, nLocalPos),
			deltaFaceArea: make([]float64, nLocalPos),
			deltaBorderQ:  make([]symQuadric, nLocalPos),
			bvh:           s.bvh,
			maxError:      s.maxError,
			maxErrSq:      s.maxErrSq,
			lockBorder:    s.lockBorder,
			lockedPos:     localLocked,
			featureCap:    featureCap,
		}
		ls.buildAdjacency()
		if s.uvQ == nil {
			// The triangles at a side on the cluster's border that other clusters have are missing. That side stays where it is, so they would add nothing, and the merge adds all of them up.
			ls.accumulateSlides()
		} else {
			ls.uvQ = make([]uvQuadric, len(l2gWedge))
			for lw, gw := range l2gWedge {
				if !isClusterBorder[s.wedges[gw].posID] {
					ls.uvQ[lw] = s.uvQ[gw]
				}
			}
		}
		if ls.liveTris > clusterTargets[c] {
			h := ls.populateInitialHeap(1)
			ls.decimate(clusterTargets[c], h)
		}
		// Release transient decimation buffers before storing the cluster result for merge.
		ls.posTris = nil
		ls.triArena = nil
		ls.deadPos = nil
		ls.ver = nil
		ls.kinds = nil
		results[c] = clusterResult{
			state:              ls,
			localToGlobalPos:   l2gPos,
			localToGlobalWedge: l2gWedge,
		}
	}

	if workers <= 1 {
		for c := range k {
			runCluster(c)
		}
	} else {
		var next atomic.Int64
		var wg sync.WaitGroup
		nWorkers := min(workers, k)
		wg.Add(nWorkers)
		for range nWorkers {
			go func() {
				defer wg.Done()
				for {
					c := int(next.Add(1) - 1)
					if c >= k {
						return
					}
					runCluster(c)
				}
			}()
		}
		wg.Wait()
	}

	// A wedge that a feature collapse carried onto a cluster border still belongs to its cluster, so only wedges that started on the border are shared.
	sharedWedge := func(gw int32) bool { return isClusterBorder[s.wedges[gw].posID] }

	// Merge surviving clusters in deterministic cluster order 0..k-1.
	borderPosUsed := make([]bool, numPos)
	borderWedgeUsed := make([]bool, numWedges)
	totalLiveTris := 0
	for c := range k {
		res := &results[c]
		ls := res.state
		if ls == nil {
			continue
		}
		totalLiveTris += ls.liveTris
		for i := range ls.tris {
			tr := &ls.tris[i]
			if tr.dead {
				continue
			}
			for j := range 3 {
				lp := tr.p[j]
				if ls.clusterBorder[lp] {
					borderPosUsed[res.localToGlobalPos[lp]] = true
					if gw := res.localToGlobalWedge[tr.w[j]]; sharedWedge(gw) {
						borderWedgeUsed[gw] = true
					}
				}
			}
		}
	}

	borderPosToMerged := make([]int32, numPos)
	for i := range borderPosToMerged {
		borderPosToMerged[i] = -1
	}
	borderWedgeToMerged := make([]int32, numWedges)
	for i := range borderWedgeToMerged {
		borderWedgeToMerged[i] = -1
	}

	estPos := totalLiveTris/2 + 64
	mergedPositions := make([]vec3d, 0, estPos)
	mergedPositions32 := make([]math3d.Vec3, 0, estPos)
	mergedFaceQ := make([]symQuadric, 0, estPos)
	mergedFaceArea := make([]float64, 0, estPos)
	mergedBorderQ := make([]symQuadric, 0, estPos)
	mergedStrips := make([]stripMark, 0, estPos)
	var mergedLocked []bool
	if s.lockedPos != nil {
		mergedLocked = make([]bool, 0, estPos)
	}
	mergedMaxRmsErrSq := s.maxRmsErrSq
	mergedWedges := make([]simpWedge, 0, estPos)
	var mergedWedgeCustom []float64
	if s.flags.hasCustom {
		mergedWedgeCustom = make([]float64, 0, estPos*s.flags.customStride)
	}
	var mergedUVQ []uvQuadric
	if s.flags.hasUVs {
		mergedUVQ = make([]uvQuadric, 0, estPos)
	}
	mergedTris := make([]simpTri, 0, totalLiveTris)

	// 1. Add surviving cluster-border positions and wedges in ascending original index order.
	for gp, used := range borderPosUsed {
		if !used {
			continue
		}
		mp := int32(len(mergedPositions))
		borderPosToMerged[gp] = mp
		mergedPositions = append(mergedPositions, s.positions[gp])
		mergedPositions32 = append(mergedPositions32, s.positions32[gp])
		mergedFaceQ = append(mergedFaceQ, s.faceQ[gp])
		mergedFaceArea = append(mergedFaceArea, s.faceArea[gp])
		mergedBorderQ = append(mergedBorderQ, s.borderQ[gp])
		mergedStrips = append(mergedStrips, s.strips[gp])
		if mergedLocked != nil {
			mergedLocked = append(mergedLocked, s.lockedPos[gp])
		}
	}
	for gw, used := range borderWedgeUsed {
		if !used {
			continue
		}
		mw := int32(len(mergedWedges))
		borderWedgeToMerged[gw] = mw
		sw := s.wedges[gw]
		sw.posID = borderPosToMerged[sw.posID]
		mergedWedges = append(mergedWedges, sw)
		if s.uvQ != nil {
			mergedUVQ = append(mergedUVQ, s.uvQ[gw])
		} else if s.flags.hasUVs {
			mergedUVQ = append(mergedUVQ, uvQuadric{})
		}
		if s.flags.hasCustom {
			st := s.flags.customStride
			mergedWedgeCustom = append(mergedWedgeCustom, s.wedgeCustom[gw*st:(gw+1)*st]...)
		}
	}

	// 2. Append each cluster's surviving interior vertices/wedges and triangles in ascending cluster order,
	//    accumulating cluster-border quadric deltas in ascending cluster order.
	for c := range k {
		res := &results[c]
		ls := res.state
		if ls == nil {
			continue
		}
		if ls.maxRmsErrSq > mergedMaxRmsErrSq {
			mergedMaxRmsErrSq = ls.maxRmsErrSq
		}
		localPosUsed := make([]bool, len(ls.positions))
		localWedgeUsed := make([]bool, len(ls.wedges))
		for i := range ls.tris {
			tr := &ls.tris[i]
			if tr.dead {
				continue
			}
			localPosUsed[tr.p[0]] = true
			localPosUsed[tr.p[1]] = true
			localPosUsed[tr.p[2]] = true
			localWedgeUsed[tr.w[0]] = true
			localWedgeUsed[tr.w[1]] = true
			localWedgeUsed[tr.w[2]] = true
		}

		lpToMerged := make([]int32, len(ls.positions))
		for lp := range ls.positions {
			if ls.clusterBorder[lp] {
				gp := res.localToGlobalPos[lp]
				mp := borderPosToMerged[gp]
				lpToMerged[lp] = mp
				if mp >= 0 {
					mergedFaceQ[mp] = mergedFaceQ[mp].add(ls.deltaFaceQ[lp])
					mergedFaceArea[mp] += ls.deltaFaceArea[lp]
					mergedBorderQ[mp] = mergedBorderQ[mp].add(ls.deltaBorderQ[lp])
					mergedStrips[mp] = max(mergedStrips[mp], ls.strips[lp])
				}
				continue
			}
			if !localPosUsed[lp] {
				lpToMerged[lp] = -1
				continue
			}
			mp := int32(len(mergedPositions))
			lpToMerged[lp] = mp
			mergedPositions = append(mergedPositions, ls.positions[lp])
			mergedPositions32 = append(mergedPositions32, ls.positions32[lp])
			mergedFaceQ = append(mergedFaceQ, ls.faceQ[lp])
			mergedFaceArea = append(mergedFaceArea, ls.faceArea[lp])
			mergedBorderQ = append(mergedBorderQ, ls.borderQ[lp])
			mergedStrips = append(mergedStrips, ls.strips[lp])
			if mergedLocked != nil {
				mergedLocked = append(mergedLocked, ls.lockedPos[lp])
			}
		}

		lwToMerged := make([]int32, len(ls.wedges))
		for lw := range ls.wedges {
			if gw := res.localToGlobalWedge[lw]; s.flags.hasUVs && sharedWedge(gw) && borderWedgeToMerged[gw] >= 0 {
				mergedUVQ[borderWedgeToMerged[gw]].add(&ls.uvQ[lw])
			}
			if !localWedgeUsed[lw] {
				lwToMerged[lw] = -1
				continue
			}
			lp := ls.wedges[lw].posID
			if gw := res.localToGlobalWedge[lw]; sharedWedge(gw) {
				lwToMerged[lw] = borderWedgeToMerged[gw]
				continue
			}
			mw := int32(len(mergedWedges))
			lwToMerged[lw] = mw
			sw := ls.wedges[lw]
			sw.posID = lpToMerged[lp]
			mergedWedges = append(mergedWedges, sw)
			if s.flags.hasUVs {
				mergedUVQ = append(mergedUVQ, ls.uvQ[lw])
			}
			if s.flags.hasCustom {
				st := s.flags.customStride
				mergedWedgeCustom = append(mergedWedgeCustom, ls.wedgeCustom[lw*st:(lw+1)*st]...)
			}
		}

		for i := range ls.tris {
			tr := &ls.tris[i]
			if tr.dead {
				continue
			}
			mergedTris = append(mergedTris, simpTri{
				w: [3]int32{lwToMerged[tr.w[0]], lwToMerged[tr.w[1]], lwToMerged[tr.w[2]]},
				p: [3]int32{lpToMerged[tr.p[0]], lpToMerged[tr.p[1]], lpToMerged[tr.p[2]]},
			})
		}
		// Release cluster memory promptly as we merge.
		results[c] = clusterResult{}
	}

	nMergedPos := len(mergedPositions)
	merged := &simplifyMeshState{
		flags:       s.flags,
		positions:   mergedPositions,
		positions32: mergedPositions32,
		wedges:      mergedWedges,
		wedgeCustom: mergedWedgeCustom,
		tris:        mergedTris,
		liveTris:    len(mergedTris),
		diagSq:      s.diagSq,
		roundingSq:  s.roundingSq,
		faceQ:       mergedFaceQ,
		faceArea:    mergedFaceArea,
		borderQ:     mergedBorderQ,
		kinds:       make([]vtxKind, nMergedPos),
		strips:      mergedStrips,
		uvQ:         mergedUVQ,
		deadPos:     make([]bool, nMergedPos),
		ver:         make([]uint32, nMergedPos),
		bvh:         s.bvh,
		maxError:    s.maxError,
		maxErrSq:    s.maxErrSq,
		maxRmsErrSq: mergedMaxRmsErrSq,
		lockBorder:  s.lockBorder,
		lockedPos:   mergedLocked,
	}

	// Pass 2: Unlock cluster boundaries and finish globally to targetTris.
	if merged.liveTris > targetTris {
		merged.buildAdjacency()
		merged.accumulateQuadricsAndClassify(workers, false, false)
		// Locked features or MaxError can keep a mesh from getting smaller, and then another round of clusters would not either.
		if raised && merged.liveTris >= simplifyParallelMinTris && merged.liveTris <= s.liveTris/4*3 {
			return merged.simplifyClustered(targetTris, workers)
		}
		h := merged.populateInitialHeap(workers)
		merged.decimate(targetTris, h)
	}
	return merged
}

// clusterFeatureCap returns the cost up to which a cluster may take feature collapses: the one at which the edges of the whole mesh, cheapest first, would add up to the collapses it takes to reach targetTris. A cluster's share of the budget only follows its size, so without a bound one full of small boxes would lose their corners while flat ground next to it still has triangles to spare. It is estimated from about simplifyCapSamples vertices and does not depend on the worker count.
func (s *simplifyMeshState) clusterFeatureCap(targetTris int) float64 {
	const simplifyCapSamples = 1024
	if !slices.ContainsFunc(s.kinds, func(k vtxKind) bool { return k == vtxSeam || k == vtxCorner }) {
		return 0
	}
	// An odd stride does not fall into step with the rows of a grid.
	stride := len(s.positions)/simplifyCapSamples | 1
	es := evalScratch{mark: make([]uint32, len(s.positions))}
	var nbs []int32
	var costs []float64
	// The slides at the sampled edges are all it takes, and the clusters are reading s.
	slides := func(int32) {}
	if s.flags.hasUVs && s.uvQ == nil {
		probe := *s
		probe.uvQ = make([]uvQuadric, len(s.wedges))
		s = &probe
		done := make([]bool, len(s.positions))
		slides = func(p int32) {
			if !done[p] {
				done[p] = true
				s.accumulateSlidesAt(p)
			}
		}
	}
	for a := 0; a < len(s.positions); a += stride {
		nbs = s.appendNeighbors(nbs[:0], int32(a))
		slides(int32(a))
		for _, b := range nbs {
			slides(b)
			cost := math.Inf(1)
			if cand, ok := s.evaluateEdge(int32(a), b, &es, false); ok {
				cost = cand.cost
			}
			costs = append(costs, cost)
		}
	}
	if len(costs) == 0 {
		return 0
	}
	slices.Sort(costs)
	// Every edge is met from both ends, so the sample holds twice its share of them, and a collapse takes two triangles.
	rank := (s.liveTris - targetTris) / stride
	return costs[min(rank, len(costs)-1)]
}

// accumulateQuadricsAndClassify computes per-vertex face quadrics (when computeFaceQ is true)
// and classifies every spatial vertex (optionally accumulating border/seam constraint quadrics
// into borderQ). Each vertex is independent and sums its incident triangles in ascending
// triangle-index order, so output is bit-for-bit identical regardless of workers.
func (s *simplifyMeshState) accumulateQuadricsAndClassify(workers int, computeFaceQ, addBorderQuadrics bool) {
	numPos := len(s.positions)
	runRange := func(lo, hi int) {
		var fan fanScratch
		for p := int32(lo); p < int32(hi); p++ {
			if computeFaceQ {
				var fq symQuadric
				var fa float64
				for _, ti := range s.posTris[p] {
					tr := &s.tris[ti]
					if tr.dead {
						continue
					}
					tp := tr.p
					a, b, c := s.positions[tp[0]], s.positions[tp[1]], s.positions[tp[2]]
					cr := b.sub(a).cross(c.sub(a))
					area2 := math.Sqrt(cr.lenSq())
					if area2 <= 1e-20 {
						continue
					}
					n := cr.scale(1.0 / area2)
					d := -n.dot(a)
					area := 0.5 * area2
					fq = fq.add(planeQuadric(n.x, n.y, n.z, d, area))
					fa += area
				}
				s.faceQ[p] = fq
				s.faceArea[p] = fa
			}
			k, bq := s.classifyVertex(p, addBorderQuadrics, false, &fan)
			s.kinds[p] = k
			if addBorderQuadrics {
				s.borderQ[p] = bq
			}
		}
	}

	if workers <= 1 || numPos < simplifyParallelQuadricMinPos {
		runRange(0, numPos)
		return
	}

	const blockSize = 1024
	numBlocks := (numPos + blockSize - 1) / blockSize
	var next atomic.Int64
	var wg sync.WaitGroup
	nWorkers := min(workers, numBlocks)
	wg.Add(nWorkers)
	for range nWorkers {
		go func() {
			defer wg.Done()
			for {
				b := int(next.Add(1) - 1)
				if b >= numBlocks {
					return
				}
				lo := b * blockSize
				hi := min(lo+blockSize, numPos)
				runRange(lo, hi)
			}
		}()
	}
	wg.Wait()
}

// populateInitialHeap evaluates every unique edge (a, b) with b > a and returns an initialized
// min-heap. When workers > 1 and the vertex count is large, contiguous vertex blocks are
// evaluated in parallel (read-only against s.posTris) and concatenated in ascending block order
// so the heap contents and order are bit-for-bit identical regardless of workers.
func (s *simplifyMeshState) populateInitialHeap(workers int) candidateHeap {
	numPos := len(s.positions)
	if workers <= 1 || numPos < simplifyParallelHeapMinPos {
		h := make(candidateHeap, 0, len(s.tris)*3)
		es := evalScratch{mark: make([]uint32, numPos)}
		var initNbs []int32
		for a := int32(0); a < int32(numPos); a++ {
			if s.deadPos[a] {
				continue
			}
			initNbs = initNbs[:0]
			for _, ti := range s.posTris[a] {
				tr := &s.tris[ti]
				if tr.dead {
					continue
				}
				tp := tr.p
				for k := range 3 {
					b := tp[k]
					if b > a && !s.deadPos[b] && !slices.Contains(initNbs, b) {
						initNbs = append(initNbs, b)
					}
				}
			}
			for _, b := range initNbs {
				if cand, ok := s.evaluateEdge(a, b, &es, false); ok {
					h = append(h, cand)
				}
			}
		}
		h.init()
		return h
	}

	const blockSize = 512
	numBlocks := (numPos + blockSize - 1) / blockSize
	blockCands := make([][]collapseCandidate, numBlocks)
	var next atomic.Int64
	var wg sync.WaitGroup
	nWorkers := min(workers, numBlocks)
	wg.Add(nWorkers)
	for range nWorkers {
		go func() {
			defer wg.Done()
			es := evalScratch{mark: make([]uint32, numPos)}
			var initNbs []int32
			for {
				blk := int(next.Add(1) - 1)
				if blk >= numBlocks {
					return
				}
				lo := blk * blockSize
				hi := min(lo+blockSize, numPos)
				local := make([]collapseCandidate, 0, (hi-lo)*3)
				for a := int32(lo); a < int32(hi); a++ {
					if s.deadPos[a] {
						continue
					}
					initNbs = initNbs[:0]
					for _, ti := range s.posTris[a] {
						tr := &s.tris[ti]
						if tr.dead {
							continue
						}
						tp := tr.p
						for k := range 3 {
							b := tp[k]
							if b > a && !s.deadPos[b] && !slices.Contains(initNbs, b) {
								initNbs = append(initNbs, b)
							}
						}
					}
					for _, b := range initNbs {
						if cand, ok := s.evaluateEdge(a, b, &es, false); ok {
							local = append(local, cand)
						}
					}
				}
				blockCands[blk] = local
			}
		}()
	}
	wg.Wait()

	total := 0
	for _, bc := range blockCands {
		total += len(bc)
	}
	h := make(candidateHeap, 0, total)
	for _, bc := range blockCands {
		h = append(h, bc...)
	}
	h.init()
	return h
}

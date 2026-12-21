package csg

import (
	"cmp"
	"fmt"
	"math"
	"slices"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/mesh3d"
)

const (
	// maxVoronoiSites bounds the number of input sites accepted by FractureVoronoi
	// to prevent quadratic O(N^2) plane-clipping denial of service.
	maxVoronoiSites = 1024
	// maxFractureOpBudget bounds total triangle classifications, splits, and cap
	// operations across a single SliceResult or FractureVoronoiResult call.
	maxFractureOpBudget = 2_000_000
	// maxFractureOutputTris bounds total surviving output triangles accumulated
	// across all shards of one FractureVoronoiResult call.
	maxFractureOutputTris = 1_000_000
	// maxCapRingVertices bounds the combined vertex count of any outer loop plus
	// its bridged holes before passing the ring to O(V^3) ear-clipping.
	maxCapRingVertices = 4096

	// Dimensionless tolerances in the centered unit-extent working frame ([-0.5, 0.5]^3).
	workPlaneEps    = 1e-6
	workWeldEps     = 1e-7
	workDedupEps    = 1e-6
	coplanarNormDot = 0.99
)

// SliceOptions configures [SliceMesh] and [SliceResult].
type SliceOptions struct {
	// InteriorMaterialID is the material ID assigned to triangles created on
	// the cut cross-section cap (default 0).
	InteriorMaterialID int
	// CapUVScale scales planar tangent-space coordinates (u, v) on cap
	// triangles in world units. When 0, cap UVs are normalized to [0, 1] over
	// the cross-section's 2D bounding box. Negative or non-finite values return
	// ErrInvalidInput.
	CapUVScale float32
	// SkipCap omits cross-section capping and leaves cut boundaries open.
	SkipCap bool
	// CenterResult translates each non-empty output half so its volume centroid
	// (or AABB center when SkipCap is true or volume is zero) sits at the
	// origin.
	CenterResult bool
}

// FractureOptions configures [FractureVoronoi] and [FractureVoronoiResult].
type FractureOptions struct {
	// InteriorMaterialID is the material ID assigned to newly created fracture
	// cross-section faces (default 0).
	InteriorMaterialID int
	// CapUVScale scales planar tangent-space coordinates (u, v) on fracture
	// cross-section faces in world units. When 0, cap UVs are normalized to
	// [0, 1] over each cut's 2D bounding box. Negative or non-finite values
	// return ErrInvalidInput.
	CapUVScale float32
	// KeepWorldSpace keeps each shard's vertex positions in the input mesh's
	// coordinate frame instead of centering around Offset. Offset still records
	// the shard's world-space volume centroid.
	KeepWorldSpace bool
	// MinShardVolume discards degenerate or sliver shards whose volume is
	// strictly below MinShardVolume. When 0, a small scale-aware epsilon is
	// used. Negative or non-finite values return ErrInvalidInput.
	MinShardVolume float32
}

// FractureShard is one watertight piece produced by [FractureVoronoi] or
// [FractureVoronoiResult].
type FractureShard struct {
	// Mesh is the triangulated watertight shard mesh, centered at the origin
	// around Offset unless FractureOptions.KeepWorldSpace is true.
	Mesh mesh3d.Mesh
	// MaterialIDs holds one material ID per triangle in Mesh
	// (len(MaterialIDs) == len(Mesh.Indices)/3).
	MaterialIDs []int
	// Offset is the shard's world-space volume centroid (center of mass for
	// uniform density). Placing a rigid body at Offset with Mesh reproduces the
	// shard's original world-space pose when KeepWorldSpace is false.
	Offset math3d.Vec3
	// Volume is the exact signed tetrahedron volume of the shard.
	Volume float32
	// Bounds is the axis-aligned bounding box of Mesh (local space when
	// centered, world space when KeepWorldSpace is true).
	Bounds math3d.AABB
	// SiteIndex is the index in the input sites slice whose Voronoi cell
	// produced this shard.
	SiteIndex int
}

// Result returns s's Mesh and MaterialIDs as a [Result] for use with
// [Result.SubMeshes], [Result.Shade], [Result.Volume], and [EncodeGLB].
func (s FractureShard) Result() Result {
	return Result{Mesh: s.Mesh, MaterialIDs: s.MaterialIDs}
}

type fractureBudget struct {
	ops int
	err error
}

func (b *fractureBudget) charge(n int) error {
	if b == nil {
		return nil
	}
	if b.err != nil {
		return b.err
	}
	b.ops += n
	if b.ops > maxFractureOpBudget {
		b.err = fmt.Errorf("%w: fracture exceeded %d triangle operations", ErrComplexityLimit, maxFractureOpBudget)
		return b.err
	}
	return nil
}

// workFrame maps world-space float64 positions into a centered unit-extent
// working frame where the input mesh fits inside [-0.5, +0.5]^3. Running plane
// classification, vertex welding, loop triangulation, T-junction healing, and
// Voronoi clipping in this frame keeps all tolerances invariant to both mesh
// scale and world-origin offset.
type workFrame struct {
	origin v3
	ext    float64
	invExt float64
}

func (f workFrame) toWork(p v3) v3 {
	return p.sub(f.origin).scale(f.invExt)
}

func (f workFrame) toWorld(p v3) v3 {
	return f.origin.add(p.scale(f.ext))
}

func (f workFrame) planeToWork(pl plane) plane {
	return plane{
		normal: pl.normal,
		w:      (pl.w - pl.normal.dot(f.origin)) * f.invExt,
	}
}

// SliceMesh cuts a closed 3D mesh along plane into front (SignedDist >= 0) and
// back (SignedDist <= 0) halves, capping the cut cross-section unless
// opts.SkipCap is true. All source triangles receive material ID 0, and cap
// triangles receive opts.InteriorMaterialID.
//
// When plane does not intersect m, the uncut mesh is returned on the side it
// lies on and an empty Result on the other side, with nil error.
func SliceMesh(m mesh3d.Mesh, plane math3d.Plane, opts SliceOptions) (front, back Result, err error) {
	return SliceResult(Result{Mesh: m}, plane, opts)
}

// SliceResult cuts a multi-material [Result] along plane into front
// (SignedDist >= 0) and back (SignedDist <= 0) halves, preserving each source
// triangle's MaterialID and assigning opts.InteriorMaterialID to newly
// generated cross-section cap triangles.
//
// When r.MaterialIDs is nil or empty, all source triangles receive material ID
// 0. When plane does not intersect r.Mesh, the uncut result is returned on the
// side it lies on and an empty Result on the other side, with nil error.
func SliceResult(r Result, plane math3d.Plane, opts SliceOptions) (front, back Result, err error) {
	if !isFinite32(opts.CapUVScale) || opts.CapUVScale < 0 {
		return Result{}, Result{}, fmt.Errorf("%w: cap UV scale %v must be finite and non-negative", ErrInvalidInput, opts.CapUVScale)
	}
	plWorld, err := parseSlicePlane(plane)
	if err != nil {
		return Result{}, Result{}, err
	}
	tris, _, frame, hasColors, err := extractMeshTris(r.Mesh, r.MaterialIDs)
	if err != nil {
		return Result{}, Result{}, err
	}
	pl := frame.planeToWork(plWorld)

	// Fast path when the entire mesh lies strictly on one side of the plane.
	minS, maxS := trisSignedRange(tris, pl)
	if minS > workPlaneEps {
		front = buildUncutResult(r, tris, frame, hasColors, opts.CenterResult, opts.SkipCap)
		return front, Result{}, nil
	}
	if maxS < -workPlaneEps {
		back = buildUncutResult(r, tris, frame, hasColors, opts.CenterResult, opts.SkipCap)
		return Result{}, back, nil
	}

	var bud fractureBudget
	frontTris, backTris, err := splitTrisByPlane(tris, pl, workPlaneEps, true, true, &bud)
	if err != nil {
		return Result{}, Result{}, err
	}
	if !opts.SkipCap {
		if len(frontTris) > 0 {
			frontTris, err = capSideTris(frontTris, pl, pl.normal.neg(), opts.InteriorMaterialID, float64(opts.CapUVScale), frame, &bud)
			if err != nil {
				return Result{}, Result{}, err
			}
		}
		if len(backTris) > 0 {
			backTris, err = capSideTris(backTris, pl, pl.normal, opts.InteriorMaterialID, float64(opts.CapUVScale), frame, &bud)
			if err != nil {
				return Result{}, Result{}, err
			}
		}
	}

	front = packSideResult(frontTris, frame, opts.CenterResult, opts.SkipCap, hasColors)
	back = packSideResult(backTris, frame, opts.CenterResult, opts.SkipCap, hasColors)
	return front, back, nil
}

// FractureVoronoi partitions a closed 3D mesh into watertight shards by
// clipping m against each Voronoi cell defined by sites. All source triangles
// receive material ID 0, and fracture cross-section triangles receive
// opts.InteriorMaterialID.
func FractureVoronoi(m mesh3d.Mesh, sites []math3d.Vec3, opts FractureOptions) ([]FractureShard, error) {
	return FractureVoronoiResult(Result{Mesh: m}, sites, opts)
}

// FractureVoronoiResult partitions a multi-material [Result] into watertight
// shards by clipping r against each Voronoi cell defined by sites, preserving
// each source triangle's MaterialID and assigning opts.InteriorMaterialID to
// fracture cross-section triangles.
func FractureVoronoiResult(r Result, sites []math3d.Vec3, opts FractureOptions) ([]FractureShard, error) {
	if !isFinite32(opts.CapUVScale) || opts.CapUVScale < 0 {
		return nil, fmt.Errorf("%w: cap UV scale %v must be finite and non-negative", ErrInvalidInput, opts.CapUVScale)
	}
	if !isFinite32(opts.MinShardVolume) || opts.MinShardVolume < 0 {
		return nil, fmt.Errorf("%w: min shard volume %v must be finite and non-negative", ErrInvalidInput, opts.MinShardVolume)
	}
	if len(sites) == 0 {
		return nil, fmt.Errorf("%w: voronoi fracture requires at least one site", ErrInvalidInput)
	}
	if len(sites) > maxVoronoiSites {
		return nil, fmt.Errorf("%w: %d voronoi sites exceed limit %d", ErrComplexityLimit, len(sites), maxVoronoiSites)
	}
	for i, s := range sites {
		if !s.IsFinite() {
			return nil, fmt.Errorf("%w: voronoi site %d is not finite", ErrInvalidInput, i)
		}
	}

	baseTris, baseBounds, frame, hasColors, err := extractMeshTris(r.Mesh, r.MaterialIDs)
	if err != nil {
		return nil, err
	}

	volScale := frame.ext * frame.ext * frame.ext
	baseVolWork, baseCentroidWork := trisVolumeAndCentroid(baseTris, baseBounds)
	minVolWork := max(1e-15, math.Abs(baseVolWork)*1e-9)
	if opts.MinShardVolume > 0 {
		minVolWork = float64(opts.MinShardVolume) / volScale
	}

	// Deduplicate coincident or nearly-coincident sites in the normalized working
	// frame while preserving the first site's original index. Because
	// workDedupEps (1e-6) is far above v3.norm()'s 1e-12 floor, surviving site
	// pairs always produce valid bisector normals at any mesh scale or offset.
	type uniqueSite struct {
		pos     v3
		origIdx int
	}
	const dedupEpsSq = workDedupEps * workDedupEps
	unique := make([]uniqueSite, 0, len(sites))
	for i, s := range sites {
		p := frame.toWork(v3From32(s))
		dup := false
		for _, prev := range unique {
			if p.sub(prev.pos).lenSq() <= dedupEpsSq {
				dup = true
				break
			}
		}
		if !dup {
			unique = append(unique, uniqueSite{pos: p, origIdx: i})
		}
	}

	// Single unique site: return the uncut input mesh as one shard.
	if len(unique) == 1 {
		volWorld := baseVolWork * volScale
		centroidWorld := frame.toWorld(baseCentroidWork)
		offset32 := centroidWorld.to32()
		vol32 := float32(volWorld)
		if !isFinite64(baseVolWork) || !isFinite64(volWorld) || !isFinite32(vol32) ||
			baseVolWork < minVolWork || !baseCentroidWork.finite() || !centroidWorld.finite() || !offset32.IsFinite() {
			return nil, nil
		}
		shardTris := slices.Clone(baseTris)
		res := trisToResult(shardTris, frame, baseCentroidWork, !opts.KeepWorldSpace, hasColors, false)
		if len(res.Mesh.Indices) == 0 {
			return nil, nil
		}
		return []FractureShard{{
			Mesh:        res.Mesh,
			MaterialIDs: res.MaterialIDs,
			Offset:      offset32,
			Volume:      vol32,
			Bounds:      res.Mesh.Bounds(),
			SiteIndex:   unique[0].origIdx,
		}}, nil
	}

	type neighbor struct {
		idx    int
		distSq float64
	}
	neighbors := make([]neighbor, 0, len(unique)-1)
	shards := make([]FractureShard, 0, len(unique))
	var bud fractureBudget
	totalOutputTris := 0

	for i, si := range unique {
		if err := bud.charge(len(baseTris)); err != nil {
			return nil, err
		}
		// Sort neighbors by ascending distance so the nearest bisectors shrink
		// the cell AABB first and distant planes are culled in O(1).
		neighbors = neighbors[:0]
		for j, sj := range unique {
			if i == j {
				continue
			}
			neighbors = append(neighbors, neighbor{
				idx:    j,
				distSq: sj.pos.sub(si.pos).lenSq(),
			})
		}
		slices.SortFunc(neighbors, func(a, b neighbor) int {
			return cmp.Or(cmp.Compare(a.distSq, b.distSq), cmp.Compare(a.idx, b.idx))
		})

		cellTris := slices.Clone(baseTris)
		cellBounds := baseBounds

		for _, nb := range neighbors {
			sj := unique[nb.idx]
			diff := sj.pos.sub(si.pos)
			n, ok := diff.norm()
			if !ok {
				continue
			}
			mid := si.pos.add(sj.pos).scale(0.5)
			pl := plane{normal: n, w: n.dot(mid)}

			minS, maxS := aabbSignedRange(cellBounds, pl)
			if maxS < -workPlaneEps {
				// Entire cell lies strictly inside this half-space.
				continue
			}
			if minS > workPlaneEps {
				// Entire cell lies outside this half-space; shard is empty.
				cellTris = nil
				break
			}

			_, backTris, err := splitTrisByPlane(cellTris, pl, workPlaneEps, false, true, &bud)
			if err != nil {
				return nil, err
			}
			if len(backTris) == 0 {
				cellTris = nil
				break
			}
			capped, err := capSideTris(backTris, pl, pl.normal, opts.InteriorMaterialID, float64(opts.CapUVScale), frame, &bud)
			if err != nil {
				return nil, err
			}
			cellTris = capped
			cellBounds = trisBounds64(cellTris)
			if !cellBounds.valid {
				cellTris = nil
				break
			}
		}

		if len(cellTris) == 0 {
			continue
		}
		volWork, centroidWork := trisVolumeAndCentroid(cellTris, cellBounds)
		volWorld := volWork * volScale
		centroidWorld := frame.toWorld(centroidWork)
		offset32 := centroidWorld.to32()
		vol32 := float32(volWorld)
		if !isFinite64(volWork) || !isFinite64(volWorld) || !isFinite32(vol32) ||
			volWork < minVolWork || !centroidWork.finite() || !centroidWorld.finite() || !offset32.IsFinite() {
			continue
		}
		res := trisToResult(cellTris, frame, centroidWork, !opts.KeepWorldSpace, hasColors, true)
		if len(res.Mesh.Indices) == 0 {
			continue
		}
		totalOutputTris += len(res.Mesh.Indices) / 3
		if totalOutputTris > maxFractureOutputTris {
			return nil, fmt.Errorf("%w: fracture exceeded %d output triangles", ErrComplexityLimit, maxFractureOutputTris)
		}
		shards = append(shards, FractureShard{
			Mesh:        res.Mesh,
			MaterialIDs: res.MaterialIDs,
			Offset:      offset32,
			Volume:      vol32,
			Bounds:      res.Mesh.Bounds(),
			SiteIndex:   si.origIdx,
		})
	}
	return shards, nil
}

// GenerateVoronoiSites returns count deterministic pseudo-random points
// uniformly distributed inside bounds using SplitMix64 seeded with seed.
// Returns nil when count <= 0 or bounds is empty or non-finite.
func GenerateVoronoiSites(bounds math3d.AABB, count int, seed uint64) []math3d.Vec3 {
	if count <= 0 || bounds.Empty() || !bounds.IsFinite() {
		return nil
	}
	state := seed
	nextUnit := func() float64 {
		state += 0x9e3779b97f4a7c15
		z := state
		z = (z ^ (z >> 30)) * 0xbf58476d1ce4e5b9
		z = (z ^ (z >> 27)) * 0x94d049bb133111eb
		z ^= z >> 31
		return float64(z>>11) * (1.0 / (1 << 53))
	}
	minX, minY, minZ := float64(bounds.Min.X), float64(bounds.Min.Y), float64(bounds.Min.Z)
	spanX := float64(bounds.Max.X) - minX
	spanY := float64(bounds.Max.Y) - minY
	spanZ := float64(bounds.Max.Z) - minZ

	out := make([]math3d.Vec3, count)
	for i := range count {
		out[i] = math3d.Vec3{
			X: float32(minX + nextUnit()*spanX),
			Y: float32(minY + nextUnit()*spanY),
			Z: float32(minZ + nextUnit()*spanZ),
		}
	}
	return out
}

func parseSlicePlane(p math3d.Plane) (plane, error) {
	nRaw := v3From32(p.Normal)
	dRaw := float64(p.D)
	if !nRaw.finite() || !isFinite64(dRaw) {
		return plane{}, fmt.Errorf("%w: slice plane must have finite normal and D", ErrInvalidInput)
	}
	nLen := math.Sqrt(nRaw.lenSq())
	if nLen <= 1e-12 || !isFinite64(nLen) {
		return plane{}, fmt.Errorf("%w: slice plane normal must be non-zero", ErrInvalidInput)
	}
	inv := 1.0 / nLen
	// math3d.Plane satisfies Normal·p + D = 0, while internal plane uses normal·p = w.
	return plane{normal: nRaw.scale(inv), w: -dRaw * inv}, nil
}

func extractMeshTris(m mesh3d.Mesh, matIDs []int) ([]tri64, aabb64, workFrame, bool, error) {
	if err := m.Validate(); err != nil {
		return nil, aabb64{}, workFrame{}, false, fmt.Errorf("%w: %w", ErrInvalidInput, err)
	}
	indexed := len(m.Indices) > 0
	triCount := len(m.Positions) / 3
	if indexed {
		triCount = len(m.Indices) / 3
	}
	if triCount == 0 {
		return nil, aabb64{}, workFrame{}, false, fmt.Errorf("%w: mesh contains no triangles", ErrInvalidInput)
	}
	if triCount > maxPolygonBudget {
		return nil, aabb64{}, workFrame{}, false, fmt.Errorf("%w: mesh has %d triangles, exceeding limit %d", ErrComplexityLimit, triCount, maxPolygonBudget)
	}
	if len(matIDs) != 0 && len(matIDs) != triCount {
		return nil, aabb64{}, workFrame{}, false, fmt.Errorf("%w: %d material IDs for %d triangles", ErrInvalidInput, len(matIDs), triCount)
	}

	// Compute world-space AABB over referenced vertices to construct the
	// centered unit-extent working frame before evaluating triangle normals.
	var worldBounds aabb64
	for ti := range triCount {
		var ia, ib, ic uint32
		if indexed {
			ia, ib, ic = m.Indices[ti*3], m.Indices[ti*3+1], m.Indices[ti*3+2]
		} else {
			ia, ib, ic = uint32(ti*3), uint32(ti*3+1), uint32(ti*3+2)
		}
		worldBounds = expandAABB64(worldBounds, v3From32(m.Positions[ia]))
		worldBounds = expandAABB64(worldBounds, v3From32(m.Positions[ib]))
		worldBounds = expandAABB64(worldBounds, v3From32(m.Positions[ic]))
	}
	ext := max(worldBounds.max.x-worldBounds.min.x, max(worldBounds.max.y-worldBounds.min.y, worldBounds.max.z-worldBounds.min.z))
	if !worldBounds.valid || !isFinite64(ext) || ext <= 0 {
		return nil, aabb64{}, workFrame{}, false, fmt.Errorf("%w: mesh has zero bounding extent", ErrInvalidInput)
	}
	frame := workFrame{
		origin: worldBounds.min.add(worldBounds.max).scale(0.5),
		ext:    ext,
		invExt: 1.0 / ext,
	}

	hasNormals := len(m.Normals) == len(m.Positions)
	hasUVs := len(m.UVs) == len(m.Positions)
	hasColors := len(m.LinearColors) == len(m.Positions)

	vertexAt := func(idx uint32, workPos, worldPos, faceN v3) vertex {
		nrm := faceN
		if hasNormals {
			if n, ok := v3From32(m.Normals[idx]).norm(); ok {
				nrm = n
			}
		}
		var uv v2
		if hasUVs {
			uv = v2From32(m.UVs[idx])
		} else {
			uv = boxProjectUV(worldPos, faceN)
		}
		v := vertex{pos: workPos, nrm: nrm, uv: uv}
		if hasColors {
			v.tint = tintFromColor(m.LinearColors[idx])
		}
		return v
	}

	tris := make([]tri64, 0, triCount)
	var workBounds aabb64
	for ti := range triCount {
		var ia, ib, ic uint32
		if indexed {
			ia, ib, ic = m.Indices[ti*3], m.Indices[ti*3+1], m.Indices[ti*3+2]
		} else {
			ia, ib, ic = uint32(ti*3), uint32(ti*3+1), uint32(ti*3+2)
		}
		wa, wb, wc := v3From32(m.Positions[ia]), v3From32(m.Positions[ib]), v3From32(m.Positions[ic])
		pa, pb, pc := frame.toWork(wa), frame.toWork(wb), frame.toWork(wc)
		pl, ok := planeFromPoints(pa, pb, pc)
		if !ok {
			continue
		}
		mid := 0
		if len(matIDs) > 0 {
			mid = matIDs[ti]
		}
		tris = append(tris, tri64{
			v: [3]vertex{
				vertexAt(ia, pa, wa, pl.normal),
				vertexAt(ib, pb, wb, pl.normal),
				vertexAt(ic, pc, wc, pl.normal),
			},
			matID: mid,
		})
		workBounds = expandAABB64(workBounds, pa)
		workBounds = expandAABB64(workBounds, pb)
		workBounds = expandAABB64(workBounds, pc)
	}
	if len(tris) == 0 {
		return nil, aabb64{}, workFrame{}, false, fmt.Errorf("%w: mesh contains only degenerate triangles", ErrInvalidInput)
	}
	return tris, workBounds, frame, hasColors, nil
}

func expandAABB64(b aabb64, p v3) aabb64 {
	if !b.valid {
		return aabb64{min: p, max: p, valid: true}
	}
	b.min.x = min(b.min.x, p.x)
	b.min.y = min(b.min.y, p.y)
	b.min.z = min(b.min.z, p.z)
	b.max.x = max(b.max.x, p.x)
	b.max.y = max(b.max.y, p.y)
	b.max.z = max(b.max.z, p.z)
	return b
}

func trisBounds64(tris []tri64) aabb64 {
	var b aabb64
	for _, t := range tris {
		for k := range 3 {
			b = expandAABB64(b, t.v[k].pos)
		}
	}
	return b
}

func trisSignedRange(tris []tri64, pl plane) (minS, maxS float64) {
	minS = math.Inf(1)
	maxS = math.Inf(-1)
	for _, t := range tris {
		for k := range 3 {
			d := pl.normal.dot(t.v[k].pos) - pl.w
			if d < minS {
				minS = d
			}
			if d > maxS {
				maxS = d
			}
		}
	}
	return minS, maxS
}

func aabbSignedRange(b aabb64, pl plane) (minS, maxS float64) {
	pMin := v3{b.min.x, b.min.y, b.min.z}
	pMax := v3{b.max.x, b.max.y, b.max.z}
	if pl.normal.x < 0 {
		pMin.x, pMax.x = b.max.x, b.min.x
	}
	if pl.normal.y < 0 {
		pMin.y, pMax.y = b.max.y, b.min.y
	}
	if pl.normal.z < 0 {
		pMin.z, pMax.z = b.max.z, b.min.z
	}
	return pl.normal.dot(pMin) - pl.w, pl.normal.dot(pMax) - pl.w
}

func buildUncutResult(r Result, tris []tri64, frame workFrame, hasColors, center, skipCap bool) Result {
	m := r.Mesh
	if !center && len(m.Indices) > 0 && len(m.Normals) == len(m.Positions) && len(m.UVs) == len(m.Positions) {
		triCount := len(m.Indices) / 3
		matIDs := slices.Clone(r.MaterialIDs)
		if len(matIDs) == 0 {
			matIDs = make([]int, triCount)
		}
		return Result{
			Mesh: mesh3d.Mesh{
				Positions:    slices.Clone(m.Positions),
				Normals:      slices.Clone(m.Normals),
				UVs:          slices.Clone(m.UVs),
				Indices:      slices.Clone(m.Indices),
				Colors:       slices.Clone(m.Colors),
				LinearColors: slices.Clone(m.LinearColors),
				Tangents:     slices.Clone(m.Tangents),
				UV2s:         slices.Clone(m.UV2s),
			},
			MaterialIDs: matIDs,
		}
	}
	cp := slices.Clone(tris)
	return packSideResult(cp, frame, center, skipCap, hasColors)
}

func packSideResult(tris []tri64, frame workFrame, center, skipCap, hasColors bool) Result {
	if len(tris) == 0 {
		return Result{}
	}
	var centerWork v3
	if center {
		bounds := trisBounds64(tris)
		centerWork = bounds.min.add(bounds.max).scale(0.5)
		if !skipCap {
			if vol, centroid := trisVolumeAndCentroid(tris, bounds); isFinite64(vol) && vol > 0 && centroid.finite() {
				centerWork = centroid
			}
		}
	}
	return trisToResult(tris, frame, centerWork, center, hasColors, !skipCap)
}

// splitTrisByPlane partitions tris into front (signed distance >= 0) and back
// (signed distance <= 0) sub-triangles, splitting straddling triangles at exact
// plane intersections with canonical edge ordering.
func splitTrisByPlane(tris []tri64, pl plane, eps float64, wantFront, wantBack bool, bud *fractureBudget) (front, back []tri64, err error) {
	if err := bud.charge(len(tris)); err != nil {
		return nil, nil, err
	}
	if wantFront {
		front = make([]tri64, 0, len(tris))
	}
	if wantBack {
		back = make([]tri64, 0, len(tris))
	}
	for _, t := range tris {
		v := t.v
		var d [3]float64
		var s [3]int
		var nPos, nNeg int
		for k := range 3 {
			dk := pl.normal.dot(v[k].pos) - pl.w
			d[k] = dk
			if dk > eps {
				s[k] = 1
				nPos++
			} else if dk < -eps {
				s[k] = -1
				nNeg++
			}
		}
		if nPos == 0 && nNeg == 0 {
			fnUnit, ok := v[1].pos.sub(v[0].pos).cross(v[2].pos.sub(v[0].pos)).norm()
			if !ok {
				continue
			}
			dot := fnUnit.dot(pl.normal)
			if math.Abs(dot) > coplanarNormDot {
				// Genuine coplanar face: assign to the side whose outward normal matches it.
				if dot > 0 && wantBack {
					back = append(back, t)
				} else if dot < 0 && wantFront {
					front = append(front, t)
				}
				continue
			}
			// Non-coplanar thin rib or bevel strip fitting inside [-eps, +eps]:
			// reclassify by exact signed distance so perpendicular faces are split
			// or routed cleanly instead of being silently dropped.
			s = [3]int{}
			nPos, nNeg = 0, 0
			for k := range 3 {
				if d[k] > 0 {
					s[k] = 1
					nPos++
				} else if d[k] < 0 {
					s[k] = -1
					nNeg++
				}
			}
			if nPos == 0 && nNeg == 0 {
				if dot >= 0 && wantBack {
					back = append(back, t)
				} else if dot < 0 && wantFront {
					front = append(front, t)
				}
				continue
			}
		}
		if nNeg == 0 {
			if wantFront {
				front = append(front, t)
			}
			continue
		}
		if nPos == 0 {
			if wantBack {
				back = append(back, t)
			}
			continue
		}

		// Straddling triangle: rotate cyclically preserving winding so v[0] is
		// either the on-plane vertex (1-1-1 case) or the lone vertex on its side.
		hasOnPlane := nPos+nNeg == 2
		for range 2 {
			if (hasOnPlane && s[0] == 0) || (!hasOnPlane && s[0] != s[1] && s[0] != s[2]) {
				break
			}
			v = [3]vertex{v[1], v[2], v[0]}
			s = [3]int{s[1], s[2], s[0]}
		}

		if hasOnPlane {
			p12 := pl.splitEdge(v[1], v[2])
			tA := tri64{v: [3]vertex{v[0], v[1], p12}, matID: t.matID}
			tB := tri64{v: [3]vertex{v[0], p12, v[2]}, matID: t.matID}
			if s[1] > 0 {
				if wantFront {
					front = append(front, tA)
				}
				if wantBack {
					back = append(back, tB)
				}
			} else {
				if wantBack {
					back = append(back, tA)
				}
				if wantFront {
					front = append(front, tB)
				}
			}
			continue
		}

		p01 := pl.splitEdge(v[0], v[1])
		p02 := pl.splitEdge(v[0], v[2])
		lone := tri64{v: [3]vertex{v[0], p01, p02}, matID: t.matID}
		var q1, q2 tri64
		if p01.pos.sub(v[2].pos).lenSq() <= p02.pos.sub(v[1].pos).lenSq() {
			q1 = tri64{v: [3]vertex{p01, v[1], v[2]}, matID: t.matID}
			q2 = tri64{v: [3]vertex{p01, v[2], p02}, matID: t.matID}
		} else {
			q1 = tri64{v: [3]vertex{p01, v[1], p02}, matID: t.matID}
			q2 = tri64{v: [3]vertex{v[1], v[2], p02}, matID: t.matID}
		}
		if s[0] > 0 {
			if wantFront {
				front = append(front, lone)
			}
			if wantBack {
				back = append(back, q1, q2)
			}
		} else {
			if wantBack {
				back = append(back, lone)
			}
			if wantFront {
				front = append(front, q1, q2)
			}
		}
	}
	return front, back, nil
}

// posWelder interns 3D positions within eps using a 3D spatial hash with
// 27-neighbor lookup so grid-cell boundaries never split coincident vertices.
type posWelder struct {
	epsSq  float64
	invEps float64
	grid   map[[3]int64][]int
	pts    []v3
}

func newPosWelder(eps float64, capHint int) *posWelder {
	return &posWelder{
		epsSq:  eps * eps,
		invEps: 1.0 / eps,
		grid:   make(map[[3]int64][]int, capHint),
		pts:    make([]v3, 0, capHint),
	}
}

func (w *posWelder) intern(p v3) int {
	cx := int64(math.Floor(p.x * w.invEps))
	cy := int64(math.Floor(p.y * w.invEps))
	cz := int64(math.Floor(p.z * w.invEps))
	bestID := -1
	bestDistSq := w.epsSq
	for dx := int64(-1); dx <= 1; dx++ {
		for dy := int64(-1); dy <= 1; dy++ {
			for dz := int64(-1); dz <= 1; dz++ {
				for _, id := range w.grid[[3]int64{cx + dx, cy + dy, cz + dz}] {
					d2 := w.pts[id].sub(p).lenSq()
					if d2 <= bestDistSq {
						bestDistSq = d2
						bestID = id
					}
				}
			}
		}
	}
	if bestID >= 0 {
		return bestID
	}
	id := len(w.pts)
	w.pts = append(w.pts, p)
	key := [3]int64{cx, cy, cz}
	w.grid[key] = append(w.grid[key], id)
	return id
}

// capSideTris finds unmatched directed boundary edges of sideTris lying on pl
// in the unit-extent working frame, stitches them into closed 2D loops in a
// right-handed tangent frame for capNormal, classifies outer loops vs holes,
// bridges holes, ear-clips in float64, and appends watertight cap triangles
// facing capNormal.
func capSideTris(sideTris []tri64, pl plane, capNormal v3, matID int, capUVScale float64, frame workFrame, bud *fractureBudget) ([]tri64, error) {
	if len(sideTris) == 0 {
		return sideTris, nil
	}
	if err := bud.charge(len(sideTris)); err != nil {
		return nil, err
	}
	const onPlaneTol = workPlaneEps * 2
	welder := newPosWelder(workWeldEps, len(sideTris))

	type dirEdge struct{ a, b int }
	edgeCount := make(map[dirEdge]int, len(sideTris))
	for ti := range sideTris {
		t := &sideTris[ti]
		var on [3]bool
		var vid [3]int
		for k := range 3 {
			if math.Abs(pl.normal.dot(t.v[k].pos)-pl.w) <= onPlaneTol {
				on[k] = true
				vid[k] = welder.intern(t.v[k].pos)
				t.v[k].pos = welder.pts[vid[k]]
			}
		}
		for k := range 3 {
			k2 := (k + 1) % 3
			if on[k] && on[k2] && vid[k] != vid[k2] {
				edgeCount[dirEdge{vid[k], vid[k2]}]++
			}
		}
	}

	// Collect unmatched mesh edges a->b and emit reversed cap edges b->a so
	// every cut boundary edge is paired with its exact opposite half-edge.
	type capHalfEdge struct {
		to   int
		used bool
	}
	out := make(map[int][]capHalfEdge)
	totalCapEdges := 0

	// Sort keys deterministically so loop extraction order never depends on map iteration.
	edges := make([]dirEdge, 0, len(edgeCount))
	for e, cnt := range edgeCount {
		if cnt > edgeCount[dirEdge{e.b, e.a}] {
			edges = append(edges, e)
		}
	}
	if len(edges) == 0 {
		return sideTris, nil
	}
	slices.SortFunc(edges, func(x, y dirEdge) int {
		return cmp.Or(cmp.Compare(x.a, y.a), cmp.Compare(x.b, y.b))
	})
	for _, e := range edges {
		net := edgeCount[e] - edgeCount[dirEdge{e.b, e.a}]
		for range net {
			out[e.b] = append(out[e.b], capHalfEdge{to: e.a})
			totalCapEdges++
		}
	}
	if totalCapEdges < 3 {
		return sideTris, nil
	}

	// Build a right-handed orthonormal frame (capU, capV, capNormal) with capU × capV = capNormal.
	ref := v3{1, 0, 0}
	if math.Abs(capNormal.x) > 0.9 {
		ref = v3{0, 1, 0}
	}
	capU, _ := ref.cross(capNormal).norm()
	capV := capNormal.cross(capU)

	pt2D := make([]v2, len(welder.pts))
	for id, p := range welder.pts {
		pt2D[id] = v2{p.dot(capU), p.dot(capV)}
	}

	// Sort outgoing neighbors and start vertices deterministically.
	startVerts := make([]int, 0, len(out))
	for v, list := range out {
		slices.SortFunc(list, func(a, b capHalfEdge) int { return cmp.Compare(a.to, b.to) })
		out[v] = list
		startVerts = append(startVerts, v)
	}
	slices.Sort(startVerts)

	var rawLoops [][]int
	for _, start := range startVerts {
		for {
			list := out[start]
			firstIdx := -1
			for idx := range list {
				if !list[idx].used {
					firstIdx = idx
					break
				}
			}
			if firstIdx < 0 {
				break
			}
			list[firstIdx].used = true
			path := []int{start, list[firstIdx].to}
			for len(path) >= 2 {
				cur := path[len(path)-1]
				if cur == start {
					rawLoops = append(rawLoops, slices.Clone(path[:len(path)-1]))
					break
				}
				prev := path[len(path)-2]
				// Check if cur already appeared earlier in path (sub-loop at a pinch vertex).
				if subStart := slices.Index(path[:len(path)-1], cur); subStart > 0 {
					rawLoops = append(rawLoops, slices.Clone(path[subStart:len(path)-1]))
					path = path[:subStart+1]
					prev = path[len(path)-2]
				}
				cand := out[cur]
				bestIdx := -1
				bestTurn := math.Inf(1)
				for idx := range cand {
					if cand[idx].used {
						continue
					}
					turn := cwTurn(pt2D[prev], pt2D[cur], pt2D[cand[idx].to])
					if turn < bestTurn {
						bestTurn = turn
						bestIdx = idx
					}
				}
				if bestIdx < 0 {
					// Open chain (non-watertight input); discard gracefully.
					break
				}
				cand[bestIdx].used = true
				path = append(path, cand[bestIdx].to)
			}
		}
	}

	// Clean loops, filter zero-area slivers, and compute UV bounds.
	type capLoop struct {
		vids   []int
		pts    []v2
		area   float64
		sample v2
	}
	minU, maxU := math.Inf(1), math.Inf(-1)
	minV, maxV := math.Inf(1), math.Inf(-1)
	for _, vid := range startVerts {
		p := pt2D[vid]
		minU, maxU = min(minU, p.x), max(maxU, p.x)
		minV, maxV = min(minV, p.y), max(maxV, p.y)
	}
	capSpan := max(maxU-minU, maxV-minV)
	if capSpan <= 1e-12 {
		return sideTris, nil
	}
	minLoopArea := 1e-12 * capSpan * capSpan

	loops := make([]capLoop, 0, len(rawLoops))
	for _, raw := range rawLoops {
		cleaned := cleanLoopVids(raw)
		if len(cleaned) < 3 {
			continue
		}
		pts := make([]v2, len(cleaned))
		for i, id := range cleaned {
			pts[i] = pt2D[id]
		}
		area := contourArea(pts)
		if math.Abs(area) <= minLoopArea {
			continue
		}
		loops = append(loops, capLoop{
			vids:   cleaned,
			pts:    pts,
			area:   area,
			sample: loopInteriorPoint(pts, area),
		})
	}
	if len(loops) == 0 {
		return sideTris, nil
	}

	// Classify nesting depth by even-odd containment.
	depth := make([]int, len(loops))
	for i := range loops {
		for j := range loops {
			if i == j || math.Abs(loops[j].area) <= math.Abs(loops[i].area) {
				continue
			}
			if pointInContour(loops[i].sample, loops[j].pts) {
				depth[i]++
			}
		}
	}
	for i := range loops {
		wantCCW := depth[i]%2 == 0
		if wantCCW != (loops[i].area > 0) {
			slices.Reverse(loops[i].vids)
			slices.Reverse(loops[i].pts)
			loops[i].area = -loops[i].area
		}
	}

	// Cap UV projection: world-scaled when CapUVScale > 0, else normalized [0, 1].
	var invW, invH float64
	if w := maxU - minU; w > 1e-12 {
		invW = 1.0 / w
	}
	if h := maxV - minV; h > 1e-12 {
		invH = 1.0 / h
	}
	originU := frame.origin.dot(capU)
	originV := frame.origin.dot(capV)
	capUV := func(p v2) v2 {
		if capUVScale > 0 {
			return v2{(originU + p.x*frame.ext) * capUVScale, (originV + p.y*frame.ext) * capUVScale}
		}
		return v2{(p.x - minU) * invW, (p.y - minV) * invH}
	}

	parentOf := func(j int) int {
		best := -1
		for i := range loops {
			if i == j || depth[i] != depth[j]-1 || math.Abs(loops[i].area) <= math.Abs(loops[j].area) {
				continue
			}
			if !pointInContour(loops[j].sample, loops[i].pts) {
				continue
			}
			if best < 0 || math.Abs(loops[i].area) < math.Abs(loops[best].area) {
				best = i
			}
		}
		return best
	}

	// Triangulate each outer loop together with its direct child holes.
	for i := range loops {
		if depth[i]%2 != 0 {
			continue
		}
		outer := loops[i]
		var holeLoops []capLoop
		combinedVerts := len(outer.vids)
		for j := range loops {
			if depth[j] == depth[i]+1 && parentOf(j) == i {
				holeLoops = append(holeLoops, loops[j])
				combinedVerts += len(loops[j].vids) + 2
			}
		}
		if combinedVerts > maxCapRingVertices {
			return nil, fmt.Errorf("%w: slice cross-section ring has %d vertices, exceeding limit %d", ErrComplexityLimit, combinedVerts, maxCapRingVertices)
		}

		// Normalize 2D coordinates to [-1, 1] before hole-bridging and ear-clipping
		// so triangulation tolerances are invariant to mesh scale and world offset.
		oMinX, oMaxX := outer.pts[0].x, outer.pts[0].x
		oMinY, oMaxY := outer.pts[0].y, outer.pts[0].y
		for _, p := range outer.pts[1:] {
			oMinX, oMaxX = min(oMinX, p.x), max(oMaxX, p.x)
			oMinY, oMaxY = min(oMinY, p.y), max(oMaxY, p.y)
		}
		cx, cy := (oMinX+oMaxX)*0.5, (oMinY+oMaxY)*0.5
		halfExtent := max(oMaxX-oMinX, oMaxY-oMinY) * 0.5
		if halfExtent <= 1e-12 {
			continue
		}
		invExt := 1.0 / halfExtent
		norm2 := func(p v2) v2 { return v2{(p.x - cx) * invExt, (p.y - cy) * invExt} }

		normOuter := make([]v2, len(outer.pts))
		for k, p := range outer.pts {
			normOuter[k] = norm2(p)
		}
		allVids := make([]int, len(outer.vids))
		copy(allVids, outer.vids)

		var normHoles [][]v2
		if len(holeLoops) > 0 {
			normHoles = make([][]v2, len(holeLoops))
			for h, hl := range holeLoops {
				nh := make([]v2, len(hl.pts))
				for k, p := range hl.pts {
					nh[k] = norm2(p)
				}
				normHoles[h] = nh
				allVids = append(allVids, hl.vids...)
			}
		}

		_, capTris, err := triangulateCapRegion(normOuter, normHoles, 1e-3)
		if err != nil {
			return nil, fmt.Errorf("csg: failed to triangulate slice cross-section: %w", err)
		}
		if err := bud.charge(len(capTris)); err != nil {
			return nil, err
		}
		for _, ct := range capTris {
			va, vb, vc := allVids[ct[0]], allVids[ct[1]], allVids[ct[2]]
			if va == vb || vb == vc || vc == va {
				continue
			}
			sideTris = append(sideTris, tri64{
				v: [3]vertex{
					{pos: welder.pts[va], nrm: capNormal, uv: capUV(pt2D[va])},
					{pos: welder.pts[vb], nrm: capNormal, uv: capUV(pt2D[vb])},
					{pos: welder.pts[vc], nrm: capNormal, uv: capUV(pt2D[vc])},
				},
				matID: matID,
			})
		}
	}

	return sideTris, nil
}

// triangulateCapRegion bridges holes into outer and ear-clips in float64,
// preferring ears wider than clear so collinear or near-collinear cut vertices
// connect across the cap interior instead of forming float32-fragile slivers.
func triangulateCapRegion(outer []v2, holes [][]v2, clear float64) ([]v2, [][3]int, error) {
	pts := slices.Clone(outer)
	ring := make([]int, len(outer))
	for i := range ring {
		ring[i] = i
	}
	if len(holes) > 0 {
		holeRings := make([][]int, len(holes))
		for k, h := range holes {
			base := len(pts)
			pts = append(pts, h...)
			holeRings[k] = make([]int, len(h))
			for i := range h {
				holeRings[k][i] = base + i
			}
		}
		slices.SortStableFunc(holeRings, func(a, b []int) int {
			return compareLeftmost(pts, a, b)
		})
		for _, h := range holeRings {
			var err error
			ring, err = bridgeHole(pts, ring, h)
			if err != nil {
				return nil, nil, err
			}
		}
	}
	tris, err := triangulateRing(pts, ring, clear)
	if err != nil {
		return nil, nil, err
	}
	return pts, tris, nil
}

// cwTurn returns the clockwise angle in (0, 2*pi] from ray (cur->prev) to ray
// (cur->nxt), which picks the sharpest left turn when walking prev -> cur -> nxt.
func cwTurn(prev, cur, nxt v2) float64 {
	angIn := math.Atan2(prev.y-cur.y, prev.x-cur.x)
	angOut := math.Atan2(nxt.y-cur.y, nxt.x-cur.x)
	d := angIn - angOut
	for d <= 0 {
		d += 2 * math.Pi
	}
	for d > 2*math.Pi {
		d -= 2 * math.Pi
	}
	return d
}

// cleanLoopVids removes consecutive duplicates and zero-width backtrack spikes
// (a -> b -> a) while preserving collinear boundary vertices so cap edges match
// side-wall edges without introducing T-junctions.
func cleanLoopVids(raw []int) []int {
	loop := slices.Clone(raw)
	for changed := true; changed && len(loop) >= 2; {
		changed = false
		out := make([]int, 0, len(loop))
		for _, id := range loop {
			if len(out) > 0 && out[len(out)-1] == id {
				changed = true
				continue
			}
			if len(out) >= 2 && out[len(out)-2] == id {
				out = out[:len(out)-1]
				changed = true
				continue
			}
			out = append(out, id)
		}
		for len(out) >= 2 && out[0] == out[len(out)-1] {
			out = out[:len(out)-1]
			changed = true
		}
		if len(out) >= 3 && out[len(out)-2] == out[0] {
			out = out[:len(out)-1]
			changed = true
		}
		if len(out) >= 3 && out[1] == out[len(out)-1] {
			out = out[1:]
			changed = true
		}
		loop = out
	}
	return loop
}

// loopInteriorPoint returns a point guaranteed to lie strictly inside the
// simple polygon pts by normalizing pts to [-1, 1] and taking the centroid of
// its first valid convex ear, mapped back to pt2D space.
func loopInteriorPoint(pts []v2, area float64) v2 {
	n := len(pts)
	if n < 3 {
		return v2{}
	}
	minX, maxX := pts[0].x, pts[0].x
	minY, maxY := pts[0].y, pts[0].y
	for _, p := range pts[1:] {
		minX, maxX = min(minX, p.x), max(maxX, p.x)
		minY, maxY = min(minY, p.y), max(maxY, p.y)
	}
	cx, cy := (minX+maxX)*0.5, (minY+maxY)*0.5
	halfExt := max(maxX-minX, maxY-minY) * 0.5
	if halfExt <= 0 || !isFinite64(halfExt) {
		return pts[0]
	}
	invExt := 1.0 / halfExt

	ccw := make([]v2, n)
	for i := range n {
		src := pts[i]
		if area < 0 {
			src = pts[n-1-i]
		}
		ccw[i] = v2{(src.x - cx) * invExt, (src.y - cy) * invExt}
	}
	for i := range n {
		a := ccw[(i+n-1)%n]
		b := ccw[i]
		c := ccw[(i+1)%n]
		if cross2D(a, b, c) <= 1e-12 {
			continue
		}
		blocked := false
		for j := range n {
			if j == (i+n-1)%n || j == i || j == (i+1)%n {
				continue
			}
			if pointInTri2D(ccw[j], a, b, c) {
				blocked = true
				break
			}
		}
		if !blocked {
			mx := (a.x + b.x + c.x) / 3.0
			my := (a.y + b.y + c.y) / 3.0
			return v2{cx + mx*halfExt, cy + my*halfExt}
		}
	}
	return pts[0]
}

// trisVolumeAndCentroid computes the exact signed volume and uniform-density
// volume centroid of a closed triangle mesh in the unit-extent working frame,
// shifted around bounds' center to avoid cancellation.
func trisVolumeAndCentroid(tris []tri64, bounds aabb64) (vol float64, centroid v3) {
	if len(tris) == 0 {
		return 0, v3{}
	}
	ref := bounds.min.add(bounds.max).scale(0.5)
	var v6Sum float64
	var cSum v3
	for _, t := range tris {
		a := t.v[0].pos.sub(ref)
		b := t.v[1].pos.sub(ref)
		c := t.v[2].pos.sub(ref)
		v6 := a.dot(b.cross(c))
		v6Sum += v6
		cSum = cSum.add(a.add(b).add(c).scale(v6))
	}
	vol = v6Sum / 6.0
	if math.Abs(v6Sum) > 1e-15 {
		centroid = ref.add(cSum.scale(1.0 / (4.0 * v6Sum)))
	} else {
		centroid = ref
	}
	return vol, centroid
}

// trisToResult heals optional T-junctions in the unit-extent working frame,
// transforms vertices back to world space (or centered local space around
// centerWork when centered is true), and packs them into an indexed Result.
func trisToResult(tris []tri64, frame workFrame, centerWork v3, centered, emitColors, heal bool) Result {
	if len(tris) == 0 {
		return Result{}
	}
	if heal {
		tris = healTJunctions(tris)
	}
	if !emitColors {
		for _, t := range tris {
			if t.v[0].tint != (tint{}) || t.v[1].tint != (tint{}) || t.v[2].tint != (tint{}) {
				emitColors = true
				break
			}
		}
	}

	type vertKey struct {
		px, py, pz uint32
		nx, ny, nz uint32
		u, v       uint32
		tint       [4]uint32
	}
	cleanZero := func(f float32) float32 {
		if f == 0 {
			return 0
		}
		return f
	}
	cleanVec3 := func(v math3d.Vec3) math3d.Vec3 {
		return math3d.Vec3{X: cleanZero(v.X), Y: cleanZero(v.Y), Z: cleanZero(v.Z)}
	}
	cleanVec2 := func(v math3d.Vec2) math3d.Vec2 {
		return math3d.Vec2{X: cleanZero(v.X), Y: cleanZero(v.Y)}
	}
	makeKey := func(p, n math3d.Vec3, uv math3d.Vec2, t tint) vertKey {
		return vertKey{
			px: math.Float32bits(p.X), py: math.Float32bits(p.Y), pz: math.Float32bits(p.Z),
			nx: math.Float32bits(n.X), ny: math.Float32bits(n.Y), nz: math.Float32bits(n.Z),
			u: math.Float32bits(uv.X), v: math.Float32bits(uv.Y),
			tint: [4]uint32{math.Float32bits(t[0]), math.Float32bits(t[1]), math.Float32bits(t[2]), math.Float32bits(t[3])},
		}
	}

	var res Result
	res.Mesh.Positions = make([]math3d.Vec3, 0, len(tris)*2)
	res.Mesh.Normals = make([]math3d.Vec3, 0, len(tris)*2)
	res.Mesh.UVs = make([]math3d.Vec2, 0, len(tris)*2)
	if emitColors {
		res.Mesh.LinearColors = make([]math3d.Vec4, 0, len(tris)*2)
	}
	res.Mesh.Indices = make([]uint32, 0, len(tris)*3)
	res.MaterialIDs = make([]int, 0, len(tris))
	vertMap := make(map[vertKey]uint32, len(tris)*2)

	for _, t := range tris {
		// Evaluate face normal in working space so small-scale meshes do not underflow.
		fn64, okFN := t.v[1].pos.sub(t.v[0].pos).cross(t.v[2].pos.sub(t.v[0].pos)).norm()
		if !okFN {
			continue
		}
		fnUnit := fn64.to32()

		var idx [3]uint32
		valid := true
		for k := range 3 {
			var pos64 v3
			if centered {
				pos64 = t.v[k].pos.sub(centerWork).scale(frame.ext)
			} else {
				pos64 = frame.toWorld(t.v[k].pos)
			}
			pos := pos64.to32()
			nrm := t.v[k].nrm.to32()
			uv := t.v[k].uv.to32()
			if !isFinite32(pos.X) || !isFinite32(pos.Y) || !isFinite32(pos.Z) {
				valid = false
				break
			}
			if !isFinite32(nrm.X) || !isFinite32(nrm.Y) || !isFinite32(nrm.Z) || nrm.LenSq() <= 1e-10 {
				nrm = fnUnit
			} else {
				nrm = nrm.Norm()
			}
			if !isFinite32(uv.X) || !isFinite32(uv.Y) {
				uv = math3d.Vec2{}
			}
			pos = cleanVec3(pos)
			nrm = cleanVec3(nrm)
			uv = cleanVec2(uv)
			vt := t.v[k].tint
			for i := range vt {
				if !isFinite32(vt[i]) {
					vt[i] = 0
				}
				vt[i] = cleanZero(vt[i])
			}
			key := makeKey(pos, nrm, uv, vt)
			id, ok := vertMap[key]
			if !ok {
				id = uint32(len(res.Mesh.Positions))
				vertMap[key] = id
				res.Mesh.Positions = append(res.Mesh.Positions, pos)
				res.Mesh.Normals = append(res.Mesh.Normals, nrm)
				res.Mesh.UVs = append(res.Mesh.UVs, uv)
				if emitColors {
					res.Mesh.LinearColors = append(res.Mesh.LinearColors, vt.color())
				}
			}
			idx[k] = id
		}
		if !valid || idx[0] == idx[1] || idx[1] == idx[2] || idx[2] == idx[0] {
			continue
		}
		// Ensure triangle positions did not collapse to identical float32 vertices.
		pa, pb, pc := res.Mesh.Positions[idx[0]], res.Mesh.Positions[idx[1]], res.Mesh.Positions[idx[2]]
		if pa == pb || pb == pc || pc == pa {
			continue
		}
		res.Mesh.Indices = append(res.Mesh.Indices, idx[0], idx[1], idx[2])
		res.MaterialIDs = append(res.MaterialIDs, t.matID)
	}
	if len(res.Mesh.Indices) == 0 {
		return Result{}
	}
	return res
}

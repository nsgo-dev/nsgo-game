package render3d

import (
	"cmp"
	"encoding/binary"
	"errors"
	"fmt"
	"math"
	"slices"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
)

// ErrInvalidMeshlet is wrapped by validation and build errors returned by
// [BuildMeshlets], [MeshletAsset], and [MeshletCuller].
var ErrInvalidMeshlet = errors.New("render3d: invalid meshlet")

const (
	// MeshletMaxTriangles is the hardware-friendly triangle capacity of one
	// meshlet cluster (64 triangles = 192 vertex pulls). Clusters with fewer
	// live triangles pad their remaining slots with degenerate zero-area
	// triangles so a single DrawIndirect call can rasterize all visible
	// clusters across arbitrary meshes, instances, and LOD depths.
	MeshletMaxTriangles = 64
	// MeshletPaddedVertices is the fixed vertex count per cluster in
	// [MeshletAsset.PaddedIndices] (MeshletMaxTriangles * 3 = 192).
	MeshletPaddedVertices = MeshletMaxTriangles * 3
	// DefaultMeshletConeWeight balances spatial compactness against normal-cone
	// tightness during greedy meshlet clustering.
	DefaultMeshletConeWeight float32 = 0.25
	// DefaultMeshletGroupSize is the default number of sibling clusters merged
	// and simplified together at each step of the cluster hierarchy DAG (4-to-2
	// localized DAG split, matching UE5 Nanite).
	DefaultMeshletGroupSize = 4
	// DefaultMeshletMaxHierarchyLevels caps the depth of the cluster hierarchy DAG.
	DefaultMeshletMaxHierarchyLevels = 24
	// MeshletRootError is the sentinel ParentError stored on root clusters at
	// the top of the cluster hierarchy DAG so they remain active at arbitrarily
	// coarse screen-space error thresholds.
	MeshletRootError float32 = 3.0e38
	// MeshletClusterGPUBytes is the packed 80-byte (5 x vec4<f32>) GPU record
	// size per cluster in [GPUMeshletAsset].
	MeshletClusterGPUBytes = 80
)

// BoundingSphere is a 3D sphere enclosing a cluster or monotonic DAG LOD group.
type BoundingSphere struct {
	Center math3d.Vec3
	Radius float32
}

// NormalCone bounds the face normals of a [MeshletCluster] for perspective
// backface culling. When Cutoff >= 1, the cluster's normals span too wide an
// angle to cull and [NormalCone.Backfacing] always returns false.
//
// Otherwise, every triangle in the cluster is guaranteed backfacing from camera
// position eye whenever:
//
//	dot(sphere.Center - eye, Axis) >= Cutoff * length(sphere.Center - eye) + sphere.Radius
type NormalCone struct {
	Axis   math3d.Vec3
	Cutoff float32
}

// Backfacing reports whether every triangle inside sphere with normal bounded
// by c is strictly backfacing when viewed from perspective camera position eye.
func (c NormalCone) Backfacing(eye math3d.Vec3, sphere BoundingSphere) bool {
	if c.Cutoff >= 1 || sphere.Radius < 0 {
		return false
	}
	toCenter := sphere.Center.Sub(eye)
	dist := toCenter.Len()
	if dist <= sphere.Radius {
		return false
	}
	return toCenter.Dot(c.Axis) >= c.Cutoff*dist+sphere.Radius
}

// MeshletOptions configures [BuildMeshlets]. Zero values select sensible
// defaults matching [DefaultMeshletOptions] (except BuildHierarchy, which is an
// explicit bool; call [DefaultMeshletOptions] for full automatic LOD DAG
// generation).
type MeshletOptions struct {
	// MaxTriangles caps triangles per cluster in [1, MeshletMaxTriangles].
	// Zero defaults to [MeshletMaxTriangles] (64).
	MaxTriangles int
	// ConeWeight weights normal-cone alignment in [0, 1] during clustering.
	// Zero defaults to [DefaultMeshletConeWeight] (0.25); negative values are
	// rejected.
	ConeWeight float32
	// BuildHierarchy builds a seamless multi-level cluster hierarchy DAG on top
	// of the level-0 high-poly meshlets by grouping adjacent clusters and
	// simplifying interiors with locked group boundaries.
	BuildHierarchy bool
	// GroupSize is the target number of clusters per simplification group when
	// BuildHierarchy is true (defaults to [DefaultMeshletGroupSize] = 4).
	GroupSize int
	// MaxHierarchyLevels caps the number of hierarchy simplification levels
	// when BuildHierarchy is true (defaults to [DefaultMeshletMaxHierarchyLevels] = 24).
	MaxHierarchyLevels int
	// PruneSubPixelGroups assigns finite screen-space ParentError bounds to
	// minor secondary material groups (such as thin mullions, handrails, trim,
	// or small fixtures in multi-material assets) while keeping primary
	// structural massing groups immortal (MeshletRootError), eliminating
	// sub-pixel micro-triangle shimmering at extreme distances.
	PruneSubPixelGroups bool
}

// DefaultMeshletOptions returns the recommended [MeshletOptions] with 64-triangle
// clusters, automatic multi-level cluster hierarchy LOD DAG, and sub-pixel
// secondary detail group pruning enabled.
func DefaultMeshletOptions() MeshletOptions {
	return MeshletOptions{
		MaxTriangles:        MeshletMaxTriangles,
		ConeWeight:          DefaultMeshletConeWeight,
		BuildHierarchy:      true,
		GroupSize:           DefaultMeshletGroupSize,
		MaxHierarchyLevels:  DefaultMeshletMaxHierarchyLevels,
		PruneSubPixelGroups: true,
	}
}

// Validate checks opts. Every error wraps [ErrInvalidMeshlet].
func (opts MeshletOptions) Validate() error {
	if opts.MaxTriangles < 0 || opts.MaxTriangles > MeshletMaxTriangles {
		return fmt.Errorf("%w: MaxTriangles %d must be in [0, %d]", ErrInvalidMeshlet, opts.MaxTriangles, MeshletMaxTriangles)
	}
	if !finite(opts.ConeWeight) || opts.ConeWeight < 0 || opts.ConeWeight > 1 {
		return fmt.Errorf("%w: ConeWeight %v must be in [0, 1]", ErrInvalidMeshlet, opts.ConeWeight)
	}
	if opts.GroupSize < 0 || opts.GroupSize == 1 {
		return fmt.Errorf("%w: GroupSize %d must be 0 (default) or >= 2", ErrInvalidMeshlet, opts.GroupSize)
	}
	if opts.MaxHierarchyLevels < 0 {
		return fmt.Errorf("%w: MaxHierarchyLevels %d must not be negative", ErrInvalidMeshlet, opts.MaxHierarchyLevels)
	}
	return nil
}

// MeshletCluster describes one cluster node in a [MeshletAsset]'s flat cluster
// array (either a level-0 original high-poly leaf or a simplified ancestor).
//
// In a hierarchy DAG, every cluster can be tested independently in parallel: a
// cluster belongs to the active watertight LOD cut for screen-space error
// threshold T (in pixels) iff:
//
//	projectedError(SelfLODSphere, SelfError) <= T < projectedError(ParentLODSphere, ParentError)
type MeshletCluster struct {
	// PaddedIndexOffset is the starting index in [MeshletAsset.PaddedIndices]
	// (always clusterIndex * [MeshletPaddedVertices]).
	PaddedIndexOffset uint32
	// TriangleCount is the number of live (non-padded) triangles in [1, 64].
	TriangleCount uint32
	// Level is 0 for original high-poly clusters and 1..MaxLevel for simplified
	// DAG ancestor clusters.
	Level uint32
	// MaterialIndex is the material slot from [Mesh.Groups] (0 when ungrouped).
	MaterialIndex int
	// BoundSphere tightly encloses this cluster's triangles for frustum,
	// normal-cone, and Hi-Z occlusion culling.
	BoundSphere BoundingSphere
	// Cone bounds this cluster's triangle normals for backface culling.
	Cone NormalCone
	// SelfLODSphere and SelfError define the monotonic screen-space error at
	// which this cluster becomes valid (SelfError == 0 for Level 0 leaves).
	SelfLODSphere BoundingSphere
	SelfError     float32
	// ParentLODSphere and ParentError define the monotonic screen-space error
	// at which this cluster is replaced by its simplified parent group
	// (ParentError == [MeshletRootError] for root clusters).
	ParentLODSphere BoundingSphere
	ParentError     float32
}

// MeshletAsset holds welded shared vertex data, padded per-cluster vertex
// indices, and the flat [MeshletCluster] DAG built by [BuildMeshlets].
type MeshletAsset struct {
	// Positions, Normals, and UVs store the welded vertex pool shared across
	// every cluster and LOD level (len == VertexCount).
	Positions []math3d.Vec3
	Normals   []math3d.Vec3
	UVs       []math3d.Vec2
	// VertexBytes stores the interleaved 32-byte [MeshVertexStride] buffer
	// (pos.xyz, normal.xyz, uv.xy) ready for GPU vertex-pulling upload.
	VertexBytes []byte
	VertexCount uint32
	// PaddedIndices stores len(Clusters) * [MeshletPaddedVertices] global
	// vertex indices into Positions/VertexBytes. Live triangles occupy the
	// first TriangleCount*3 entries of each 192-index slice; remaining slots
	// repeat degenerate (v0, v0, v0) triangles.
	PaddedIndices []uint32
	// Clusters lists all level-0 leaves followed by simplified DAG levels.
	Clusters []MeshletCluster
	// MaxLevel is the highest hierarchy level present in Clusters (0 when
	// BuildHierarchy is false or the mesh fits in a single cluster).
	MaxLevel uint32
	// FinestTriangles is the total live triangle count at Level 0 (full detail).
	FinestTriangles uint32
	// CoarsestTriangles is the total live triangle count at the root DAG cut.
	CoarsestTriangles uint32
	// Bounds is the object-space axis-aligned bounding box of the asset.
	Bounds math3d.AABB
}

// Validate checks structural invariants of a. Every error wraps [ErrInvalidMeshlet].
func (a *MeshletAsset) Validate() error {
	if a == nil {
		return fmt.Errorf("%w: nil MeshletAsset", ErrInvalidMeshlet)
	}
	if a.VertexCount == 0 || len(a.Positions) != int(a.VertexCount) ||
		len(a.Normals) != int(a.VertexCount) || len(a.UVs) != int(a.VertexCount) {
		return fmt.Errorf("%w: vertex slice lengths (%d/%d/%d) do not match VertexCount %d",
			ErrInvalidMeshlet, len(a.Positions), len(a.Normals), len(a.UVs), a.VertexCount)
	}
	if len(a.VertexBytes) != int(a.VertexCount)*MeshVertexStride {
		return fmt.Errorf("%w: VertexBytes length %d != %d", ErrInvalidMeshlet, len(a.VertexBytes), int(a.VertexCount)*MeshVertexStride)
	}
	if len(a.Clusters) == 0 {
		return fmt.Errorf("%w: no clusters", ErrInvalidMeshlet)
	}
	if len(a.PaddedIndices) != len(a.Clusters)*MeshletPaddedVertices {
		return fmt.Errorf("%w: PaddedIndices length %d != %d", ErrInvalidMeshlet, len(a.PaddedIndices), len(a.Clusters)*MeshletPaddedVertices)
	}
	for ci, c := range a.Clusters {
		if c.PaddedIndexOffset != uint32(ci*MeshletPaddedVertices) {
			return fmt.Errorf("%w: cluster %d PaddedIndexOffset %d != %d", ErrInvalidMeshlet, ci, c.PaddedIndexOffset, ci*MeshletPaddedVertices)
		}
		if c.TriangleCount == 0 || c.TriangleCount > MeshletMaxTriangles {
			return fmt.Errorf("%w: cluster %d TriangleCount %d out of range", ErrInvalidMeshlet, ci, c.TriangleCount)
		}
		if !finite(c.SelfError) || !finite(c.ParentError) || c.SelfError < 0 || c.ParentError <= c.SelfError {
			return fmt.Errorf("%w: cluster %d invalid error range [%v, %v)", ErrInvalidMeshlet, ci, c.SelfError, c.ParentError)
		}
		base := int(c.PaddedIndexOffset)
		for k := range MeshletPaddedVertices {
			if a.PaddedIndices[base+k] >= a.VertexCount {
				return fmt.Errorf("%w: cluster %d index %d out of bounds (%d >= %d)",
					ErrInvalidMeshlet, ci, k, a.PaddedIndices[base+k], a.VertexCount)
			}
		}
	}
	return nil
}

type weldedVertKey struct {
	px, py, pz uint32
	nx, ny, nz uint32
	ux, uy     uint32
}

func makeWeldedVertKey(p, n math3d.Vec3, uv math3d.Vec2) weldedVertKey {
	return weldedVertKey{
		px: normFloat32Bits(p.X), py: normFloat32Bits(p.Y), pz: normFloat32Bits(p.Z),
		nx: normFloat32Bits(n.X), ny: normFloat32Bits(n.Y), nz: normFloat32Bits(n.Z),
		ux: normFloat32Bits(uv.X), uy: normFloat32Bits(uv.Y),
	}
}

type meshletPool struct {
	vertMap   map[weldedVertKey]uint32
	positions []math3d.Vec3
	normals   []math3d.Vec3
	uvs       []math3d.Vec2
	bounds    math3d.AABB
}

func newMeshletPool(capHint int) *meshletPool {
	return &meshletPool{
		vertMap:   make(map[weldedVertKey]uint32, capHint),
		positions: make([]math3d.Vec3, 0, capHint),
		normals:   make([]math3d.Vec3, 0, capHint),
		uvs:       make([]math3d.Vec2, 0, capHint),
		bounds:    math3d.AABBEmpty(),
	}
}

func (p *meshletPool) addVertex(pos, norm math3d.Vec3, uv math3d.Vec2) uint32 {
	k := makeWeldedVertKey(pos, norm, uv)
	if id, ok := p.vertMap[k]; ok {
		return id
	}
	id := uint32(len(p.positions))
	p.vertMap[k] = id
	p.positions = append(p.positions, pos)
	p.normals = append(p.normals, norm)
	p.uvs = append(p.uvs, uv)
	p.bounds = p.bounds.ExpandPoint(pos)
	return id
}

// BuildMeshlets partitions m into spatially compact 64-triangle meshlet
// clusters with bounding spheres and backface normal cones, and (when
// [MeshletOptions.BuildHierarchy] is true) constructs a multi-level seamless
// cluster hierarchy LOD DAG using border-locked QEM simplification.
func BuildMeshlets(m Mesh, opts MeshletOptions) (*MeshletAsset, error) {
	if err := m.Validate(); err != nil {
		return nil, err
	}
	if err := opts.Validate(); err != nil {
		return nil, err
	}
	maxTris := opts.MaxTriangles
	if maxTris <= 0 {
		maxTris = MeshletMaxTriangles
	}
	coneWeight := opts.ConeWeight
	if coneWeight == 0 {
		coneWeight = DefaultMeshletConeWeight
	}
	groupSize := opts.GroupSize
	if groupSize <= 0 {
		groupSize = DefaultMeshletGroupSize
	}
	maxLevels := opts.MaxHierarchyLevels
	if maxLevels <= 0 {
		maxLevels = DefaultMeshletMaxHierarchyLevels
	}

	hasNormals := len(m.Normals) == len(m.Positions)
	hasUVs := len(m.UVs) == len(m.Positions)

	totalElems := len(m.Positions)
	if len(m.Indices) > 0 {
		totalElems = len(m.Indices)
	}
	groups := m.Groups
	if len(groups) == 0 {
		groups = []MeshGroup{{Start: 0, Count: uint32(totalElems), MaterialIndex: 0}}
	}

	pool := newMeshletPool(len(m.Positions))
	var allClusters []MeshletCluster
	var allPadded []uint32
	var finestTris uint32
	var coarsestTris uint32
	var maxLevel uint32

	appendCluster := func(triVerts []uint32, level uint32, matIdx int) int {
		triCount := uint32(len(triVerts) / 3)
		ci := len(allClusters)
		offset := uint32(len(allPadded))
		allPadded = append(allPadded, triVerts...)
		padV := triVerts[0]
		for rem := MeshletPaddedVertices - len(triVerts); rem > 0; rem-- {
			allPadded = append(allPadded, padV)
		}
		sphere, cone := computeClusterSphereAndCone(pool.positions, triVerts)
		allClusters = append(allClusters, MeshletCluster{
			PaddedIndexOffset: offset,
			TriangleCount:     triCount,
			Level:             level,
			MaterialIndex:     matIdx,
			BoundSphere:       sphere,
			Cone:              cone,
			SelfLODSphere:     sphere,
			SelfError:         0,
			ParentLODSphere:   sphere,
			ParentError:       MeshletRootError,
		})
		if level > maxLevel {
			maxLevel = level
		}
		return ci
	}

	type groupRootRecord struct {
		roots         []int
		area          float64
		maxCompVisErr float32
	}
	var groupRecords []groupRootRecord

	for _, g := range groups {
		if g.Count == 0 {
			continue
		}
		groupTriIndices := make([]uint32, 0, g.Count)
		var groupArea float64
		end := int(g.Start + g.Count)
		for idx := int(g.Start); idx < end; idx += 3 {
			var i0, i1, i2 uint32
			if len(m.Indices) > 0 {
				i0, i1, i2 = m.Indices[idx], m.Indices[idx+1], m.Indices[idx+2]
			} else {
				i0, i1, i2 = uint32(idx), uint32(idx+1), uint32(idx+2)
			}
			p0, p1, p2 := m.Positions[i0], m.Positions[i1], m.Positions[i2]
			cr := p1.Sub(p0).Cross(p2.Sub(p0))
			crLen := cr.Len()
			groupArea += 0.5 * float64(crLen)
			var n0, n1, n2 math3d.Vec3
			if hasNormals {
				n0, n1, n2 = m.Normals[i0], m.Normals[i1], m.Normals[i2]
			} else {
				fn := cr
				if crLen > 1e-12 {
					fn = cr.Scale(1.0 / crLen)
				}
				n0, n1, n2 = fn, fn, fn
			}
			var u0, u1, u2 math3d.Vec2
			if hasUVs {
				u0, u1, u2 = m.UVs[i0], m.UVs[i1], m.UVs[i2]
			}
			v0 := pool.addVertex(p0, n0, u0)
			v1 := pool.addVertex(p1, n1, u1)
			v2 := pool.addVertex(p2, n2, u2)
			groupTriIndices = append(groupTriIndices, v0, v1, v2)
		}
		if len(groupTriIndices) == 0 {
			continue
		}

		leafSlices := clusterizeTriangles(pool.positions, groupTriIndices, maxTris, coneWeight)
		active := make([]int, 0, len(leafSlices))
		for _, tv := range leafSlices {
			ci := appendCluster(tv, 0, g.MaterialIndex)
			finestTris += allClusters[ci].TriangleCount
			active = append(active, ci)
		}

		if opts.BuildHierarchy && len(active) > 1 {
			active = buildGroupHierarchyDAG(
				pool,
				&allClusters,
				&allPadded,
				appendCluster,
				active,
				g.MaterialIndex,
				maxTris,
				coneWeight,
				groupSize,
				maxLevels,
			)
		}

		groupRecords = append(groupRecords, groupRootRecord{
			roots:         active,
			area:          groupArea,
			maxCompVisErr: maxConnectedComponentVisualError(pool.positions, groupTriIndices),
		})
	}

	if opts.BuildHierarchy && opts.PruneSubPixelGroups && len(groupRecords) > 1 {
		var maxArea float64
		var maxCompErr float32
		for _, gr := range groupRecords {
			if gr.area > maxArea {
				maxArea = gr.area
			}
			if gr.maxCompVisErr > maxCompErr {
				maxCompErr = gr.maxCompVisErr
			}
		}
		for _, gr := range groupRecords {
			// Primary structural hull & roof groups (dominant surface area, or >= 22% area AND
			// large connected structural shell >= 35% of dominant component visual thickness)
			// remain immortal out to infinity; minor trim/mullion/fixture groups AND multi-quad
			// disconnected window/balcony groups prune cleanly once individual panes go sub-pixel.
			if maxArea <= 0 || gr.area >= maxArea*0.999 ||
				(gr.area >= maxArea*0.22 && (maxCompErr <= 0 || gr.maxCompVisErr >= maxCompErr*0.35)) {
				continue
			}
			visErr := max(gr.maxCompVisErr, 0.08)
			for _, ci := range gr.roots {
				minParent := allClusters[ci].SelfError*1.25 + max(allClusters[ci].SelfLODSphere.Radius*1e-3, 1e-4)
				allClusters[ci].ParentError = max(visErr, minParent)
			}
		}
	}

	for _, gr := range groupRecords {
		for _, ci := range gr.roots {
			if allClusters[ci].ParentError >= MeshletRootError*0.5 {
				coarsestTris += allClusters[ci].TriangleCount
			}
		}
	}
	if coarsestTris == 0 {
		for _, gr := range groupRecords {
			for _, ci := range gr.roots {
				coarsestTris += allClusters[ci].TriangleCount
			}
		}
	}

	if len(allClusters) == 0 {
		return nil, fmt.Errorf("%w: mesh produced zero clusters", ErrInvalidMeshlet)
	}

	vBytes := make([]byte, len(pool.positions)*MeshVertexStride)
	for i := range pool.positions {
		off := i * MeshVertexStride
		p := pool.positions[i]
		n := pool.normals[i]
		uv := pool.uvs[i]
		binary.LittleEndian.PutUint32(vBytes[off+0:], math.Float32bits(p.X))
		binary.LittleEndian.PutUint32(vBytes[off+4:], math.Float32bits(p.Y))
		binary.LittleEndian.PutUint32(vBytes[off+8:], math.Float32bits(p.Z))
		binary.LittleEndian.PutUint32(vBytes[off+12:], math.Float32bits(n.X))
		binary.LittleEndian.PutUint32(vBytes[off+16:], math.Float32bits(n.Y))
		binary.LittleEndian.PutUint32(vBytes[off+20:], math.Float32bits(n.Z))
		binary.LittleEndian.PutUint32(vBytes[off+24:], math.Float32bits(uv.X))
		binary.LittleEndian.PutUint32(vBytes[off+28:], math.Float32bits(uv.Y))
	}

	asset := &MeshletAsset{
		Positions:         pool.positions,
		Normals:           pool.normals,
		UVs:               pool.uvs,
		VertexBytes:       vBytes,
		VertexCount:       uint32(len(pool.positions)),
		PaddedIndices:     allPadded,
		Clusters:          allClusters,
		MaxLevel:          maxLevel,
		FinestTriangles:   finestTris,
		CoarsestTriangles: coarsestTris,
		Bounds:            pool.bounds,
	}
	if err := asset.Validate(); err != nil {
		return nil, err
	}
	return asset, nil
}

// clusterizeTriangles partitions triIndices (3*T global vertex indices) into
// spatially compact, normal-coherent clusters of at most maxTris triangles.
func clusterizeTriangles(positions []math3d.Vec3, triIndices []uint32, maxTris int, coneWeight float32) [][]uint32 {
	numTris := len(triIndices) / 3
	if numTris == 0 {
		return nil
	}
	if numTris <= maxTris {
		return [][]uint32{slices.Clone(triIndices)}
	}

	// Map 3D spatial position keys so hard-edged faces sharing geometric edges
	// still recognize adjacency across normal/UV splits.
	posIDs := make([]int32, 0, numTris*3)
	posKeyToID := make(map[posKey]int32, len(positions))
	triPos := make([][3]int32, numTris)
	centroids := make([]math3d.Vec3, numTris)
	triNormals := make([]math3d.Vec3, numTris)
	bmin := math3d.Vec3{X: float32(math.MaxFloat32), Y: float32(math.MaxFloat32), Z: float32(math.MaxFloat32)}
	bmax := math3d.Vec3{X: -float32(math.MaxFloat32), Y: -float32(math.MaxFloat32), Z: -float32(math.MaxFloat32)}

	nextPID := int32(0)
	for t := range numTris {
		i0, i1, i2 := triIndices[t*3], triIndices[t*3+1], triIndices[t*3+2]
		p0, p1, p2 := positions[i0], positions[i1], positions[i2]
		var tp [3]int32
		for k, p := range [3]math3d.Vec3{p0, p1, p2} {
			pk := makePosKey(p)
			pid, ok := posKeyToID[pk]
			if !ok {
				pid = nextPID
				nextPID++
				posKeyToID[pk] = pid
			}
			tp[k] = pid
		}
		triPos[t] = tp
		c := p0.Add(p1).Add(p2).Scale(1.0 / 3.0)
		centroids[t] = c
		bmin = math3d.Vec3{X: min(bmin.X, c.X), Y: min(bmin.Y, c.Y), Z: min(bmin.Z, c.Z)}
		bmax = math3d.Vec3{X: max(bmax.X, c.X), Y: max(bmax.Y, c.Y), Z: max(bmax.Z, c.Z)}
		fn := p1.Sub(p0).Cross(p2.Sub(p0))
		if l := fn.Len(); l > 1e-12 {
			fn = fn.Scale(1.0 / l)
		}
		triNormals[t] = fn
	}
	_ = posIDs

	// Build compact spatial-position -> incident triangle adjacency.
	deg := make([]int32, nextPID)
	for t := range numTris {
		tp := triPos[t]
		deg[tp[0]]++
		if tp[1] != tp[0] {
			deg[tp[1]]++
		}
		if tp[2] != tp[0] && tp[2] != tp[1] {
			deg[tp[2]]++
		}
	}
	offs := make([]int32, nextPID+1)
	for i := range int(nextPID) {
		offs[i+1] = offs[i] + deg[i]
	}
	adj := make([]int32, offs[nextPID])
	cur := slices.Clone(offs[:nextPID])
	for t := range numTris {
		tp := triPos[t]
		adj[cur[tp[0]]] = int32(t)
		cur[tp[0]]++
		if tp[1] != tp[0] {
			adj[cur[tp[1]]] = int32(t)
			cur[tp[1]]++
		}
		if tp[2] != tp[0] && tp[2] != tp[1] {
			adj[cur[tp[2]]] = int32(t)
			cur[tp[2]]++
		}
	}

	// Sort triangles by 30-bit 3D Morton code of centroids for coherent seed selection.
	ext := bmax.Sub(bmin)
	invX := float32(0)
	if ext.X > 1e-12 {
		invX = 1023.0 / ext.X
	}
	invY := float32(0)
	if ext.Y > 1e-12 {
		invY = 1023.0 / ext.Y
	}
	invZ := float32(0)
	if ext.Z > 1e-12 {
		invZ = 1023.0 / ext.Z
	}
	type mortonTri struct {
		code uint32
		tri  int32
	}
	order := make([]mortonTri, numTris)
	for t := range numTris {
		c := centroids[t]
		qx := uint32(math3d.Clamp((c.X-bmin.X)*invX, 0, 1023))
		qy := uint32(math3d.Clamp((c.Y-bmin.Y)*invY, 0, 1023))
		qz := uint32(math3d.Clamp((c.Z-bmin.Z)*invZ, 0, 1023))
		order[t] = mortonTri{code: morton3D10(qx, qy, qz), tri: int32(t)}
	}
	slices.SortFunc(order, func(a, b mortonTri) int {
		if c := cmp.Compare(a.code, b.code); c != 0 {
			return c
		}
		return cmp.Compare(a.tri, b.tri)
	})

	invDiag := float32(1.0)
	if d := ext.Len(); d > 1e-6 {
		invDiag = 1.0 / d
	}

	used := make([]bool, numTris)
	inClusterPos := make([]uint32, nextPID)
	candStamp := make([]uint32, numTris)
	var gen uint32
	var frontier []int32
	out := make([][]uint32, 0, (numTris+maxTris-1)/maxTris)
	seedCursor := 0

	for remaining := numTris; remaining > 0; {
		for seedCursor < numTris && used[order[seedCursor].tri] {
			seedCursor++
		}
		if seedCursor >= numTris {
			break
		}
		seed := order[seedCursor].tri

		gen += 2
		posTag := gen
		candTag := gen + 1
		frontier = frontier[:0]

		clusterTris := make([]uint32, 0, min(maxTris, remaining)*3)
		var sumC math3d.Vec3
		var sumN math3d.Vec3
		count := 0

		addTri := func(t int32) {
			used[t] = true
			remaining--
			count++
			clusterTris = append(clusterTris, triIndices[int(t)*3], triIndices[int(t)*3+1], triIndices[int(t)*3+2])
			sumC = sumC.Add(centroids[t])
			sumN = sumN.Add(triNormals[t])
			tp := triPos[t]
			for _, pid := range tp {
				inClusterPos[pid] = posTag
			}
			for _, pid := range tp {
				for _, nb := range adj[offs[pid]:offs[pid+1]] {
					if !used[nb] && candStamp[nb] != candTag {
						candStamp[nb] = candTag
						frontier = append(frontier, nb)
					}
				}
			}
		}

		addTri(seed)

		for count < maxTris && remaining > 0 {
			avgC := sumC.Scale(1.0 / float32(count))
			avgN := sumN
			if nl := avgN.Len(); nl > 1e-6 {
				avgN = avgN.Scale(1.0 / nl)
			}

			bestIdx := -1
			bestTri := int32(-1)
			bestScore := -float32(math.MaxFloat32)

			// Compact consumed triangles from frontier while scoring live candidates.
			w := 0
			for i := range frontier {
				cand := frontier[i]
				if used[cand] {
					continue
				}
				tp := triPos[cand]
				shared := 0
				if inClusterPos[tp[0]] == posTag {
					shared++
				}
				if tp[1] != tp[0] && inClusterPos[tp[1]] == posTag {
					shared++
				}
				if tp[2] != tp[0] && tp[2] != tp[1] && inClusterPos[tp[2]] == posTag {
					shared++
				}
				distScore := -centroids[cand].Sub(avgC).Len() * invDiag * 4.0
				coneScore := triNormals[cand].Dot(avgN) * coneWeight
				score := float32(shared)*1.5 + distScore + coneScore
				if score > bestScore {
					bestScore = score
					bestIdx = w
					bestTri = cand
				}
				frontier[w] = cand
				w++
			}
			frontier = frontier[:w]

			if bestIdx < 0 {
				// Disconnected component: pick the nearest unused triangle from a local Morton window.
				for seedCursor < numTris && used[order[seedCursor].tri] {
					seedCursor++
				}
				if seedCursor >= numTris {
					break
				}
				bestDistSq := float32(math.MaxFloat32)
				limit := min(numTris, seedCursor+32)
				for k := seedCursor; k < limit; k++ {
					t := order[k].tri
					if used[t] {
						continue
					}
					dSq := centroids[t].Sub(avgC).LenSq()
					if dSq < bestDistSq {
						bestDistSq = dSq
						bestTri = t
					}
				}
				if bestTri < 0 {
					break
				}
			}

			addTri(bestTri)
		}

		out = append(out, clusterTris)
	}

	return out
}

func morton3D10(x, y, z uint32) uint32 {
	return (expandBits10(x) << 2) | (expandBits10(y) << 1) | expandBits10(z)
}

func expandBits10(v uint32) uint32 {
	v &= 0x000003ff
	v = (v | (v << 16)) & 0x030000ff
	v = (v | (v << 8)) & 0x0300f00f
	v = (v | (v << 4)) & 0x030c30c3
	v = (v | (v << 2)) & 0x09249249
	return v
}

func computeClusterSphereAndCone(positions []math3d.Vec3, triVerts []uint32) (BoundingSphere, NormalCone) {
	if len(triVerts) < 3 {
		return BoundingSphere{}, NormalCone{Cutoff: 1}
	}
	pts := make([]math3d.Vec3, len(triVerts))
	normals := make([]math3d.Vec3, 0, len(triVerts)/3)
	for i := 0; i < len(triVerts); i += 3 {
		p0 := positions[triVerts[i]]
		p1 := positions[triVerts[i+1]]
		p2 := positions[triVerts[i+2]]
		pts[i], pts[i+1], pts[i+2] = p0, p1, p2
		fn := p1.Sub(p0).Cross(p2.Sub(p0))
		if l := fn.Len(); l > 1e-12 {
			normals = append(normals, fn.Scale(1.0/l))
		}
	}
	sphere := computeTightBoundingSphere(pts)
	if len(normals) == 0 {
		return sphere, NormalCone{Cutoff: 1}
	}
	nsphere := computeTightBoundingSphere(normals)
	axis := nsphere.Center
	axisLen := axis.Len()
	if axisLen <= 1e-6 {
		return sphere, NormalCone{Cutoff: 1}
	}
	axis = axis.Scale(1.0 / axisLen)
	minDot := float32(1.0)
	for _, n := range normals {
		if d := n.Dot(axis); d < minDot {
			minDot = d
		}
	}
	// Mirrors meshoptimizer: cones wider than ~168 degrees (minDot <= 0.1) are
	// marked non-cullable (Cutoff = 1).
	if minDot <= 0.1 {
		return sphere, NormalCone{Axis: axis, Cutoff: 1}
	}
	sinHalf := float32(math.Sqrt(max(0, 1.0-float64(minDot)*float64(minDot))))
	cutoff := min(float32(1.0), sinHalf+1e-4)
	return sphere, NormalCone{Axis: axis, Cutoff: cutoff}
}

func computeTightBoundingSphere(pts []math3d.Vec3) BoundingSphere {
	if len(pts) == 0 {
		return BoundingSphere{}
	}
	minX, maxX := pts[0], pts[0]
	minY, maxY := pts[0], pts[0]
	minZ, maxZ := pts[0], pts[0]
	for _, p := range pts[1:] {
		if p.X < minX.X {
			minX = p
		}
		if p.X > maxX.X {
			maxX = p
		}
		if p.Y < minY.Y {
			minY = p
		}
		if p.Y > maxY.Y {
			maxY = p
		}
		if p.Z < minZ.Z {
			minZ = p
		}
		if p.Z > maxZ.Z {
			maxZ = p
		}
	}
	dx := maxX.Sub(minX).LenSq()
	dy := maxY.Sub(minY).LenSq()
	dz := maxZ.Sub(minZ).LenSq()
	pA, pB := minX, maxX
	if dy > dx && dy >= dz {
		pA, pB = minY, maxY
	} else if dz > dx && dz > dy {
		pA, pB = minZ, maxZ
	}
	center := pA.Add(pB).Scale(0.5)
	radius := pB.Sub(center).Len()

	for _, p := range pts {
		d := p.Sub(center)
		distSq := d.LenSq()
		if distSq > radius*radius {
			dist := float32(math.Sqrt(float64(distSq)))
			newR := 0.5 * (radius + dist)
			shift := (newR - radius) / dist
			center = center.Add(d.Scale(shift))
			radius = newR
		}
	}
	// Final exact radius pass with conservative float32 margin.
	maxRSq := float32(0)
	for _, p := range pts {
		if dSq := p.Sub(center).LenSq(); dSq > maxRSq {
			maxRSq = dSq
		}
	}
	radius = float32(math.Sqrt(float64(maxRSq))) * (1.0 + 1e-5)
	return BoundingSphere{Center: center, Radius: radius}
}

// mergeBoundingSpheres computes a sphere strictly enclosing every sphere in list
// so ||out.Center - s.Center|| + s.Radius <= out.Radius holds up to float32 rounding.
func mergeBoundingSpheres(spheres []BoundingSphere) BoundingSphere {
	if len(spheres) == 0 {
		return BoundingSphere{}
	}
	cur := spheres[0]
	for _, s := range spheres[1:] {
		d := s.Center.Sub(cur.Center)
		dist := d.Len()
		if dist+s.Radius <= cur.Radius {
			continue
		}
		if dist+cur.Radius <= s.Radius {
			cur = s
			continue
		}
		newR := 0.5 * (cur.Radius + dist + s.Radius)
		if dist > 1e-12 {
			cur.Center = cur.Center.Add(d.Scale((newR - cur.Radius) / dist))
		}
		cur.Radius = newR
	}
	// Guarantee exact triangle-inequality containment ||C_G - C_i|| + R_i <= R_G
	// for monotonic DAG projected-error evaluation.
	reqR := cur.Radius
	for _, s := range spheres {
		need := s.Center.Sub(cur.Center).Len() + s.Radius
		if need > reqR {
			reqR = need
		}
	}
	cur.Radius = reqR*(1.0+1e-5) + 1e-6
	return cur
}

// buildGroupHierarchyDAG iteratively groups adjacent active clusters, simplifies
// each group's interior with locked cross-group boundary vertices, and stamps
// monotonic (SelfLODSphere, SelfError, ParentLODSphere, ParentError) transitions.
func buildGroupHierarchyDAG(
	pool *meshletPool,
	clusters *[]MeshletCluster,
	padded *[]uint32,
	appendCluster func(triVerts []uint32, level uint32, matIdx int) int,
	active []int,
	matIdx int,
	maxTris int,
	coneWeight float32,
	groupSize int,
	maxLevels int,
) []int {
	permissiveCollapseDone := false

	for level := uint32(1); int(level) <= maxLevels && len(active) > 1; level++ {
		var groups [][]int
		forceWholeMerge := permissiveCollapseDone
		if forceWholeMerge || len(active) <= groupSize {
			groups = [][]int{slices.Clone(active)}
		} else {
			groups = partitionActiveClusters(pool.positions, *clusters, *padded, active, groupSize, int(level))
		}

		// Determine every 3D spatial vertex shared by two or more distinct groups.
		// Locking those vertices (plus open borders when len(groups) > 1) ensures
		// zero T-junctions or cracks when adjacent groups cut at different levels.
		var lockedPos map[posKey]struct{}
		if len(groups) > 1 {
			firstGroup := make(map[posKey]int, len(active)*32)
			lockedPos = make(map[posKey]struct{})
			for gi, grp := range groups {
				for _, ci := range grp {
					c := (*clusters)[ci]
					end := int(c.PaddedIndexOffset + c.TriangleCount*3)
					for k := int(c.PaddedIndexOffset); k < end; k++ {
						pk := makePosKey(pool.positions[(*padded)[k]])
						if prev, seen := firstGroup[pk]; !seen {
							firstGroup[pk] = gi
						} else if prev != gi {
							lockedPos[pk] = struct{}{}
						}
					}
				}
			}
		}

		nextActive := make([]int, 0, len(active))
		reducedAny := false

		for _, grp := range groups {
			if len(grp) == 1 && len(groups) > 1 {
				nextActive = append(nextActive, grp[0])
				continue
			}

			var inTris int
			for _, ci := range grp {
				inTris += int((*clusters)[ci].TriangleCount)
			}
			if inTris <= 4 {
				nextActive = append(nextActive, grp...)
				continue
			}

			// Extract local sub-mesh for this cluster group.
			localMap := make(map[uint32]uint32, inTris*2)
			localPos := make([]math3d.Vec3, 0, inTris*2)
			localNorm := make([]math3d.Vec3, 0, inTris*2)
			localUV := make([]math3d.Vec2, 0, inTris*2)
			localIdx := make([]uint32, 0, inTris*3)

			for _, ci := range grp {
				c := (*clusters)[ci]
				end := int(c.PaddedIndexOffset + c.TriangleCount*3)
				for k := int(c.PaddedIndexOffset); k < end; k++ {
					gv := (*padded)[k]
					lv, ok := localMap[gv]
					if !ok {
						lv = uint32(len(localPos))
						localMap[gv] = lv
						localPos = append(localPos, pool.positions[gv])
						localNorm = append(localNorm, pool.normals[gv])
						localUV = append(localUV, pool.uvs[gv])
					}
					localIdx = append(localIdx, lv)
				}
			}

			targetTris := max(1, inTris/2)
			lockBorders := len(groups) > 1 && !forceWholeMerge
			res, err := simplifyGroupForDAG(localPos, localNorm, localUV, localIdx, lockedPos, targetTris, lockBorders, forceWholeMerge)
			outTris := len(res.indices) / 3
			if err != nil || outTris == 0 || outTris >= int(float32(inTris)*0.85) {
				nextActive = append(nextActive, grp...)
				continue
			}

			// Re-insert simplified triangles into the shared vertex pool and build parent clusters.
			parentTriVerts := make([]uint32, len(res.indices))
			hasOutNorm := len(res.normals) == len(res.positions)
			hasOutUV := len(res.uvs) == len(res.positions)
			for k, idx := range res.indices {
				var n math3d.Vec3
				if hasOutNorm {
					n = res.normals[idx]
				}
				var uv math3d.Vec2
				if hasOutUV {
					uv = res.uvs[idx]
				}
				parentTriVerts[k] = pool.addVertex(res.positions[idx], n, uv)
			}

			parentSlices := clusterizeTriangles(pool.positions, parentTriVerts, maxTris, coneWeight)
			if len(parentSlices) == 0 || (len(parentSlices) >= len(grp) && outTris >= inTris) {
				nextActive = append(nextActive, grp...)
				continue
			}

			parentIDs := make([]int, 0, len(parentSlices))
			spheresToMerge := make([]BoundingSphere, 0, len(grp)+len(parentSlices))
			maxChildErr := float32(0)
			for _, ci := range grp {
				cc := (*clusters)[ci]
				spheresToMerge = append(spheresToMerge, cc.SelfLODSphere)
				if cc.SelfError > maxChildErr {
					maxChildErr = cc.SelfError
				}
			}
			for _, ptv := range parentSlices {
				pi := appendCluster(ptv, level, matIdx)
				parentIDs = append(parentIDs, pi)
				spheresToMerge = append(spheresToMerge, (*clusters)[pi].BoundSphere)
			}

			groupSphere := mergeBoundingSpheres(spheresToMerge)
			minStep := max(groupSphere.Radius*1e-4, 1e-6)
			groupErr := max(maxChildErr+minStep, res.maxError)

			for _, ci := range grp {
				(*clusters)[ci].ParentLODSphere = groupSphere
				(*clusters)[ci].ParentError = groupErr
			}
			for _, pi := range parentIDs {
				(*clusters)[pi].SelfLODSphere = groupSphere
				(*clusters)[pi].SelfError = groupErr
				(*clusters)[pi].ParentLODSphere = groupSphere
				(*clusters)[pi].ParentError = MeshletRootError
			}

			nextActive = append(nextActive, parentIDs...)
			reducedAny = true
		}

		active = nextActive
		if !reducedAny {
			if !permissiveCollapseDone && len(active) > 1 {
				// Locked boundaries saturated (e.g. disconnected architectural details or
				// open foliage cards): merge the remaining frontier as one whole-cut group.
				permissiveCollapseDone = true
				continue
			}
			break
		}
		permissiveCollapseDone = false
	}

	return active
}

// simplifyGroupForDAG runs strict wedge-preserving QEM simplification first;
// when faceted hard-edge/UV seams or tiny disconnected architectural parts
// (such as window drip sills, mullions, or rooftop vents) block reduction, it
// falls back to permissive interior seam welding and error-bounded micro-part
// pruning while keeping every lockedPos boundary vertex bit-for-bit untouched.
func simplifyGroupForDAG(
	localPos []math3d.Vec3,
	localNorm []math3d.Vec3,
	localUV []math3d.Vec2,
	localIdx []uint32,
	lockedPos map[posKey]struct{},
	targetTris int,
	lockBorders bool,
	wholeFrontier bool,
) (simplifyOutput, error) {
	inTris := len(localIdx) / 3
	res, err := simplifyCore(simplifyInput{
		positions: localPos,
		normals:   localNorm,
		uvs:       localUV,
		indices:   localIdx,
		lockedPos: lockedPos,
	}, SimplifyOptions{
		TargetTriangles: targetTris,
		LockBorder:      lockBorders,
	})
	if err == nil && len(res.indices)/3 > 0 && len(res.indices)/3 < int(float32(inTris)*0.85) {
		return res, nil
	}

	// Step A: Error-bounded pruning of small disconnected components that do not
	// touch any cross-group lockedPos boundary vertex. Each pruned component's
	// full 3D bounding diameter (2*radius) is recorded into maxError so the DAG
	// never switches to the pruned level until the part projects below LODThresholdPx.
	workPos, workNorm, workUV, workIdx := localPos, localNorm, localUV, localIdx
	var pruneErr float32
	if prunedIdx, pErr, pruned := pruneDisconnectedMicroParts(workPos, workIdx, lockedPos, targetTris, wholeFrontier); pruned {
		workIdx = prunedIdx
		pruneErr = pErr
		// Try strict wedge-preserving QEM again on the remaining connected geometry.
		res2, err2 := simplifyCore(simplifyInput{
			positions: workPos,
			normals:   workNorm,
			uvs:       workUV,
			indices:   workIdx,
			lockedPos: lockedPos,
		}, SimplifyOptions{
			TargetTriangles: targetTris,
			LockBorder:      lockBorders,
		})
		if err2 == nil && len(res2.indices)/3 > 0 {
			res2.maxError = max(res2.maxError, pruneErr)
			if len(res2.indices)/3 < int(float32(inTris)*0.85) {
				return res2, nil
			}
			workPos, workNorm, workUV, workIdx = res2.positions, res2.normals, res2.uvs, res2.indices
			pruneErr = res2.maxError
		}
	}

	// Step B: Permissive interior seam collapse for faceted architectural meshes
	// (e.g. coplanar tiled wall quads or 90-degree box corners where >=3 wedges
	// meet). Cross-group lockedPos vertices remain strictly locked and restore
	// their exact original wedge attributes.
	posOnlyRes, errP := simplifyCore(simplifyInput{
		positions: workPos,
		indices:   workIdx,
		lockedPos: lockedPos,
	}, SimplifyOptions{
		TargetTriangles: targetTris,
		LockBorder:      lockBorders,
	})
	if errP != nil || len(posOnlyRes.indices)/3 == 0 {
		if len(workIdx) < len(localIdx) {
			return simplifyOutput{
				positions: workPos,
				normals:   workNorm,
				uvs:       workUV,
				indices:   workIdx,
				maxError:  pruneErr,
			}, nil
		}
		return res, err
	}

	// Reconstruct per-corner attributes: any corner matching an original vertex
	// sharing the same face-normal hemisphere keeps its exact original (normal, uv);
	// collapsed interior faceted faces get clean geometric face normals and nearest UV.
	type origCorner struct {
		n  math3d.Vec3
		uv math3d.Vec2
	}
	origByPos := make(map[posKey][]origCorner, len(localPos))
	for i, p := range localPos {
		pk := makePosKey(p)
		var n math3d.Vec3
		if i < len(localNorm) {
			n = localNorm[i]
		}
		var uv math3d.Vec2
		if i < len(localUV) {
			uv = localUV[i]
		}
		origByPos[pk] = append(origByPos[pk], origCorner{n: n, uv: uv})
	}

	outTris := len(posOnlyRes.indices) / 3
	outPos := make([]math3d.Vec3, 0, outTris*3)
	outNorm := make([]math3d.Vec3, 0, outTris*3)
	outUV := make([]math3d.Vec2, 0, outTris*3)
	outIdx := make([]uint32, 0, outTris*3)
	groupBounds := math3d.AABBEmpty()
	for _, p := range localPos {
		groupBounds = groupBounds.ExpandPoint(p)
	}

	for t := range outTris {
		p0 := posOnlyRes.positions[posOnlyRes.indices[t*3]]
		p1 := posOnlyRes.positions[posOnlyRes.indices[t*3+1]]
		p2 := posOnlyRes.positions[posOnlyRes.indices[t*3+2]]
		fn := p1.Sub(p0).Cross(p2.Sub(p0))
		if l := fn.Len(); l > 1e-12 {
			fn = fn.Scale(1.0 / l)
		}
		for _, p := range [3]math3d.Vec3{p0, p1, p2} {
			pk := makePosKey(p)
			bestN := fn
			var bestUV math3d.Vec2
			if cands := origByPos[pk]; len(cands) > 0 {
				bestDot := float32(-2.0)
				for _, cand := range cands {
					d := cand.n.Dot(fn)
					if d > bestDot {
						bestDot = d
						if bestDot > 0.85 {
							bestN = cand.n
						}
						bestUV = cand.uv
					}
				}
			}
			id := uint32(len(outPos))
			outPos = append(outPos, p)
			outNorm = append(outNorm, bestN)
			outUV = append(outUV, bestUV)
			outIdx = append(outIdx, id)
		}
	}

	// Small tie-breaking error for coplanar UV/normal seam merges so close-up views keep original panels.
	seamErr := groupBounds.Max.Sub(groupBounds.Min).Len() * 0.004
	return simplifyOutput{
		positions: outPos,
		normals:   outNorm,
		uvs:       outUV,
		indices:   outIdx,
		maxError:  max(pruneErr, max(posOnlyRes.maxError, seamErr)),
	}, nil
}

func pruneDisconnectedMicroParts(
	positions []math3d.Vec3,
	indices []uint32,
	lockedPos map[posKey]struct{},
	targetTris int,
	wholeFrontier bool,
) ([]uint32, float32, bool) {
	numTris := len(indices) / 3
	if numTris <= max(targetTris, 2) {
		return indices, 0, false
	}

	parent := make([]int32, numTris)
	for i := range numTris {
		parent[i] = int32(i)
	}
	find := func(x int32) int32 {
		for parent[x] != x {
			parent[x] = parent[parent[x]]
			x = parent[x]
		}
		return x
	}
	union := func(a, b int32) {
		ra, rb := find(a), find(b)
		if ra != rb {
			parent[rb] = ra
		}
	}

	firstTriByPos := make(map[posKey]int32, numTris*2)
	triTouchesLock := make([]bool, numTris)
	groupBounds := math3d.AABBEmpty()

	for t := range numTris {
		for k := range 3 {
			p := positions[indices[t*3+k]]
			groupBounds = groupBounds.ExpandPoint(p)
			pk := makePosKey(p)
			if len(lockedPos) > 0 {
				if _, ok := lockedPos[pk]; ok {
					triTouchesLock[t] = true
				}
			}
			if prev, seen := firstTriByPos[pk]; !seen {
				firstTriByPos[pk] = int32(t)
			} else {
				union(prev, int32(t))
			}
		}
	}

	type compInfo struct {
		root      int32
		tris      []int
		bmin      math3d.Vec3
		bmax      math3d.Vec3
		diameter  float32
		visualErr float32
		locked    bool
	}
	compMap := make(map[int32]*compInfo)
	for t := range numTris {
		r := find(int32(t))
		ci, ok := compMap[r]
		if !ok {
			p0 := positions[indices[t*3]]
			ci = &compInfo{root: r, bmin: p0, bmax: p0}
			compMap[r] = ci
		}
		ci.tris = append(ci.tris, t)
		if triTouchesLock[t] {
			ci.locked = true
		}
		for k := range 3 {
			p := positions[indices[t*3+k]]
			ci.bmin = math3d.Vec3{X: min(ci.bmin.X, p.X), Y: min(ci.bmin.Y, p.Y), Z: min(ci.bmin.Z, p.Z)}
			ci.bmax = math3d.Vec3{X: max(ci.bmax.X, p.X), Y: max(ci.bmax.Y, p.Y), Z: max(ci.bmax.Z, p.Z)}
		}
	}
	if len(compMap) <= 1 {
		return indices, 0, false
	}

	comps := make([]*compInfo, 0, len(compMap))
	largestIdx := 0
	largestDiam := float32(-1)
	for _, ci := range compMap {
		ext := ci.bmax.Sub(ci.bmin)
		ci.diameter = ext.Len()
		// Use cross-sectional thickness sqrt(e_min * e_mid) as visual screen error
		// so long thin architectural trim/sills prune once their thickness is sub-pixel.
		e0, e1, e2 := ext.X, ext.Y, ext.Z
		if e0 > e1 {
			e0, e1 = e1, e0
		}
		if e1 > e2 {
			e1, e2 = e2, e1
		}
		if e0 > e1 {
			e0, e1 = e1, e0
		}
		ci.visualErr = max(float32(math.Sqrt(float64(max(e0, 1e-4)*max(e1, 1e-4)))), ci.diameter*0.12)
		idx := len(comps)
		comps = append(comps, ci)
		if ci.diameter > largestDiam {
			largestDiam = ci.diameter
			largestIdx = idx
		}
	}
	// Never prune the largest structural component.
	comps[largestIdx].locked = true

	groupDiam := groupBounds.Max.Sub(groupBounds.Min).Len()
	maxPruneDiam := groupDiam * 0.45
	if wholeFrontier {
		maxPruneDiam = largestDiam * 0.65
	}

	slices.SortFunc(comps, func(a, b *compInfo) int {
		if c := cmp.Compare(a.diameter, b.diameter); c != 0 {
			return c
		}
		return cmp.Compare(a.root, b.root)
	})

	dropTri := make([]bool, numTris)
	liveTris := numTris
	var maxPrunedErr float32
	prunedAny := false

	for _, ci := range comps {
		if liveTris <= targetTris {
			break
		}
		if ci.locked || ci.diameter > maxPruneDiam {
			continue
		}
		if liveTris-len(ci.tris) < 1 {
			continue
		}
		for _, t := range ci.tris {
			dropTri[t] = true
		}
		liveTris -= len(ci.tris)
		if ci.visualErr > maxPrunedErr {
			maxPrunedErr = ci.visualErr
		}
		prunedAny = true
	}

	if !prunedAny {
		return indices, 0, false
	}
	out := make([]uint32, 0, liveTris*3)
	for t := range numTris {
		if !dropTri[t] {
			out = append(out, indices[t*3], indices[t*3+1], indices[t*3+2])
		}
	}
	return out, maxPrunedErr, true
}

func maxConnectedComponentVisualError(positions []math3d.Vec3, triVerts []uint32) float32 {
	numTris := len(triVerts) / 3
	if numTris == 0 {
		return 0
	}
	parent := make([]int32, numTris)
	for i := range numTris {
		parent[i] = int32(i)
	}
	find := func(x int32) int32 {
		for parent[x] != x {
			parent[x] = parent[parent[x]]
			x = parent[x]
		}
		return x
	}
	firstByPos := make(map[posKey]int32, numTris*2)
	for t := range numTris {
		for k := range 3 {
			pk := makePosKey(positions[triVerts[t*3+k]])
			if prev, ok := firstByPos[pk]; !ok {
				firstByPos[pk] = int32(t)
			} else {
				ra, rb := find(prev), find(int32(t))
				if ra != rb {
					parent[rb] = ra
				}
			}
		}
	}
	type boxPair struct {
		bmin, bmax math3d.Vec3
	}
	boxes := make(map[int32]boxPair)
	for t := range numTris {
		r := find(int32(t))
		bp, ok := boxes[r]
		if !ok {
			p0 := positions[triVerts[t*3]]
			bp = boxPair{bmin: p0, bmax: p0}
		}
		for k := range 3 {
			p := positions[triVerts[t*3+k]]
			bp.bmin = math3d.Vec3{X: min(bp.bmin.X, p.X), Y: min(bp.bmin.Y, p.Y), Z: min(bp.bmin.Z, p.Z)}
			bp.bmax = math3d.Vec3{X: max(bp.bmax.X, p.X), Y: max(bp.bmax.Y, p.Y), Z: max(bp.bmax.Z, p.Z)}
		}
		boxes[r] = bp
	}
	var maxVis float32
	for _, bp := range boxes {
		ext := bp.bmax.Sub(bp.bmin)
		e0, e1, e2 := ext.X, ext.Y, ext.Z
		if e0 > e1 {
			e0, e1 = e1, e0
		}
		if e1 > e2 {
			e1, e2 = e2, e1
		}
		if e0 > e1 {
			e0, e1 = e1, e0
		}
		vis := max(float32(math.Sqrt(float64(max(e0, 1e-4)*max(e1, 1e-4)))), ext.Len()*0.14)
		if vis > maxVis {
			maxVis = vis
		}
	}
	return maxVis
}

// partitionActiveClusters groups active clusters into connected spatial batches
// of up to groupSize clusters, alternating sweep axis/direction per level so
// locked group borders from level L land inside group interiors at level L+1.
func partitionActiveClusters(
	positions []math3d.Vec3,
	clusters []MeshletCluster,
	padded []uint32,
	active []int,
	groupSize int,
	level int,
) [][]int {
	n := len(active)
	if n <= groupSize {
		return [][]int{slices.Clone(active)}
	}

	// Build shared-boundary-vertex weights between active clusters.
	posOwners := make(map[posKey][]int, n*32)
	for ai, ci := range active {
		c := clusters[ci]
		end := int(c.PaddedIndexOffset + c.TriangleCount*3)
		for k := int(c.PaddedIndexOffset); k < end; k++ {
			pk := makePosKey(positions[padded[k]])
			owners := posOwners[pk]
			if len(owners) == 0 || owners[len(owners)-1] != ai {
				if !slices.Contains(owners, ai) {
					posOwners[pk] = append(owners, ai)
				}
			}
		}
	}

	adjWeights := make([]map[int]int, n)
	for i := range n {
		adjWeights[i] = make(map[int]int)
	}
	for _, owners := range posOwners {
		if len(owners) < 2 || len(owners) > 32 {
			continue
		}
		for i := 0; i < len(owners); i++ {
			for j := i + 1; j < len(owners); j++ {
				u, v := owners[i], owners[j]
				adjWeights[u][v]++
				adjWeights[v][u]++
			}
		}
	}

	// Order seeds along an alternating axis & parity shift per DAG level.
	axis := level % 3
	flip := (level & 1) != 0
	seedOrder := make([]int, n)
	for i := range n {
		seedOrder[i] = i
	}
	coordOf := func(ai int) float32 {
		c := clusters[active[ai]].BoundSphere.Center
		var v float32
		switch axis {
		case 0:
			v = c.X + 0.37*c.Z
		case 1:
			v = c.Z - 0.37*c.X
		default:
			v = c.Y + 0.29*c.X + 0.29*c.Z
		}
		if flip {
			return -v
		}
		return v
	}
	slices.SortFunc(seedOrder, func(a, b int) int {
		if c := cmp.Compare(coordOf(a), coordOf(b)); c != 0 {
			return c
		}
		return cmp.Compare(a, b)
	})

	assigned := make([]bool, n)
	sharedWithGroup := make([]int, n)
	var groups [][]int
	seedPtr := 0

	for remaining := n; remaining > 0; {
		for seedPtr < n && assigned[seedOrder[seedPtr]] {
			seedPtr++
		}
		if seedPtr >= n {
			break
		}
		seed := seedOrder[seedPtr]
		clear(sharedWithGroup)

		grp := make([]int, 0, min(groupSize, remaining))
		var sumCenter math3d.Vec3

		addMember := func(ai int) {
			assigned[ai] = true
			remaining--
			grp = append(grp, active[ai])
			sumCenter = sumCenter.Add(clusters[active[ai]].BoundSphere.Center)
			for nb, w := range adjWeights[ai] {
				if !assigned[nb] {
					sharedWithGroup[nb] += w
				}
			}
		}

		addMember(seed)

		for len(grp) < groupSize && remaining > 0 {
			avgCenter := sumCenter.Scale(1.0 / float32(len(grp)))
			bestAI := -1
			bestShared := 0
			bestDistSq := float32(math.MaxFloat32)

			for ai := range n {
				if assigned[ai] {
					continue
				}
				sh := sharedWithGroup[ai]
				dSq := clusters[active[ai]].BoundSphere.Center.Sub(avgCenter).LenSq()
				if sh > bestShared || (sh == bestShared && sh > 0 && dSq < bestDistSq) {
					bestAI = ai
					bestShared = sh
					bestDistSq = dSq
				}
			}
			if bestAI < 0 {
				// No edge-connected neighbor left: pick spatially closest unassigned cluster.
				for ai := range n {
					if assigned[ai] {
						continue
					}
					dSq := clusters[active[ai]].BoundSphere.Center.Sub(avgCenter).LenSq()
					if dSq < bestDistSq {
						bestDistSq = dSq
						bestAI = ai
					}
				}
			}
			if bestAI < 0 {
				break
			}
			addMember(bestAI)
		}

		groups = append(groups, grp)
	}

	return groups
}

// MeshletProjectedErrorPixels computes the projected screen-space geometric
// error in pixels of sphere with object-space geometric error err under
// worldScale, cameraPos, projScaleY (typically viewProj_or_proj[1][1] = cot(fovY/2)),
// and viewportHeightPx.
//
// Measuring distance to the bounding sphere's near surface (clamped >= 1e-4)
// guarantees monotonic DAG cut evaluation whenever a parent sphere encloses its
// children and has strictly larger error.
func MeshletProjectedErrorPixels(
	worldSphere BoundingSphere,
	worldError float32,
	cameraPos math3d.Vec3,
	projScaleY float32,
	viewportHeightPx float32,
) float32 {
	if worldError <= 0 {
		return 0
	}
	if worldError >= MeshletRootError*0.5 {
		return MeshletRootError
	}
	dist := max(worldSphere.Center.Sub(cameraPos).Len()-worldSphere.Radius, 1e-4)
	pxScale := 0.5 * max(projScaleY, 1e-4) * max(viewportHeightPx, 1.0)
	return (worldError * pxScale) / dist
}

// MeshletCPUSelectOptions configures [MeshletAsset.SelectClustersCPU] and
// [MeshletAsset.ExtractLODMesh].
type MeshletCPUSelectOptions struct {
	// Model transforms object-space clusters into world space (zero value
	// defaults to [math3d.Mat4Identity]).
	Model math3d.Mat4
	// ViewProj is the camera's view-projection matrix used for frustum culling
	// and deriving projection scale when ProjScaleY <= 0.
	ViewProj math3d.Mat4
	// CameraPos is the world-space camera position.
	CameraPos math3d.Vec3
	// ViewportHeight is the render target height in pixels (defaults to 1080 when <= 0).
	ViewportHeight float32
	// ProjScaleY is cot(fovY/2) (projection matrix M[1][1]); when <= 0 it is
	// derived from ViewProj.Row(1).XYZ().Len().
	ProjScaleY float32
	// LODThresholdPx is the maximum allowed screen-space geometric error in
	// pixels (defaults to 1.0 when <= 0).
	LODThresholdPx float32
	// DisableFrustumCull disables 6-plane frustum culling when true (useful for
	// inspecting full-object watertight LOD cuts).
	DisableFrustumCull bool
	// BackfaceCull enables perspective normal-cone backface culling.
	BackfaceCull bool
}

// SelectClustersCPU returns the indices into a.Clusters that belong to the
// active DAG LOD cut and survive optional frustum and normal-cone culling.
func (a *MeshletAsset) SelectClustersCPU(opts MeshletCPUSelectOptions) []uint32 {
	if a == nil || len(a.Clusters) == 0 {
		return nil
	}
	model := opts.Model
	if model == (math3d.Mat4{}) {
		model = math3d.Mat4Identity()
	}
	vpH := opts.ViewportHeight
	if vpH <= 0 {
		vpH = 1080
	}
	projScaleY := opts.ProjScaleY
	if projScaleY <= 0 {
		projScaleY = opts.ViewProj.Row(1).XYZ().Len()
		if projScaleY <= 0 {
			projScaleY = 1.0
		}
	}
	threshold := opts.LODThresholdPx
	if threshold <= 0 {
		threshold = 1.0
	}

	sx := math3d.Vec3{X: model[0], Y: model[1], Z: model[2]}.Len()
	sy := math3d.Vec3{X: model[4], Y: model[5], Z: model[6]}.Len()
	sz := math3d.Vec3{X: model[8], Y: model[9], Z: model[10]}.Len()
	maxScale := max(sx, max(sy, sz))
	if maxScale <= 0 {
		return nil
	}
	minScale := min(sx, min(sy, sz))
	uniformScale := minScale >= maxScale*0.999 && mat3DetPositive(model)

	var planes [6]math3d.Vec4
	if !opts.DisableFrustumCull {
		planes = extractCullFrustumPlanes(opts.ViewProj)
	}

	out := make([]uint32, 0, len(a.Clusters)/2+1)
	for ci := range a.Clusters {
		c := &a.Clusters[ci]

		selfSphere := transformBoundingSphere(model, maxScale, c.SelfLODSphere)
		parentSphere := transformBoundingSphere(model, maxScale, c.ParentLODSphere)
		selfProj := MeshletProjectedErrorPixels(selfSphere, c.SelfError*maxScale, opts.CameraPos, projScaleY, vpH)
		parentProj := MeshletProjectedErrorPixels(parentSphere, c.ParentError*maxScale, opts.CameraPos, projScaleY, vpH)
		if !(selfProj <= threshold && parentProj > threshold) {
			continue
		}

		worldBound := transformBoundingSphere(model, maxScale, c.BoundSphere)
		if !opts.DisableFrustumCull && !sphereFrustumVisible(worldBound, planes) {
			continue
		}
		if opts.BackfaceCull && uniformScale && c.Cone.Cutoff < 1 {
			worldAxis := transformDirNormalized(model, c.Cone.Axis)
			worldCone := NormalCone{Axis: worldAxis, Cutoff: c.Cone.Cutoff}
			if worldCone.Backfacing(opts.CameraPos, worldBound) {
				continue
			}
		}

		out = append(out, uint32(ci))
	}
	return out
}

// ExtractLODMesh materializes the active cluster cut returned by
// [MeshletAsset.SelectClustersCPU] as a standalone [Mesh] for verification,
// inspection, or non-storage-buffer draw submission.
func (a *MeshletAsset) ExtractLODMesh(opts MeshletCPUSelectOptions) Mesh {
	selected := a.SelectClustersCPU(opts)
	if len(selected) == 0 {
		return Mesh{}
	}
	remap := make(map[uint32]uint32, len(selected)*48)
	var out Mesh
	for _, ci := range selected {
		c := a.Clusters[ci]
		end := int(c.PaddedIndexOffset + c.TriangleCount*3)
		for k := int(c.PaddedIndexOffset); k < end; k++ {
			gv := a.PaddedIndices[k]
			lv, ok := remap[gv]
			if !ok {
				lv = uint32(len(out.Positions))
				remap[gv] = lv
				out.Positions = append(out.Positions, a.Positions[gv])
				out.Normals = append(out.Normals, a.Normals[gv])
				out.UVs = append(out.UVs, a.UVs[gv])
			}
			out.Indices = append(out.Indices, lv)
		}
	}
	return out
}

func transformBoundingSphere(m math3d.Mat4, maxScale float32, s BoundingSphere) BoundingSphere {
	p := s.Center
	cx := m[0]*p.X + m[4]*p.Y + m[8]*p.Z + m[12]
	cy := m[1]*p.X + m[5]*p.Y + m[9]*p.Z + m[13]
	cz := m[2]*p.X + m[6]*p.Y + m[10]*p.Z + m[14]
	return BoundingSphere{
		Center: math3d.Vec3{X: cx, Y: cy, Z: cz},
		Radius: s.Radius * maxScale,
	}
}

func transformDirNormalized(m math3d.Mat4, d math3d.Vec3) math3d.Vec3 {
	v := math3d.Vec3{
		X: m[0]*d.X + m[4]*d.Y + m[8]*d.Z,
		Y: m[1]*d.X + m[5]*d.Y + m[9]*d.Z,
		Z: m[2]*d.X + m[6]*d.Y + m[10]*d.Z,
	}
	if l := v.Len(); l > 1e-12 {
		return v.Scale(1.0 / l)
	}
	return d
}

func mat3DetPositive(m math3d.Mat4) bool {
	c0 := math3d.Vec3{X: m[0], Y: m[1], Z: m[2]}
	c1 := math3d.Vec3{X: m[4], Y: m[5], Z: m[6]}
	c2 := math3d.Vec3{X: m[8], Y: m[9], Z: m[10]}
	return c0.Cross(c1).Dot(c2) > 0
}

func sphereFrustumVisible(s BoundingSphere, planes [6]math3d.Vec4) bool {
	if !finite3(s.Center) || !finite(s.Radius) || s.Radius < 0 {
		return false
	}
	for _, p := range planes {
		dist := p.X*s.Center.X + p.Y*s.Center.Y + p.Z*s.Center.Z + p.W
		tol := float32(1e-5) * (1 + absf32(p.W))
		if dist < -s.Radius-tol {
			return false
		}
	}
	return true
}

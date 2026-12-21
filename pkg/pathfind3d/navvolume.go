package pathfind3d

import (
	"errors"
	"fmt"
	"math"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/pathfind"
)

const (
	// DefaultNavVolumeVoxelSize is the default finest leaf voxel edge length when neither
	// VoxelSize nor MaxDepth is specified.
	DefaultNavVolumeVoxelSize float32 = 1.0
	// DefaultNavVolumeMaxDepth is the default maximum octree subdivision depth (256^3 virtual voxels).
	DefaultNavVolumeMaxDepth = 8
	// MaxNavVolumeDepth is the hard upper cap on octree depth (1024^3 virtual grid) to prevent OOM.
	MaxNavVolumeDepth = 10
	// DefaultNavVolumeMaxNodes caps total allocated octree nodes to guard against unbounded memory growth.
	DefaultNavVolumeMaxNodes = 1 << 18
)

// ErrNavVolumeNodeLimit is returned when building or updating a NavVolume exceeds its configured MaxNodes limit.
var ErrNavVolumeNodeLimit = errors.New("pathfind3d: nav volume node limit exceeded")

// NavVolumeConfig configures a 3D Sparse Voxel Octree navigation volume.
type NavVolumeConfig struct {
	// Bounds is the world-space axis-aligned volume covered by the octree.
	// Must be finite with positive extent on all three axes (Max > Min).
	Bounds math3d.AABB
	// VoxelSize is the edge length of a finest-level (depth 0) cubic voxel in world units.
	// When <= 0 and MaxDepth > 0, VoxelSize is derived from the largest Bounds extent / (1 << MaxDepth).
	// When both VoxelSize and MaxDepth are <= 0, DefaultNavVolumeVoxelSize is used (scaled up if
	// needed to fit within DefaultNavVolumeMaxDepth).
	VoxelSize float32
	// MaxDepth is the maximum octree subdivision depth (root level), in [0, MaxNavVolumeDepth].
	// When <= 0, derived automatically from Bounds and VoxelSize.
	MaxDepth int
	// AgentRadius inflates obstacles by this clearance radius in world units using axis-aligned
	// (L-infinity) expansion during voxelization and region updates. Must be finite and >= 0.
	AgentRadius float32
	// MaxNodes caps the number of active octree nodes to prevent OOM on fine grids.
	// Zero uses DefaultNavVolumeMaxNodes.
	MaxNodes int
}

type navVolNodeState uint8

const (
	navVolFree navVolNodeState = iota
	navVolBlocked
	navVolMixed
)

type navVolClassify uint8

const (
	navVolClassifyFree navVolClassify = iota
	navVolClassifyPartial
	navVolClassifySolid
)

// NavVolumeCellState describes how an octree cell relates to obstacle geometry during custom
// classified volume builds (BuildNavVolumeClassified).
type NavVolumeCellState uint8

const (
	// NavVolumeCellFree indicates the cell contains no obstacle geometry.
	NavVolumeCellFree NavVolumeCellState = iota
	// NavVolumeCellPartial indicates the cell partially overlaps obstacle geometry and should subdivide.
	NavVolumeCellPartial
	// NavVolumeCellBlocked indicates the cell is completely inside solid obstacle geometry
	// and does not need further subdivision.
	NavVolumeCellBlocked
)

type navVolNode struct {
	state      navVolNodeState
	level      uint8
	octant     uint8
	parent     int32
	firstChild int32
	gx, gy, gz int32
}

// NavVolume is a deterministic 3D Sparse Voxel Octree (SVO) for volumetric navigation by flying,
// underwater, or zero-G agents. Large open regions collapse into single coarse free leaves while
// obstacle boundaries subdivide down to VoxelSize precision, with support for incremental
// dirty-region updates, exact 3D octree raycasting, Lazy Theta* any-angle pathfinding with
// collision-verified string-pulling, and pathfind.IncrementalSearch scheduling on PathQueue.
//
// Concurrent read-only queries (IsFree, NearestFreePoint, Raycast, FindPath, FindPathWithOptions,
// and concurrent NavVolumeSearch instances) are safe; mutating methods (UpdateRegion,
// UpdateRegionBoxes, UpdateRegionTriangles, SetBlockedBox) require external synchronization.
type NavVolume struct {
	bounds       math3d.AABB
	originX      float64
	originY      float64
	originZ      float64
	voxelSize    float64
	invVoxelSize float64
	agentRadius  float64
	maxDepth     int
	gridDim      int32
	maxNodes     int

	nodes       []navVolNode
	freeBlocks  []int32
	activeNodes int
	rev         uint64
}

// NavVolumePathResult is the outcome of a bounded or incremental 3D NavVolume search.
type NavVolumePathResult struct {
	Path       []math3d.Vec3
	Found      bool // true when a complete or partial path was produced
	Partial    bool // true when Path ends at the closest reachable free point rather than goal
	Exhausted  bool // true when the search stopped because MaxExpansions was reached
	Expansions int  // total number of octree leaf nodes expanded during the search
}

func isFiniteFloat32(v float32) bool {
	f := float64(v)
	return !math.IsNaN(f) && !math.IsInf(f, 0)
}

func isFiniteAABB(b math3d.AABB) bool {
	return isFiniteVec3(b.Min) && isFiniteVec3(b.Max)
}

func resolveNavVolumeConfig(cfg NavVolumeConfig) (voxelSize float64, maxDepth int, agentRadius float64, maxNodes int, err error) {
	if !isFiniteAABB(cfg.Bounds) {
		return 0, 0, 0, 0, errors.New("pathfind3d: nav volume bounds must be finite")
	}
	if cfg.Bounds.Min.X >= cfg.Bounds.Max.X || cfg.Bounds.Min.Y >= cfg.Bounds.Max.Y || cfg.Bounds.Min.Z >= cfg.Bounds.Max.Z {
		return 0, 0, 0, 0, errors.New("pathfind3d: nav volume bounds must have positive extent on all axes")
	}
	if !isFiniteFloat32(cfg.VoxelSize) || cfg.VoxelSize < 0 {
		return 0, 0, 0, 0, fmt.Errorf("pathfind3d: nav volume VoxelSize %v must be finite and >= 0", cfg.VoxelSize)
	}
	if !isFiniteFloat32(cfg.AgentRadius) || cfg.AgentRadius < 0 {
		return 0, 0, 0, 0, fmt.Errorf("pathfind3d: nav volume AgentRadius %v must be finite and >= 0", cfg.AgentRadius)
	}
	if cfg.MaxDepth < 0 || cfg.MaxDepth > MaxNavVolumeDepth {
		return 0, 0, 0, 0, fmt.Errorf("pathfind3d: nav volume MaxDepth %d must be in [0, %d]", cfg.MaxDepth, MaxNavVolumeDepth)
	}
	if cfg.MaxNodes < 0 {
		return 0, 0, 0, 0, fmt.Errorf("pathfind3d: nav volume MaxNodes %d must be >= 0", cfg.MaxNodes)
	}

	extX := float64(cfg.Bounds.Max.X) - float64(cfg.Bounds.Min.X)
	extY := float64(cfg.Bounds.Max.Y) - float64(cfg.Bounds.Min.Y)
	extZ := float64(cfg.Bounds.Max.Z) - float64(cfg.Bounds.Min.Z)
	maxExt := max(extX, max(extY, extZ))

	switch {
	case cfg.VoxelSize > 0 && cfg.MaxDepth > 0:
		voxelSize = float64(cfg.VoxelSize)
		maxDepth = cfg.MaxDepth
		rootSize := voxelSize * float64(int32(1)<<maxDepth)
		if rootSize+voxelSize*1e-6 < maxExt {
			return 0, 0, 0, 0, fmt.Errorf("pathfind3d: nav volume bounds extent %g exceeds VoxelSize*(1<<MaxDepth)=%g", maxExt, rootSize)
		}
	case cfg.VoxelSize > 0:
		voxelSize = float64(cfg.VoxelSize)
		d := 0
		for d < MaxNavVolumeDepth && voxelSize*float64(int32(1)<<d)+voxelSize*1e-6 < maxExt {
			d++
		}
		if voxelSize*float64(int32(1)<<d)+voxelSize*1e-6 < maxExt {
			return 0, 0, 0, 0, fmt.Errorf("pathfind3d: nav volume bounds extent %g with VoxelSize %g exceeds MaxNavVolumeDepth %d", maxExt, voxelSize, MaxNavVolumeDepth)
		}
		maxDepth = d
	case cfg.MaxDepth > 0:
		maxDepth = cfg.MaxDepth
		voxelSize = maxExt / float64(int32(1)<<maxDepth)
	default:
		voxelSize = float64(DefaultNavVolumeVoxelSize)
		d := 0
		for d < DefaultNavVolumeMaxDepth && voxelSize*float64(int32(1)<<d)+voxelSize*1e-6 < maxExt {
			d++
		}
		if voxelSize*float64(int32(1)<<d)+voxelSize*1e-6 < maxExt {
			maxDepth = DefaultNavVolumeMaxDepth
			voxelSize = maxExt / float64(int32(1)<<maxDepth)
		} else {
			maxDepth = d
		}
	}

	agentRadius = float64(cfg.AgentRadius)
	maxNodes = cfg.MaxNodes
	if maxNodes == 0 {
		maxNodes = DefaultNavVolumeMaxNodes
	}
	return voxelSize, maxDepth, agentRadius, maxNodes, nil
}

func newBaseNavVolume(cfg NavVolumeConfig) (*NavVolume, error) {
	voxelSize, maxDepth, agentRadius, maxNodes, err := resolveNavVolumeConfig(cfg)
	if err != nil {
		return nil, err
	}
	v := &NavVolume{
		bounds:       cfg.Bounds,
		originX:      float64(cfg.Bounds.Min.X),
		originY:      float64(cfg.Bounds.Min.Y),
		originZ:      float64(cfg.Bounds.Min.Z),
		voxelSize:    voxelSize,
		invVoxelSize: 1.0 / voxelSize,
		agentRadius:  agentRadius,
		maxDepth:     maxDepth,
		gridDim:      int32(1) << maxDepth,
		maxNodes:     maxNodes,
		nodes: []navVolNode{{
			state:      navVolFree,
			level:      uint8(maxDepth),
			parent:     -1,
			firstChild: -1,
		}},
		activeNodes: 1,
		rev:         1,
	}
	return v, nil
}

// NewNavVolume creates an empty (completely free within cfg.Bounds) Sparse Voxel Octree navigation volume.
func NewNavVolume(cfg NavVolumeConfig) (*NavVolume, error) {
	v, err := newBaseNavVolume(cfg)
	if err != nil {
		return nil, err
	}
	// Mark any octree padding outside cfg.Bounds as blocked so agents cannot leave Bounds.
	if err := v.buildFromClassifier(func(box math3d.AABB, _ int) navVolClassify {
		return navVolClassifyFree
	}); err != nil {
		return nil, err
	}
	return v, nil
}

// BuildNavVolume constructs a Sparse Voxel Octree navigation volume from a voxel occupancy
// predicate. The callback occupied receives an axis-aligned box already expanded by
// cfg.AgentRadius and returns true when that box intersects solid obstacle geometry.
func BuildNavVolume(cfg NavVolumeConfig, occupied func(box math3d.AABB) bool) (*NavVolume, error) {
	if occupied == nil {
		return NewNavVolume(cfg)
	}
	return BuildNavVolumeClassified(cfg, func(_, expandedBox math3d.AABB) NavVolumeCellState {
		if !occupied(expandedBox) {
			return NavVolumeCellFree
		}
		return NavVolumeCellPartial
	})
}

// BuildNavVolumeClassified constructs a Sparse Voxel Octree navigation volume from a 3-state
// spatial classifier. The callback receives each octree cell's unexpanded box (nodeBox) and
// its AgentRadius-expanded box (expandedBox): returning NavVolumeCellBlocked collapses large
// solid interiors immediately without subdividing to depth 0, while NavVolumeCellFree collapses
// open space and NavVolumeCellPartial subdivides down to VoxelSize precision.
func BuildNavVolumeClassified(cfg NavVolumeConfig, classify func(nodeBox, expandedBox math3d.AABB) NavVolumeCellState) (*NavVolume, error) {
	v, err := newBaseNavVolume(cfg)
	if err != nil {
		return nil, err
	}
	if classify == nil {
		return NewNavVolume(cfg)
	}
	r := float32(v.agentRadius)
	if err := v.buildFromClassifier(func(box math3d.AABB, level int) navVolClassify {
		switch classify(box, expandAABB(box, r)) {
		case NavVolumeCellFree:
			return navVolClassifyFree
		case NavVolumeCellBlocked:
			return navVolClassifySolid
		default:
			if level == 0 {
				return navVolClassifySolid
			}
			return navVolClassifyPartial
		}
	}); err != nil {
		return nil, err
	}
	return v, nil
}

// BuildNavVolumeFromBoxes constructs a Sparse Voxel Octree navigation volume from axis-aligned
// obstacle boxes, each inflated by cfg.AgentRadius. Non-finite or empty boxes are ignored.
func BuildNavVolumeFromBoxes(cfg NavVolumeConfig, obstacles []math3d.AABB) (*NavVolume, error) {
	v, err := newBaseNavVolume(cfg)
	if err != nil {
		return nil, err
	}
	inflated := prepareInflatedBoxes(obstacles, float32(v.agentRadius), v.bounds)
	if err := v.buildBoxesNode(0, inflated); err != nil {
		return nil, err
	}
	return v, nil
}

// BuildNavVolumeFromTriangles constructs a Sparse Voxel Octree navigation volume from 3D triangle
// geometry, inflating clearance by cfg.AgentRadius. When indices is non-empty, each triple
// (indices[3*i], indices[3*i+1], indices[3*i+2]) forms a triangle; when indices is empty,
// vertices are read directly as sequential triples (vertices[3*i], vertices[3*i+1], vertices[3*i+2]).
// Degenerate, out-of-range, or non-finite triangles are skipped cleanly.
func BuildNavVolumeFromTriangles(cfg NavVolumeConfig, vertices []math3d.Vec3, indices []uint32) (*NavVolume, error) {
	v, err := newBaseNavVolume(cfg)
	if err != nil {
		return nil, err
	}
	tris := prepareNavVolTriangles(vertices, indices, v.agentRadius, v.bounds)
	allIdx := make([]int, len(tris))
	for i := range tris {
		allIdx[i] = i
	}
	if err := v.buildTrianglesNode(0, tris, allIdx); err != nil {
		return nil, err
	}
	return v, nil
}

// Bounds returns the world-space bounding box of v.
func (v *NavVolume) Bounds() math3d.AABB {
	if v == nil {
		return math3d.AABB{}
	}
	return v.bounds
}

// VoxelSize returns the finest-level (depth 0) cubic voxel edge length in world units.
func (v *NavVolume) VoxelSize() float32 {
	if v == nil {
		return 0
	}
	return float32(v.voxelSize)
}

// MaxDepth returns the maximum octree subdivision depth (root level).
func (v *NavVolume) MaxDepth() int {
	if v == nil {
		return 0
	}
	return v.maxDepth
}

// AgentRadius returns the obstacle clearance inflation radius configured on v.
func (v *NavVolume) AgentRadius() float32 {
	if v == nil {
		return 0
	}
	return float32(v.agentRadius)
}

// NodeCount returns the current number of active octree nodes in v.
func (v *NavVolume) NodeCount() int {
	if v == nil {
		return 0
	}
	return v.activeNodes
}

// LeafCount returns the number of active free and blocked leaf nodes in v.
func (v *NavVolume) LeafCount() (free, blocked int) {
	if v == nil || len(v.nodes) == 0 {
		return 0, 0
	}
	v.countLeaves(0, &free, &blocked)
	return free, blocked
}

func (v *NavVolume) countLeaves(idx int32, free, blocked *int) {
	n := &v.nodes[idx]
	switch n.state {
	case navVolFree:
		*free++
	case navVolBlocked:
		*blocked++
	case navVolMixed:
		fc := n.firstChild
		for c := int32(0); c < 8; c++ {
			v.countLeaves(fc+c, free, blocked)
		}
	}
}

// Revision returns a monotonically increasing version bumped on every mutation to v.
func (v *NavVolume) Revision() uint64 {
	if v == nil {
		return 0
	}
	return v.rev
}

// --- Internal octree construction, recycling, and incremental updates ---

func expandAABB(b math3d.AABB, r float32) math3d.AABB {
	if r <= 0 {
		return b
	}
	pad := math3d.Vec3{X: r, Y: r, Z: r}
	return math3d.AABB{
		Min: b.Min.Sub(pad),
		Max: b.Max.Add(pad),
	}
}

func (v *NavVolume) nodeBox(idx int32) math3d.AABB {
	n := &v.nodes[idx]
	sz := float64(int32(1) << n.level)
	return math3d.AABB{
		Min: math3d.Vec3{
			X: float32(v.originX + float64(n.gx)*v.voxelSize),
			Y: float32(v.originY + float64(n.gy)*v.voxelSize),
			Z: float32(v.originZ + float64(n.gz)*v.voxelSize),
		},
		Max: math3d.Vec3{
			X: float32(v.originX + (float64(n.gx)+sz)*v.voxelSize),
			Y: float32(v.originY + (float64(n.gy)+sz)*v.voxelSize),
			Z: float32(v.originZ + (float64(n.gz)+sz)*v.voxelSize),
		},
	}
}

func (v *NavVolume) nodeBox64(idx int32) (minX, minY, minZ, maxX, maxY, maxZ float64) {
	n := &v.nodes[idx]
	sz := float64(int32(1) << n.level)
	minX = v.originX + float64(n.gx)*v.voxelSize
	minY = v.originY + float64(n.gy)*v.voxelSize
	minZ = v.originZ + float64(n.gz)*v.voxelSize
	maxX = v.originX + (float64(n.gx)+sz)*v.voxelSize
	maxY = v.originY + (float64(n.gy)+sz)*v.voxelSize
	maxZ = v.originZ + (float64(n.gz)+sz)*v.voxelSize
	return
}

func (v *NavVolume) leafCenter(idx int32) math3d.Vec3 {
	minX, minY, minZ, maxX, maxY, maxZ := v.nodeBox64(idx)
	bMaxX := float64(v.bounds.Max.X)
	bMaxY := float64(v.bounds.Max.Y)
	bMaxZ := float64(v.bounds.Max.Z)
	if maxX > bMaxX {
		maxX = bMaxX
	}
	if maxY > bMaxY {
		maxY = bMaxY
	}
	if maxZ > bMaxZ {
		maxZ = bMaxZ
	}
	return math3d.Vec3{
		X: float32(0.5 * (minX + maxX)),
		Y: float32(0.5 * (minY + maxY)),
		Z: float32(0.5 * (minZ + maxZ)),
	}
}

// classifyBoundsRelation classifies how a node box relates to v.bounds:
//   - outside (-1): zero positive overlap with v.bounds -> always Blocked
//   - straddles (0): partially inside and partially outside v.bounds -> subdivide if level > 0
//   - inside (+1): wholly contained within v.bounds
func (v *NavVolume) classifyBoundsRelation(idx int32) int {
	minX, minY, minZ, maxX, maxY, maxZ := v.nodeBox64(idx)
	bMinX, bMinY, bMinZ := float64(v.bounds.Min.X), float64(v.bounds.Min.Y), float64(v.bounds.Min.Z)
	bMaxX, bMaxY, bMaxZ := float64(v.bounds.Max.X), float64(v.bounds.Max.Y), float64(v.bounds.Max.Z)
	eps := v.voxelSize * 1e-6
	if maxX <= bMinX+eps || minX >= bMaxX-eps ||
		maxY <= bMinY+eps || minY >= bMaxY-eps ||
		maxZ <= bMinZ+eps || minZ >= bMaxZ-eps {
		return -1
	}
	if minX >= bMinX-eps && maxX <= bMaxX+eps &&
		minY >= bMinY-eps && maxY <= bMaxY+eps &&
		minZ >= bMinZ-eps && maxZ <= bMaxZ+eps {
		return 1
	}
	return 0
}

func (v *NavVolume) allocChildren(parentIdx int32, initState navVolNodeState) (int32, error) {
	if v.nodes[parentIdx].firstChild >= 0 {
		v.freeSubtreeChildren(parentIdx)
	}
	if v.activeNodes+8 > v.maxNodes {
		return -1, ErrNavVolumeNodeLimit
	}
	var first int32
	if nFree := len(v.freeBlocks); nFree > 0 {
		first = v.freeBlocks[nFree-1]
		v.freeBlocks = v.freeBlocks[:nFree-1]
	} else {
		first = int32(len(v.nodes))
		var block [8]navVolNode
		v.nodes = append(v.nodes, block[:]...)
	}
	p := &v.nodes[parentIdx]
	childLevel := p.level - 1
	childSize := int32(1) << childLevel
	gx, gy, gz := p.gx, p.gy, p.gz
	for c := int32(0); c < 8; c++ {
		dx := c & 1
		dy := (c >> 1) & 1
		dz := (c >> 2) & 1
		v.nodes[first+c] = navVolNode{
			state:      initState,
			level:      childLevel,
			octant:     uint8(c),
			parent:     parentIdx,
			firstChild: -1,
			gx:         gx + dx*childSize,
			gy:         gy + dy*childSize,
			gz:         gz + dz*childSize,
		}
	}
	v.nodes[parentIdx].state = navVolMixed
	v.nodes[parentIdx].firstChild = first
	v.activeNodes += 8
	return first, nil
}

func (v *NavVolume) freeSubtreeChildren(idx int32) {
	fc := v.nodes[idx].firstChild
	if fc < 0 {
		return
	}
	for c := int32(0); c < 8; c++ {
		if v.nodes[fc+c].firstChild >= 0 {
			v.freeSubtreeChildren(fc + c)
		}
	}
	v.freeBlocks = append(v.freeBlocks, fc)
	v.nodes[idx].firstChild = -1
	v.activeNodes -= 8
}

func (v *NavVolume) tryCollapse(idx int32) {
	n := &v.nodes[idx]
	if n.state != navVolMixed || n.firstChild < 0 {
		return
	}
	fc := n.firstChild
	firstState := v.nodes[fc].state
	if firstState == navVolMixed {
		return
	}
	for c := int32(1); c < 8; c++ {
		if v.nodes[fc+c].state != firstState {
			return
		}
	}
	v.freeSubtreeChildren(idx)
	v.nodes[idx].state = firstState
}

func (v *NavVolume) buildFromClassifier(classify func(box math3d.AABB, level int) navVolClassify) error {
	return v.buildClassifierNode(0, classify)
}

func (v *NavVolume) buildClassifierNode(idx int32, classify func(box math3d.AABB, level int) navVolClassify) error {
	rel := v.classifyBoundsRelation(idx)
	if rel < 0 {
		v.freeSubtreeChildren(idx)
		v.nodes[idx].state = navVolBlocked
		return nil
	}
	level := int(v.nodes[idx].level)
	box := v.nodeBox(idx)
	cls := classify(box, level)
	if cls == navVolClassifySolid {
		v.freeSubtreeChildren(idx)
		v.nodes[idx].state = navVolBlocked
		return nil
	}
	if cls == navVolClassifyFree && rel > 0 {
		v.freeSubtreeChildren(idx)
		v.nodes[idx].state = navVolFree
		return nil
	}
	if level == 0 {
		v.freeSubtreeChildren(idx)
		if cls == navVolClassifyFree {
			v.nodes[idx].state = navVolFree
		} else {
			v.nodes[idx].state = navVolBlocked
		}
		return nil
	}
	fc, err := v.allocChildren(idx, navVolFree)
	if err != nil {
		v.nodes[idx].state = navVolBlocked
		return err
	}
	for c := int32(0); c < 8; c++ {
		if err := v.buildClassifierNode(fc+c, classify); err != nil {
			v.tryCollapse(idx)
			return err
		}
	}
	v.tryCollapse(idx)
	return nil
}

func prepareInflatedBoxes(obstacles []math3d.AABB, radius float32, clipBounds math3d.AABB) []math3d.AABB {
	if len(obstacles) == 0 {
		return nil
	}
	out := make([]math3d.AABB, 0, len(obstacles))
	for _, b := range obstacles {
		if !isFiniteAABB(b) || b.Empty() {
			continue
		}
		inf := expandAABB(b, radius)
		if !inf.Intersects(clipBounds) {
			continue
		}
		out = append(out, inf)
	}
	return out
}

func boxContainsBox(outer, inner math3d.AABB) bool {
	return outer.Min.X <= inner.Min.X && outer.Max.X >= inner.Max.X &&
		outer.Min.Y <= inner.Min.Y && outer.Max.Y >= inner.Max.Y &&
		outer.Min.Z <= inner.Min.Z && outer.Max.Z >= inner.Max.Z
}

func boxOverlapsBoxStrict(a, b math3d.AABB) bool {
	return a.Min.X < b.Max.X && a.Max.X > b.Min.X &&
		a.Min.Y < b.Max.Y && a.Max.Y > b.Min.Y &&
		a.Min.Z < b.Max.Z && a.Max.Z > b.Min.Z
}

func hasPositiveVolume(b math3d.AABB) bool {
	return b.Min.X < b.Max.X && b.Min.Y < b.Max.Y && b.Min.Z < b.Max.Z
}

// snapBoxToVoxelGrid expands b outward to exact voxel grid boundaries so any depth-0 voxel
// overlapping b is completely contained inside the returned box.
func (v *NavVolume) snapBoxToVoxelGrid(b math3d.AABB) math3d.AABB {
	minX := v.originX + math.Floor((float64(b.Min.X)-v.originX)*v.invVoxelSize)*v.voxelSize
	minY := v.originY + math.Floor((float64(b.Min.Y)-v.originY)*v.invVoxelSize)*v.voxelSize
	minZ := v.originZ + math.Floor((float64(b.Min.Z)-v.originZ)*v.invVoxelSize)*v.voxelSize
	maxX := v.originX + math.Ceil((float64(b.Max.X)-v.originX)*v.invVoxelSize)*v.voxelSize
	maxY := v.originY + math.Ceil((float64(b.Max.Y)-v.originY)*v.invVoxelSize)*v.voxelSize
	maxZ := v.originZ + math.Ceil((float64(b.Max.Z)-v.originZ)*v.invVoxelSize)*v.voxelSize
	return math3d.AABB{
		Min: math3d.Vec3{X: float32(minX), Y: float32(minY), Z: float32(minZ)},
		Max: math3d.Vec3{X: float32(maxX), Y: float32(maxY), Z: float32(maxZ)},
	}.Intersect(v.bounds)
}

func (v *NavVolume) buildBoxesNode(idx int32, boxes []math3d.AABB) error {
	rel := v.classifyBoundsRelation(idx)
	if rel < 0 {
		v.freeSubtreeChildren(idx)
		v.nodes[idx].state = navVolBlocked
		return nil
	}
	level := int(v.nodes[idx].level)
	nodeAABB := v.nodeBox(idx)

	// Filter to boxes overlapping this node; early-out if any box fully covers this node.
	var active []math3d.AABB
	for i := range boxes {
		b := boxes[i]
		if !boxOverlapsBoxStrict(b, nodeAABB) {
			continue
		}
		if boxContainsBox(b, nodeAABB) {
			v.freeSubtreeChildren(idx)
			v.nodes[idx].state = navVolBlocked
			return nil
		}
		active = append(active, b)
	}
	if len(active) == 0 && rel > 0 {
		v.freeSubtreeChildren(idx)
		v.nodes[idx].state = navVolFree
		return nil
	}
	if level == 0 {
		v.freeSubtreeChildren(idx)
		if len(active) == 0 {
			v.nodes[idx].state = navVolFree
		} else {
			v.nodes[idx].state = navVolBlocked
		}
		return nil
	}
	fc, err := v.allocChildren(idx, navVolFree)
	if err != nil {
		v.nodes[idx].state = navVolBlocked
		return err
	}
	for c := int32(0); c < 8; c++ {
		if err := v.buildBoxesNode(fc+c, active); err != nil {
			v.tryCollapse(idx)
			return err
		}
	}
	v.tryCollapse(idx)
	return nil
}

type navVolTri struct {
	a, b, c [3]float64
	bounds  math3d.AABB // already expanded by agentRadius for fast pruning
}

func prepareNavVolTriangles(vertices []math3d.Vec3, indices []uint32, agentRadius float64, clipBounds math3d.AABB) []navVolTri {
	pad := float32(agentRadius)
	var tris []navVolTri
	addTri := func(va, vb, vc math3d.Vec3) {
		if !isFiniteVec3(va) || !isFiniteVec3(vb) || !isFiniteVec3(vc) {
			return
		}
		e0x, e0y, e0z := float64(vb.X)-float64(va.X), float64(vb.Y)-float64(va.Y), float64(vb.Z)-float64(va.Z)
		e1x, e1y, e1z := float64(vc.X)-float64(va.X), float64(vc.Y)-float64(va.Y), float64(vc.Z)-float64(va.Z)
		nx := e0y*e1z - e0z*e1y
		ny := e0z*e1x - e0x*e1z
		nz := e0x*e1y - e0y*e1x
		if nx*nx+ny*ny+nz*nz <= 1e-24 {
			return
		}
		tb := math3d.AABB{
			Min: va.Min(vb).Min(vc),
			Max: va.Max(vb).Max(vc),
		}
		inf := expandAABB(tb, pad)
		if !inf.Intersects(clipBounds) {
			return
		}
		tris = append(tris, navVolTri{
			a:      [3]float64{float64(va.X), float64(va.Y), float64(va.Z)},
			b:      [3]float64{float64(vb.X), float64(vb.Y), float64(vb.Z)},
			c:      [3]float64{float64(vc.X), float64(vc.Y), float64(vc.Z)},
			bounds: inf,
		})
	}
	if len(indices) > 0 {
		n := len(indices) / 3
		tris = make([]navVolTri, 0, n)
		vLen := uint32(len(vertices))
		for i := range n {
			i0, i1, i2 := indices[3*i], indices[3*i+1], indices[3*i+2]
			if i0 >= vLen || i1 >= vLen || i2 >= vLen {
				continue
			}
			addTri(vertices[i0], vertices[i1], vertices[i2])
		}
	} else {
		n := len(vertices) / 3
		tris = make([]navVolTri, 0, n)
		for i := range n {
			addTri(vertices[3*i], vertices[3*i+1], vertices[3*i+2])
		}
	}
	return tris
}

// triangleIntersectsExpandedBox performs an exact 13-axis Separating Axis Theorem (SAT) test
// between triangle (a, b, c) and axis-aligned box [min, max] inflated by pad on every axis.
func triangleIntersectsExpandedBox(a, b, c [3]float64, minX, minY, minZ, maxX, maxY, maxZ, pad float64) bool {
	cx := 0.5 * (minX + maxX)
	cy := 0.5 * (minY + maxY)
	cz := 0.5 * (minZ + maxZ)
	hx := 0.5*(maxX-minX) + pad
	hy := 0.5*(maxY-minY) + pad
	hz := 0.5*(maxZ-minZ) + pad

	p0x, p0y, p0z := a[0]-cx, a[1]-cy, a[2]-cz
	p1x, p1y, p1z := b[0]-cx, b[1]-cy, b[2]-cz
	p2x, p2y, p2z := c[0]-cx, c[1]-cy, c[2]-cz

	// 3 box-axis tests.
	if min(p0x, min(p1x, p2x)) > hx || max(p0x, max(p1x, p2x)) < -hx {
		return false
	}
	if min(p0y, min(p1y, p2y)) > hy || max(p0y, max(p1y, p2y)) < -hy {
		return false
	}
	if min(p0z, min(p1z, p2z)) > hz || max(p0z, max(p1z, p2z)) < -hz {
		return false
	}

	e0x, e0y, e0z := p1x-p0x, p1y-p0y, p1z-p0z
	e1x, e1y, e1z := p2x-p1x, p2y-p1y, p2z-p1z
	e2x, e2y, e2z := p0x-p2x, p0y-p2y, p0z-p2z

	// 1 triangle normal test.
	nx := e0y*e1z - e0z*e1y
	ny := e0z*e1x - e0x*e1z
	nz := e0x*e1y - e0y*e1x
	if nx*nx+ny*ny+nz*nz > 1e-24 {
		d := nx*p0x + ny*p0y + nz*p0z
		r := hx*math.Abs(nx) + hy*math.Abs(ny) + hz*math.Abs(nz)
		if math.Abs(d) > r {
			return false
		}
	}

	// 9 edge x box-axis cross-product tests.
	edges := [3][3]float64{
		{e0x, e0y, e0z},
		{e1x, e1y, e1z},
		{e2x, e2y, e2z},
	}
	for _, e := range edges {
		ex, ey, ez := e[0], e[1], e[2]
		aex, aey, aez := math.Abs(ex), math.Abs(ey), math.Abs(ez)

		// Axis (0, -ez, ey)
		v0 := -ez*p0y + ey*p0z
		v1 := -ez*p1y + ey*p1z
		v2 := -ez*p2y + ey*p2z
		r := hy*aez + hz*aey
		if min(v0, min(v1, v2)) > r || max(v0, max(v1, v2)) < -r {
			return false
		}

		// Axis (ez, 0, -ex)
		v0 = ez*p0x - ex*p0z
		v1 = ez*p1x - ex*p1z
		v2 = ez*p2x - ex*p2z
		r = hx*aez + hz*aex
		if min(v0, min(v1, v2)) > r || max(v0, max(v1, v2)) < -r {
			return false
		}

		// Axis (-ey, ex, 0)
		v0 = -ey*p0x + ex*p0y
		v1 = -ey*p1x + ex*p1y
		v2 = -ey*p2x + ex*p2y
		r = hx*aey + hy*aex
		if min(v0, min(v1, v2)) > r || max(v0, max(v1, v2)) < -r {
			return false
		}
	}
	return true
}

func (v *NavVolume) buildTrianglesNode(idx int32, tris []navVolTri, active []int) error {
	rel := v.classifyBoundsRelation(idx)
	if rel < 0 {
		v.freeSubtreeChildren(idx)
		v.nodes[idx].state = navVolBlocked
		return nil
	}
	level := int(v.nodes[idx].level)
	minX, minY, minZ, maxX, maxY, maxZ := v.nodeBox64(idx)
	nodeAABB := v.nodeBox(idx)

	var hits []int
	for _, ti := range active {
		t := &tris[ti]
		if !t.bounds.Intersects(nodeAABB) {
			continue
		}
		if triangleIntersectsExpandedBox(t.a, t.b, t.c, minX, minY, minZ, maxX, maxY, maxZ, v.agentRadius) {
			hits = append(hits, ti)
		}
	}
	if len(hits) == 0 && rel > 0 {
		v.freeSubtreeChildren(idx)
		v.nodes[idx].state = navVolFree
		return nil
	}
	if level == 0 {
		v.freeSubtreeChildren(idx)
		if len(hits) == 0 {
			v.nodes[idx].state = navVolFree
		} else {
			v.nodes[idx].state = navVolBlocked
		}
		return nil
	}
	fc, err := v.allocChildren(idx, navVolFree)
	if err != nil {
		v.nodes[idx].state = navVolBlocked
		return err
	}
	for c := int32(0); c < 8; c++ {
		if err := v.buildTrianglesNode(fc+c, tris, hits); err != nil {
			v.tryCollapse(idx)
			return err
		}
	}
	v.tryCollapse(idx)
	return nil
}

// --- Incremental dirty-region updates ---

// UpdateRegion incrementally rebuilds only the octree subtrees intersecting dirty (expanded by
// AgentRadius) using the provided occupancy predicate (which receives boxes already expanded by
// AgentRadius). Nodes completely outside dirty are untouched; uniform subtrees automatically
// collapse and Revision is incremented when dirty overlaps Bounds with positive volume.
func (v *NavVolume) UpdateRegion(dirty math3d.AABB, occupied func(box math3d.AABB) bool) error {
	if v == nil || !isFiniteAABB(dirty) || dirty.Empty() {
		return nil
	}
	clipped := expandAABB(dirty, float32(v.agentRadius)).Intersect(v.bounds)
	if !hasPositiveVolume(clipped) {
		return nil
	}
	r := float32(v.agentRadius)
	var classify func(box math3d.AABB, level int) navVolClassify
	if occupied == nil {
		classify = func(_ math3d.AABB, _ int) navVolClassify { return navVolClassifyFree }
	} else {
		classify = func(box math3d.AABB, level int) navVolClassify {
			if !occupied(expandAABB(box, r)) {
				return navVolClassifyFree
			}
			if level == 0 {
				return navVolClassifySolid
			}
			return navVolClassifyPartial
		}
	}
	err := v.updateRegionClassifierNode(0, clipped, classify)
	v.rev++
	return err
}

func (v *NavVolume) updateRegionClassifierNode(idx int32, dirty math3d.AABB, classify func(box math3d.AABB, level int) navVolClassify) error {
	nodeAABB := v.nodeBox(idx)
	if !boxOverlapsBoxStrict(nodeAABB, dirty) {
		return nil
	}
	rel := v.classifyBoundsRelation(idx)
	if rel < 0 {
		v.freeSubtreeChildren(idx)
		v.nodes[idx].state = navVolBlocked
		return nil
	}
	level := int(v.nodes[idx].level)
	fullyCovered := boxContainsBox(dirty, nodeAABB)
	if fullyCovered {
		v.freeSubtreeChildren(idx)
		v.nodes[idx].state = navVolFree
		return v.buildClassifierNode(idx, classify)
	}
	if level == 0 {
		cls := classify(nodeAABB, 0)
		if cls == navVolClassifyFree {
			v.nodes[idx].state = navVolFree
		} else {
			v.nodes[idx].state = navVolBlocked
		}
		return nil
	}
	if v.nodes[idx].state != navVolMixed {
		oldState := v.nodes[idx].state
		if _, err := v.allocChildren(idx, oldState); err != nil {
			return err
		}
	}
	fc := v.nodes[idx].firstChild
	for c := int32(0); c < 8; c++ {
		if err := v.updateRegionClassifierNode(fc+c, dirty, classify); err != nil {
			v.tryCollapse(idx)
			return err
		}
	}
	v.tryCollapse(idx)
	return nil
}

// UpdateRegionBoxes incrementally rebuilds only the octree subtrees intersecting dirty
// (expanded by AgentRadius) against the given AABB obstacle list.
func (v *NavVolume) UpdateRegionBoxes(dirty math3d.AABB, obstacles []math3d.AABB) error {
	if v == nil || !isFiniteAABB(dirty) || dirty.Empty() {
		return nil
	}
	clipped := expandAABB(dirty, float32(v.agentRadius)).Intersect(v.bounds)
	if !hasPositiveVolume(clipped) {
		return nil
	}
	pruneBounds := v.snapBoxToVoxelGrid(clipped)
	inflated := prepareInflatedBoxes(obstacles, float32(v.agentRadius), pruneBounds)
	err := v.updateRegionBoxesNode(0, clipped, inflated)
	v.rev++
	return err
}

func (v *NavVolume) updateRegionBoxesNode(idx int32, dirty math3d.AABB, boxes []math3d.AABB) error {
	nodeAABB := v.nodeBox(idx)
	if !boxOverlapsBoxStrict(nodeAABB, dirty) {
		return nil
	}
	rel := v.classifyBoundsRelation(idx)
	if rel < 0 {
		v.freeSubtreeChildren(idx)
		v.nodes[idx].state = navVolBlocked
		return nil
	}
	if boxContainsBox(dirty, nodeAABB) {
		v.freeSubtreeChildren(idx)
		v.nodes[idx].state = navVolFree
		return v.buildBoxesNode(idx, boxes)
	}
	var active []math3d.AABB
	for i := range boxes {
		if boxOverlapsBoxStrict(boxes[i], nodeAABB) {
			active = append(active, boxes[i])
		}
	}
	level := int(v.nodes[idx].level)
	if level == 0 {
		if len(active) == 0 {
			v.nodes[idx].state = navVolFree
		} else {
			v.nodes[idx].state = navVolBlocked
		}
		return nil
	}
	if v.nodes[idx].state != navVolMixed {
		oldState := v.nodes[idx].state
		if _, err := v.allocChildren(idx, oldState); err != nil {
			return err
		}
	}
	fc := v.nodes[idx].firstChild
	for c := int32(0); c < 8; c++ {
		if err := v.updateRegionBoxesNode(fc+c, dirty, active); err != nil {
			v.tryCollapse(idx)
			return err
		}
	}
	v.tryCollapse(idx)
	return nil
}

// UpdateRegionTriangles incrementally rebuilds only the octree subtrees intersecting dirty
// (expanded by AgentRadius) against the given triangle geometry.
func (v *NavVolume) UpdateRegionTriangles(dirty math3d.AABB, vertices []math3d.Vec3, indices []uint32) error {
	if v == nil || !isFiniteAABB(dirty) || dirty.Empty() {
		return nil
	}
	clipped := expandAABB(dirty, float32(v.agentRadius)).Intersect(v.bounds)
	if !hasPositiveVolume(clipped) {
		return nil
	}
	pruneBounds := v.snapBoxToVoxelGrid(clipped)
	tris := prepareNavVolTriangles(vertices, indices, v.agentRadius, pruneBounds)
	allIdx := make([]int, len(tris))
	for i := range tris {
		allIdx[i] = i
	}
	err := v.updateRegionTrianglesNode(0, clipped, tris, allIdx)
	v.rev++
	return err
}

func (v *NavVolume) updateRegionTrianglesNode(idx int32, dirty math3d.AABB, tris []navVolTri, active []int) error {
	nodeAABB := v.nodeBox(idx)
	if !boxOverlapsBoxStrict(nodeAABB, dirty) {
		return nil
	}
	rel := v.classifyBoundsRelation(idx)
	if rel < 0 {
		v.freeSubtreeChildren(idx)
		v.nodes[idx].state = navVolBlocked
		return nil
	}
	if boxContainsBox(dirty, nodeAABB) {
		v.freeSubtreeChildren(idx)
		v.nodes[idx].state = navVolFree
		return v.buildTrianglesNode(idx, tris, active)
	}
	minX, minY, minZ, maxX, maxY, maxZ := v.nodeBox64(idx)
	var hits []int
	for _, ti := range active {
		t := &tris[ti]
		if !t.bounds.Intersects(nodeAABB) {
			continue
		}
		if triangleIntersectsExpandedBox(t.a, t.b, t.c, minX, minY, minZ, maxX, maxY, maxZ, v.agentRadius) {
			hits = append(hits, ti)
		}
	}
	level := int(v.nodes[idx].level)
	if level == 0 {
		if len(hits) == 0 {
			v.nodes[idx].state = navVolFree
		} else {
			v.nodes[idx].state = navVolBlocked
		}
		return nil
	}
	if v.nodes[idx].state != navVolMixed {
		oldState := v.nodes[idx].state
		if _, err := v.allocChildren(idx, oldState); err != nil {
			return err
		}
	}
	fc := v.nodes[idx].firstChild
	for c := int32(0); c < 8; c++ {
		if err := v.updateRegionTrianglesNode(fc+c, dirty, tris, hits); err != nil {
			v.tryCollapse(idx)
			return err
		}
	}
	v.tryCollapse(idx)
	return nil
}

// SetBlockedBox marks all voxels overlapping box (clipped to Bounds) as blocked or free,
// subdividing only intersecting octree subtrees, collapsing uniform subtrees, and bumping
// Revision. It operates on the exact box (without applying AgentRadius) so callers can toggle
// dynamic regions without accidentally clearing adjacent static walls.
func (v *NavVolume) SetBlockedBox(box math3d.AABB, blocked bool) error {
	if v == nil || !isFiniteAABB(box) || box.Empty() {
		return nil
	}
	clipped := box.Intersect(v.bounds)
	if !hasPositiveVolume(clipped) {
		return nil
	}
	target := navVolFree
	if blocked {
		target = navVolBlocked
	}
	err := v.setBlockedBoxNode(0, clipped, target)
	v.rev++
	return err
}

func (v *NavVolume) setBlockedBoxNode(idx int32, box math3d.AABB, target navVolNodeState) error {
	nodeAABB := v.nodeBox(idx)
	if !boxOverlapsBoxStrict(nodeAABB, box) {
		return nil
	}
	rel := v.classifyBoundsRelation(idx)
	if rel < 0 {
		v.freeSubtreeChildren(idx)
		v.nodes[idx].state = navVolBlocked
		return nil
	}
	// Already uniform with the desired state?
	if v.nodes[idx].state == target && (target == navVolBlocked || rel > 0) {
		return nil
	}
	level := int(v.nodes[idx].level)
	if boxContainsBox(box, nodeAABB) {
		if target == navVolBlocked || rel > 0 {
			v.freeSubtreeChildren(idx)
			v.nodes[idx].state = target
			return nil
		}
		// Setting Free on a node straddling Bounds.Max: subdivide down so padding outside Bounds stays Blocked.
	}
	if level == 0 {
		v.freeSubtreeChildren(idx)
		v.nodes[idx].state = target
		return nil
	}
	if v.nodes[idx].state != navVolMixed {
		oldState := v.nodes[idx].state
		if _, err := v.allocChildren(idx, oldState); err != nil {
			return err
		}
	}
	fc := v.nodes[idx].firstChild
	for c := int32(0); c < 8; c++ {
		if err := v.setBlockedBoxNode(fc+c, box, target); err != nil {
			v.tryCollapse(idx)
			return err
		}
	}
	v.tryCollapse(idx)
	return nil
}

// --- Spatial queries: IsFree, NearestFreePoint, Raycast ---

func (v *NavVolume) leafAtPoint(pos math3d.Vec3) int32 {
	if v == nil || len(v.nodes) == 0 || !isFiniteVec3(pos) || !v.bounds.Contains(pos) {
		return -1
	}
	vx := int32(math.Floor((float64(pos.X) - v.originX) * v.invVoxelSize))
	vy := int32(math.Floor((float64(pos.Y) - v.originY) * v.invVoxelSize))
	vz := int32(math.Floor((float64(pos.Z) - v.originZ) * v.invVoxelSize))

	// Points sitting exactly on Bounds.Max map into the last voxel overlapping Bounds.
	eps := v.voxelSize * 1e-6
	if vx > 0 && v.originX+float64(vx)*v.voxelSize >= float64(v.bounds.Max.X)-eps {
		vx--
	}
	if vy > 0 && v.originY+float64(vy)*v.voxelSize >= float64(v.bounds.Max.Y)-eps {
		vy--
	}
	if vz > 0 && v.originZ+float64(vz)*v.voxelSize >= float64(v.bounds.Max.Z)-eps {
		vz--
	}
	vx = min(max(vx, 0), v.gridDim-1)
	vy = min(max(vy, 0), v.gridDim-1)
	vz = min(max(vz, 0), v.gridDim-1)
	idx := int32(0)
	for {
		n := &v.nodes[idx]
		if n.state != navVolMixed {
			return idx
		}
		bit := uint(n.level - 1)
		oct := ((vx >> bit) & 1) | (((vy >> bit) & 1) << 1) | (((vz >> bit) & 1) << 2)
		idx = n.firstChild + oct
	}
}

// IsFree reports whether pos lies within v.Bounds() inside an unblocked octree leaf.
// Non-finite or out-of-bounds positions return false.
func (v *NavVolume) IsFree(pos math3d.Vec3) bool {
	idx := v.leafAtPoint(pos)
	return idx >= 0 && v.nodes[idx].state == navVolFree
}

type nearestHeapItem struct {
	nodeIdx int32
	distSq  float64
}

func nearestHeapPush(h *[]nearestHeapItem, item nearestHeapItem) {
	*h = append(*h, item)
	i := len(*h) - 1
	for i > 0 {
		p := (i - 1) >> 1
		if (*h)[p].distSq < (*h)[i].distSq || ((*h)[p].distSq == (*h)[i].distSq && (*h)[p].nodeIdx <= (*h)[i].nodeIdx) {
			break
		}
		(*h)[p], (*h)[i] = (*h)[i], (*h)[p]
		i = p
	}
}

func nearestHeapPop(h *[]nearestHeapItem) nearestHeapItem {
	s := *h
	top := s[0]
	last := len(s) - 1
	s[0] = s[last]
	*h = s[:last]
	s = *h
	i := 0
	for {
		l := 2*i + 1
		if l >= len(s) {
			break
		}
		best := l
		if r := l + 1; r < len(s) && (s[r].distSq < s[l].distSq || (s[r].distSq == s[l].distSq && s[r].nodeIdx < s[l].nodeIdx)) {
			best = r
		}
		if s[i].distSq < s[best].distSq || (s[i].distSq == s[best].distSq && s[i].nodeIdx <= s[best].nodeIdx) {
			break
		}
		s[i], s[best] = s[best], s[i]
		i = best
	}
	return top
}

func (v *NavVolume) pointDistSqToClippedNode(px, py, pz float64, idx int32) (dSq float64, cx, cy, cz float64) {
	minX, minY, minZ, maxX, maxY, maxZ := v.nodeBox64(idx)
	bMaxX := float64(v.bounds.Max.X)
	bMaxY := float64(v.bounds.Max.Y)
	bMaxZ := float64(v.bounds.Max.Z)
	if maxX > bMaxX {
		maxX = bMaxX
	}
	if maxY > bMaxY {
		maxY = bMaxY
	}
	if maxZ > bMaxZ {
		maxZ = bMaxZ
	}
	cx = min(max(px, minX), maxX)
	cy = min(max(py, minY), maxY)
	cz = min(max(pz, minZ), maxZ)
	dx, dy, dz := px-cx, py-cy, pz-cz
	return dx*dx + dy*dy + dz*dz, cx, cy, cz
}

func nudgeCoordInsideSpan(c, lo, hi float64) float32 {
	mid := float32(0.5 * (lo + hi))
	f := float32(min(max(c, lo), hi))
	if float64(f) <= lo {
		f = math.Nextafter32(float32(lo), mid)
		if float64(f) <= lo {
			f = math.Nextafter32(f, mid)
		}
		if float64(f) > hi {
			f = mid
		}
	}
	if float64(f) >= hi {
		f = math.Nextafter32(float32(hi), mid)
		if float64(f) >= hi {
			f = math.Nextafter32(f, mid)
		}
		if float64(f) < lo {
			f = mid
		}
	}
	return f
}

func (v *NavVolume) nudgePointInsideLeaf(cx, cy, cz float64, idx int32) math3d.Vec3 {
	minX, minY, minZ, maxX, maxY, maxZ := v.nodeBox64(idx)
	bMaxX := float64(v.bounds.Max.X)
	bMaxY := float64(v.bounds.Max.Y)
	bMaxZ := float64(v.bounds.Max.Z)
	if maxX > bMaxX {
		maxX = bMaxX
	}
	if maxY > bMaxY {
		maxY = bMaxY
	}
	if maxZ > bMaxZ {
		maxZ = bMaxZ
	}
	pt := math3d.Vec3{
		X: nudgeCoordInsideSpan(cx, minX, maxX),
		Y: nudgeCoordInsideSpan(cy, minY, maxY),
		Z: nudgeCoordInsideSpan(cz, minZ, maxZ),
	}
	if !v.IsFree(pt) {
		return v.leafCenter(idx)
	}
	return pt
}

// NearestFreePoint finds the closest free point in v to pos within maxDist (when maxDist > 0;
// maxDist == 0 searches the entire volume). Returns (pos, true) immediately when pos is already
// free, and (zero, false) for non-finite inputs, negative maxDist, or when no free voxel lies
// within maxDist. Every returned point with ok == true satisfies v.IsFree(pt).
func (v *NavVolume) NearestFreePoint(pos math3d.Vec3, maxDist float32) (math3d.Vec3, bool) {
	if v == nil || len(v.nodes) == 0 || !isFiniteVec3(pos) || !isFiniteFloat32(maxDist) || maxDist < 0 {
		return math3d.Vec3{}, false
	}
	if v.IsFree(pos) {
		return pos, true
	}
	if v.nodes[0].state == navVolBlocked {
		return math3d.Vec3{}, false
	}
	maxDistSq := math.Inf(1)
	if maxDist > 0 {
		md := float64(maxDist)
		maxDistSq = md * md
	}
	px, py, pz := float64(pos.X), float64(pos.Y), float64(pos.Z)
	rootDSq, _, _, _ := v.pointDistSqToClippedNode(px, py, pz, 0)
	if rootDSq > maxDistSq {
		return math3d.Vec3{}, false
	}

	heap := make([]nearestHeapItem, 0, 32)
	nearestHeapPush(&heap, nearestHeapItem{nodeIdx: 0, distSq: rootDSq})

	for len(heap) > 0 {
		cur := nearestHeapPop(&heap)
		if cur.distSq > maxDistSq {
			return math3d.Vec3{}, false
		}
		n := &v.nodes[cur.nodeIdx]
		if n.state == navVolFree {
			_, cx, cy, cz := v.pointDistSqToClippedNode(px, py, pz, cur.nodeIdx)
			pt := v.nudgePointInsideLeaf(cx, cy, cz, cur.nodeIdx)
			if maxDist > 0 && distSq3D(pos, pt) > maxDistSq*(1+1e-5)+1e-9 {
				continue
			}
			return pt, true
		}
		if n.state == navVolMixed {
			fc := n.firstChild
			for c := int32(0); c < 8; c++ {
				ci := fc + c
				if v.nodes[ci].state == navVolBlocked {
					continue
				}
				dSq, _, _, _ := v.pointDistSqToClippedNode(px, py, pz, ci)
				if dSq <= maxDistSq {
					nearestHeapPush(&heap, nearestHeapItem{nodeIdx: ci, distSq: dSq})
				}
			}
		}
	}
	return math3d.Vec3{}, false
}

// Raycast casts a 3D line segment from from to to through the Sparse Voxel Octree.
// It returns (to, false) when the entire segment stays strictly inside free space within Bounds,
// or (hit, true) with the first blocked intersection point along the segment when obstructed,
// non-finite, or leaving Bounds.
func (v *NavVolume) Raycast(from, to math3d.Vec3) (hit math3d.Vec3, blocked bool) {
	if v == nil || len(v.nodes) == 0 || !isFiniteVec3(from) || !isFiniteVec3(to) {
		return from, true
	}
	if !v.IsFree(from) {
		return from, true
	}
	if from == to {
		return to, false
	}
	fx, fy, fz := float64(from.X), float64(from.Y), float64(from.Z)
	dx := float64(to.X) - fx
	dy := float64(to.Y) - fy
	dz := float64(to.Z) - fz

	// Clip segment against v.bounds: leaving Bounds is blocked at the exit boundary.
	bTMin, bTMax, bHit := raySegmentSlabClosed(
		fx, fy, fz, dx, dy, dz,
		float64(v.bounds.Min.X), float64(v.bounds.Min.Y), float64(v.bounds.Min.Z),
		float64(v.bounds.Max.X), float64(v.bounds.Max.Y), float64(v.bounds.Max.Z),
	)
	if !bHit || bTMin > 1e-7 {
		return from, true
	}
	leavesBounds := !v.bounds.Contains(to) || bTMax < 1.0-1e-9
	tLimit := min(bTMax, 1.0)

	// Re-parameterize onto the Bounds-clipped segment [from, from + tLimit*(to-from)] so
	// rays targeting coordinates far outside Bounds never lose precision inside Bounds.
	cdx := dx * tLimit
	cdy := dy * tLimit
	cdz := dz * tLimit
	clippedLen := math.Sqrt(cdx*cdx + cdy*cdy + cdz*cdz)
	if clippedLen <= 1e-12 {
		if leavesBounds {
			return from, true
		}
		if !v.IsFree(to) {
			return to, true
		}
		return to, false
	}
	tEps := 1e-7
	if vEps := 1e-4 * v.voxelSize / clippedLen; vEps < tEps {
		tEps = vEps
	}

	if hitT, hitBlocked := v.rayNode(0, fx, fy, fz, cdx, cdy, cdz, 0, 1.0, tEps); hitBlocked {
		return math3d.Vec3{
			X: float32(fx + cdx*hitT),
			Y: float32(fy + cdy*hitT),
			Z: float32(fz + cdz*hitT),
		}, true
	}
	if leavesBounds {
		return math3d.Vec3{
			X: float32(fx + cdx),
			Y: float32(fy + cdy),
			Z: float32(fz + cdz),
		}, true
	}
	if !v.IsFree(to) {
		return to, true
	}
	return to, false
}

func raySegmentSlabClosed(fx, fy, fz, dx, dy, dz, minX, minY, minZ, maxX, maxY, maxZ float64) (tMin, tMax float64, ok bool) {
	tMin = 0.0
	tMax = 1.0

	if dx == 0 {
		if fx < minX || fx > maxX {
			return 0, 0, false
		}
	} else {
		inv := 1.0 / dx
		t0 := (minX - fx) * inv
		t1 := (maxX - fx) * inv
		if t0 > t1 {
			t0, t1 = t1, t0
		}
		tMin = max(tMin, t0)
		tMax = min(tMax, t1)
		if tMin > tMax {
			return 0, 0, false
		}
	}

	if dy == 0 {
		if fy < minY || fy > maxY {
			return 0, 0, false
		}
	} else {
		inv := 1.0 / dy
		t0 := (minY - fy) * inv
		t1 := (maxY - fy) * inv
		if t0 > t1 {
			t0, t1 = t1, t0
		}
		tMin = max(tMin, t0)
		tMax = min(tMax, t1)
		if tMin > tMax {
			return 0, 0, false
		}
	}

	if dz == 0 {
		if fz < minZ || fz > maxZ {
			return 0, 0, false
		}
	} else {
		inv := 1.0 / dz
		t0 := (minZ - fz) * inv
		t1 := (maxZ - fz) * inv
		if t0 > t1 {
			t0, t1 = t1, t0
		}
		tMin = max(tMin, t0)
		tMax = min(tMax, t1)
		if tMin > tMax {
			return 0, 0, false
		}
	}

	return tMin, tMax, true
}

// raySegmentSlabBlocked tests a ray segment against a blocked octree node [min, max).
// Axis-parallel rays sitting on an upper face (e.g. fx == maxX) belong to the adjacent free
// voxel under half-open [min, max) semantics unless maxX lies on v.bounds.Max (where leafAtPoint
// clamps Bounds.Max into that last voxel). Oblique rays piercing an interior edge or corner
// (tMin == tMax with 0 < tMin < 1) are conservatively rejected to prevent diagonal pinching.
func (v *NavVolume) raySegmentSlabBlocked(fx, fy, fz, dx, dy, dz, minX, minY, minZ, maxX, maxY, maxZ, segMin, segMax float64) (tMin, tMax float64, ok bool) {
	tMin = segMin
	tMax = segMax
	bEps := v.voxelSize * 1e-6

	if dx == 0 {
		atUpperBound := maxX >= float64(v.bounds.Max.X)-bEps && fx <= float64(v.bounds.Max.X)+bEps
		if fx < minX || (fx >= maxX && !atUpperBound) {
			return 0, 0, false
		}
	} else {
		inv := 1.0 / dx
		t0 := (minX - fx) * inv
		t1 := (maxX - fx) * inv
		if t0 > t1 {
			t0, t1 = t1, t0
		}
		tMin = max(tMin, t0)
		tMax = min(tMax, t1)
		if tMin > tMax {
			return 0, 0, false
		}
	}

	if dy == 0 {
		atUpperBound := maxY >= float64(v.bounds.Max.Y)-bEps && fy <= float64(v.bounds.Max.Y)+bEps
		if fy < minY || (fy >= maxY && !atUpperBound) {
			return 0, 0, false
		}
	} else {
		inv := 1.0 / dy
		t0 := (minY - fy) * inv
		t1 := (maxY - fy) * inv
		if t0 > t1 {
			t0, t1 = t1, t0
		}
		tMin = max(tMin, t0)
		tMax = min(tMax, t1)
		if tMin > tMax {
			return 0, 0, false
		}
	}

	if dz == 0 {
		atUpperBound := maxZ >= float64(v.bounds.Max.Z)-bEps && fz <= float64(v.bounds.Max.Z)+bEps
		if fz < minZ || (fz >= maxZ && !atUpperBound) {
			return 0, 0, false
		}
	} else {
		inv := 1.0 / dz
		t0 := (minZ - fz) * inv
		t1 := (maxZ - fz) * inv
		if t0 > t1 {
			t0, t1 = t1, t0
		}
		tMin = max(tMin, t0)
		tMax = min(tMax, t1)
		if tMin > tMax {
			return 0, 0, false
		}
	}

	return tMin, tMax, true
}

type rayChildHit struct {
	idx  int32
	tMin float64
	tMax float64
}

func (v *NavVolume) rayNode(idx int32, fx, fy, fz, dx, dy, dz, segMin, segMax, tEps float64) (float64, bool) {
	n := &v.nodes[idx]
	if n.state == navVolFree {
		return 1.0, false
	}
	minX, minY, minZ, maxX, maxY, maxZ := v.nodeBox64(idx)
	// Ignore octree padding nodes wholly outside v.bounds so rays on Bounds.Max faces match IsFree.
	bEps := v.voxelSize * 1e-6
	if minX >= float64(v.bounds.Max.X)-bEps ||
		minY >= float64(v.bounds.Max.Y)-bEps ||
		minZ >= float64(v.bounds.Max.Z)-bEps {
		return 1.0, false
	}
	tMin, tMax, ok := v.raySegmentSlabBlocked(fx, fy, fz, dx, dy, dz, minX, minY, minZ, maxX, maxY, maxZ, segMin, segMax)
	if !ok {
		return 1.0, false
	}
	if n.state == navVolBlocked {
		if tMax > tMin+tEps {
			return tMin, true
		}
		// Point touch (tMin ~= tMax): ignore endpoint grazing (endpoints are checked via IsFree),
		// but reject interior edge/corner pinches between diagonally touching blocked voxels.
		if tMin > tEps && tMin < 1.0-tEps {
			return tMin, true
		}
		return 1.0, false
	}

	// Mixed node: gather intersected children on stack, sort by ascending tMin, visit in front-to-back order.
	var hits [8]rayChildHit
	nh := 0
	fc := n.firstChild
	for c := int32(0); c < 8; c++ {
		ci := fc + c
		if v.nodes[ci].state == navVolFree {
			continue
		}
		cMinX, cMinY, cMinZ, cMaxX, cMaxY, cMaxZ := v.nodeBox64(ci)
		if cMinX >= float64(v.bounds.Max.X)-bEps ||
			cMinY >= float64(v.bounds.Max.Y)-bEps ||
			cMinZ >= float64(v.bounds.Max.Z)-bEps {
			continue
		}
		ctMin, ctMax, cOk := v.raySegmentSlabBlocked(fx, fy, fz, dx, dy, dz, cMinX, cMinY, cMinZ, cMaxX, cMaxY, cMaxZ, tMin, tMax)
		if !cOk {
			continue
		}
		hits[nh] = rayChildHit{idx: ci, tMin: ctMin, tMax: ctMax}
		nh++
	}
	// Insertion sort <= 8 entries deterministically by (tMin, idx).
	for i := 1; i < nh; i++ {
		cur := hits[i]
		j := i - 1
		for j >= 0 && (cur.tMin < hits[j].tMin || (cur.tMin == hits[j].tMin && cur.idx < hits[j].idx)) {
			hits[j+1] = hits[j]
			j--
		}
		hits[j+1] = cur
	}
	for i := range nh {
		if ht, blocked := v.rayNode(hits[i].idx, fx, fy, fz, dx, dy, dz, hits[i].tMin, hits[i].tMax, tEps); blocked {
			return ht, true
		}
	}
	return 1.0, false
}

// --- Deterministic face-adjacent octree leaf neighbor traversal ---

// faceChildOctants lists the 4 child octants of a mixed node that touch a given neighbor face,
// indexed by direction from the source node: 0=-X, 1=+X, 2=-Y, 3=+Y, 4=-Z, 5=+Z.
var faceChildOctants = [6][4]int32{
	{1, 3, 5, 7}, // -X neighbor's +X face (dx == 1)
	{0, 2, 4, 6}, // +X neighbor's -X face (dx == 0)
	{2, 3, 6, 7}, // -Y neighbor's +Y face (dy == 1)
	{0, 1, 4, 5}, // +Y neighbor's -Y face (dy == 0)
	{4, 5, 6, 7}, // -Z neighbor's +Z face (dz == 1)
	{0, 1, 2, 3}, // +Z neighbor's -Z face (dz == 0)
}

func (v *NavVolume) appendFreeNeighbors(idx int32, dst []int32) []int32 {
	n := &v.nodes[idx]
	gx, gy, gz := n.gx, n.gy, n.gz
	level := n.level
	sz := int32(1) << level

	dirs := [6][3]int32{
		{gx - 1, gy, gz},
		{gx + sz, gy, gz},
		{gx, gy - 1, gz},
		{gx, gy + sz, gz},
		{gx, gy, gz - 1},
		{gx, gy, gz + sz},
	}

	for d, q := range dirs {
		qx, qy, qz := q[0], q[1], q[2]
		if qx < 0 || qx >= v.gridDim || qy < 0 || qy >= v.gridDim || qz < 0 || qz >= v.gridDim {
			continue
		}
		// Walk down from root to the node at (qx, qy, qz) with level >= n.level (or a leaf).
		cur := int32(0)
		for {
			cn := &v.nodes[cur]
			if cn.state != navVolMixed || cn.level == level {
				break
			}
			bit := uint(cn.level - 1)
			oct := ((qx >> bit) & 1) | (((qy >> bit) & 1) << 1) | (((qz >> bit) & 1) << 2)
			cur = cn.firstChild + oct
		}
		dst = v.collectFaceFreeLeaves(cur, d, dst)
	}
	return dst
}

func (v *NavVolume) collectFaceFreeLeaves(idx int32, dir int, dst []int32) []int32 {
	n := &v.nodes[idx]
	switch n.state {
	case navVolFree:
		return append(dst, idx)
	case navVolBlocked:
		return dst
	case navVolMixed:
		fc := n.firstChild
		for _, oct := range faceChildOctants[dir] {
			dst = v.collectFaceFreeLeaves(fc+oct, dir, dst)
		}
		return dst
	}
	return dst
}

// --- Lazy Theta* + 3D raycast string-pulling & pathfind.IncrementalSearch ---

var _ pathfind.IncrementalSearch = (*NavVolumeSearch)(nil)

type navVolSearchState struct {
	nodeID  int32
	pos     math3d.Vec3
	g       float64
	h       float64
	parent  int32 // index into states slice, or -1 for start
	closed  bool
	heapPos int
}

type navVolHeapEntry struct {
	stateID int32
	nodeID  int32
	f       float64
	h       float64
}

// NavVolumeSearch runs a deterministic 3D Lazy Theta* search over a NavVolume incrementally
// across bounded Step calls, with collision-verified 3D raycast string-pulling on Result.
//
// *NavVolumeSearch implements pathfind.IncrementalSearch so it can be scheduled directly on
// pathfind.PathQueue alongside 2D grid, 2D NavMesh, and 3D NavMesh searches.
type NavVolumeSearch struct {
	vol       *NavVolume
	volRev    uint64
	start     math3d.Vec3
	goal      math3d.Vec3
	opts      pathfind.PathOptions
	startLeaf int32
	goalLeaf  int32

	directOK bool

	states   []navVolSearchState
	stateIdx map[int32]int32 // lookup only (never iterated) for deterministic O(1) mapping
	open     []navVolHeapEntry
	nbBuf    []int32

	status     pathfind.SearchStatus
	exhausted  bool
	expansions int

	goalState int32
	hasBest   bool
	bestState int32
	bestH     float64
	bestG     float64

	resultReady  bool
	cachedResult NavVolumePathResult
}

// FindPath returns a smooth, collision-free 3D path from start to goal through v, or nil when
// no complete path exists or either endpoint is invalid/blocked.
func (v *NavVolume) FindPath(start, goal math3d.Vec3) []math3d.Vec3 {
	res := v.FindPathWithOptions(start, goal, pathfind.PathOptions{})
	if !res.Found {
		return nil
	}
	return res.Path
}

// FindPathWithOptions runs a bounded/partial 3D path search from start to goal through v.
func (v *NavVolume) FindPathWithOptions(start, goal math3d.Vec3, opts pathfind.PathOptions) NavVolumePathResult {
	s := NewNavVolumeSearch(v, start, goal, opts)
	if !s.Status().Done() {
		s.step(-1)
	}
	return s.Result()
}

// NewNavVolumeSearch initializes an incremental 3D volumetric path search from start to goal
// through vol under opts.
func NewNavVolumeSearch(vol *NavVolume, start, goal math3d.Vec3, opts pathfind.PathOptions) *NavVolumeSearch {
	s := &NavVolumeSearch{
		vol:       vol,
		start:     start,
		goal:      goal,
		opts:      opts,
		startLeaf: -1,
		goalLeaf:  -1,
		goalState: -1,
		bestState: -1,
		status:    pathfind.SearchFailed,
	}
	if vol == nil || len(vol.nodes) == 0 || !isFiniteVec3(start) || !isFiniteVec3(goal) {
		return s
	}
	s.volRev = vol.rev

	startLeaf := vol.leafAtPoint(start)
	if startLeaf < 0 || vol.nodes[startLeaf].state != navVolFree {
		return s
	}
	s.startLeaf = startLeaf

	goalLeaf := vol.leafAtPoint(goal)
	if goalLeaf >= 0 && vol.nodes[goalLeaf].state == navVolFree {
		s.goalLeaf = goalLeaf
	} else if !opts.AllowPartial {
		return s
	}

	// Fast path: direct collision-free line of sight (including same-leaf start & goal).
	if s.goalLeaf >= 0 {
		if start.ApproxEqual(goal, 1e-5) || s.startLeaf == s.goalLeaf {
			s.directOK = true
			s.status = pathfind.SearchComplete
			s.finalizeResult()
			return s
		}
		if _, blocked := vol.Raycast(start, goal); !blocked {
			s.directOK = true
			s.status = pathfind.SearchComplete
			s.finalizeResult()
			return s
		}
	}

	s.stateIdx = make(map[int32]int32, 64)
	s.states = make([]navVolSearchState, 0, 64)
	s.open = make([]navVolHeapEntry, 0, 64)
	s.nbBuf = make([]int32, 0, 32)

	startPos := vol.leafCenter(startLeaf)
	h0 := dist3D(startPos, goal)
	g0 := dist3D(start, startPos)
	st0 := s.getOrCreateState(startLeaf, startPos, h0)
	s.states[st0].g = g0
	s.states[st0].parent = -1
	s.pushOrUpdate(st0, g0+h0, h0)

	if opts.AllowPartial {
		s.hasBest = true
		s.bestState = st0
		s.bestH = h0
		s.bestG = g0
	}

	s.status = pathfind.SearchInProgress
	return s
}

func (s *NavVolumeSearch) getOrCreateState(nodeID int32, pos math3d.Vec3, h float64) int32 {
	if sid, ok := s.stateIdx[nodeID]; ok {
		return sid
	}
	sid := int32(len(s.states))
	s.states = append(s.states, navVolSearchState{
		nodeID:  nodeID,
		pos:     pos,
		g:       math.Inf(1),
		h:       h,
		parent:  -1,
		heapPos: -1,
	})
	s.stateIdx[nodeID] = sid
	return sid
}

func navVolEntryLess(a, b navVolHeapEntry) bool {
	if a.f != b.f {
		return a.f < b.f
	}
	if a.h != b.h {
		return a.h < b.h
	}
	return a.nodeID < b.nodeID
}

func (s *NavVolumeSearch) siftUp(pos int) {
	for pos > 0 {
		p := (pos - 1) >> 1
		if !navVolEntryLess(s.open[pos], s.open[p]) {
			break
		}
		s.open[p], s.open[pos] = s.open[pos], s.open[p]
		s.states[s.open[p].stateID].heapPos = p
		s.states[s.open[pos].stateID].heapPos = pos
		pos = p
	}
}

func (s *NavVolumeSearch) siftDown(pos int) {
	n := len(s.open)
	for {
		l := 2*pos + 1
		if l >= n {
			break
		}
		best := l
		if r := l + 1; r < n && navVolEntryLess(s.open[r], s.open[l]) {
			best = r
		}
		if !navVolEntryLess(s.open[best], s.open[pos]) {
			break
		}
		s.open[pos], s.open[best] = s.open[best], s.open[pos]
		s.states[s.open[pos].stateID].heapPos = pos
		s.states[s.open[best].stateID].heapPos = best
		pos = best
	}
}

func (s *NavVolumeSearch) pushOrUpdate(sid int32, f, h float64) {
	st := &s.states[sid]
	if pos := st.heapPos; pos >= 0 {
		s.open[pos].f = f
		s.open[pos].h = h
		s.siftUp(pos)
		s.siftDown(st.heapPos)
		return
	}
	pos := len(s.open)
	s.open = append(s.open, navVolHeapEntry{stateID: sid, nodeID: st.nodeID, f: f, h: h})
	st.heapPos = pos
	s.siftUp(pos)
}

func (s *NavVolumeSearch) popOpen() int32 {
	top := s.open[0]
	last := len(s.open) - 1
	s.states[top.stateID].heapPos = -1
	if last > 0 {
		s.open[0] = s.open[last]
		s.states[s.open[0].stateID].heapPos = 0
		s.open = s.open[:last]
		s.siftDown(0)
	} else {
		s.open = s.open[:0]
	}
	return top.stateID
}

// Step advances the search by at most maxExpansions octree leaf expansions and returns the
// updated status along with the exact number of expansions performed.
func (s *NavVolumeSearch) Step(maxExpansions int) (status pathfind.SearchStatus, expansions int) {
	if s == nil {
		return pathfind.SearchFailed, 0
	}
	if maxExpansions <= 0 || s.status.Done() {
		return s.status, 0
	}
	return s.step(maxExpansions)
}

func (s *NavVolumeSearch) step(stepLimit int) (pathfind.SearchStatus, int) {
	if s.status.Done() {
		return s.status, 0
	}
	if s.vol.rev != s.volRev {
		// Volume mutated mid-search; fail cleanly rather than indexing stale octree node IDs.
		s.status = pathfind.SearchFailed
		s.finalizeResult()
		return s.status, 0
	}

	budget := stepLimit
	if s.opts.MaxExpansions > 0 {
		rem := s.opts.MaxExpansions - s.expansions
		if rem <= 0 {
			s.finishExhausted()
			return s.status, 0
		}
		if budget < 0 || rem < budget {
			budget = rem
		}
	}

	vol := s.vol
	goal := s.goal
	done := 0

	for len(s.open) > 0 && (budget < 0 || done < budget) {
		curSID := s.popOpen()
		done++
		s.expansions++

		// Lazy Theta* line-of-sight verification on pop: if parent does not have unobstructed
		// 3D line of sight to cur, re-parent cur to its best closed face-adjacent neighbor.
		cur := &s.states[curSID]
		s.nbBuf = vol.appendFreeNeighbors(cur.nodeID, s.nbBuf[:0])
		if cur.parent >= 0 {
			parentPos := s.states[cur.parent].pos
			if _, blocked := vol.Raycast(parentPos, cur.pos); blocked {
				bestG := math.Inf(1)
				bestParent := int32(-1)
				bestNodeID := int32(math.MaxInt32)
				for _, nbNode := range s.nbBuf {
					nbSID, ok := s.stateIdx[nbNode]
					if !ok || !s.states[nbSID].closed {
						continue
					}
					candG := s.states[nbSID].g + dist3D(s.states[nbSID].pos, cur.pos)
					if candG < bestG || (candG == bestG && nbNode < bestNodeID) {
						bestG = candG
						bestParent = nbSID
						bestNodeID = nbNode
					}
				}
				if bestParent >= 0 {
					cur.g = bestG
					cur.parent = bestParent
					// If re-parenting goalLeaf worsened its cost above another open candidate, re-queue once.
					if cur.nodeID == s.goalLeaf && len(s.open) > 0 && cur.g+cur.h > s.open[0].f+1e-9 {
						s.pushOrUpdate(curSID, cur.g+cur.h, cur.h)
						continue
					}
				}
			}
		}

		cur.closed = true

		if s.opts.AllowPartial {
			if !s.hasBest || cur.h < s.bestH || (cur.h == s.bestH && (cur.g < s.bestG || (cur.g == s.bestG && cur.nodeID < s.states[s.bestState].nodeID))) {
				s.hasBest = true
				s.bestState = curSID
				s.bestH = cur.h
				s.bestG = cur.g
			}
		}

		if cur.nodeID == s.goalLeaf {
			s.goalState = curSID
			s.status = pathfind.SearchComplete
			s.finalizeResult()
			return s.status, done
		}

		// Relax face-adjacent free leaves using Lazy Theta* optimistic parent shortcut.
		// Copy cur's immutable fields before getOrCreateState may grow s.states.
		curParent := cur.parent
		curPos := cur.pos
		curG := cur.g
		var baseSID int32
		var basePos math3d.Vec3
		var baseG float64
		if curParent >= 0 {
			baseSID = curParent
			basePos = s.states[curParent].pos
			baseG = s.states[curParent].g
		} else {
			baseSID = curSID
			basePos = curPos
			baseG = curG
		}

		for _, nbNode := range s.nbBuf {
			nbSID, exists := s.stateIdx[nbNode]
			if exists && s.states[nbSID].closed {
				continue
			}
			var nbPos math3d.Vec3
			var nbH float64
			if exists {
				nbPos = s.states[nbSID].pos
				nbH = s.states[nbSID].h
			} else {
				nbPos = vol.leafCenter(nbNode)
				nbH = dist3D(nbPos, goal)
				nbSID = s.getOrCreateState(nbNode, nbPos, nbH)
			}
			candG := baseG + dist3D(basePos, nbPos)
			if candG+1e-12 < s.states[nbSID].g {
				s.states[nbSID].g = candG
				s.states[nbSID].parent = baseSID
				s.pushOrUpdate(nbSID, candG+nbH, nbH)
			}
		}
	}

	if len(s.open) == 0 {
		s.exhausted = false
		if s.opts.AllowPartial && s.hasBest {
			s.status = pathfind.SearchPartial
		} else {
			s.status = pathfind.SearchFailed
		}
		s.finalizeResult()
	} else if s.opts.MaxExpansions > 0 && s.expansions >= s.opts.MaxExpansions {
		s.finishExhausted()
	}
	return s.status, done
}

func (s *NavVolumeSearch) finishExhausted() {
	s.exhausted = true
	if s.opts.AllowPartial && s.hasBest {
		s.status = pathfind.SearchPartial
	} else {
		s.status = pathfind.SearchFailed
	}
	s.finalizeResult()
}

func (s *NavVolumeSearch) finalizeResult() {
	if s.resultReady {
		return
	}
	s.resultReady = true
	res := NavVolumePathResult{
		Exhausted:  s.exhausted,
		Expansions: s.expansions,
	}
	if s.vol == nil || s.vol.rev != s.volRev {
		s.cachedResult = res
		return
	}
	switch s.status {
	case pathfind.SearchComplete:
		res.Found = true
		if s.directOK {
			if s.start.ApproxEqual(s.goal, 1e-5) {
				res.Path = []math3d.Vec3{s.start}
			} else {
				res.Path = []math3d.Vec3{s.start, s.goal}
			}
		} else {
			raw := s.reconstructChain(s.goalState, s.goal)
			res.Path = s.vol.stringPull3D(raw)
		}

	case pathfind.SearchPartial:
		res.Found = true
		res.Partial = true
		bestNode := s.states[s.bestState].nodeID
		_, cx, cy, cz := s.vol.pointDistSqToClippedNode(float64(s.goal.X), float64(s.goal.Y), float64(s.goal.Z), bestNode)
		endPt := s.vol.nudgePointInsideLeaf(cx, cy, cz, bestNode)
		raw := s.reconstructChain(s.bestState, endPt)
		res.Path = s.vol.stringPull3D(raw)
	}
	s.cachedResult = res
}

// Status returns the search's current lifecycle state.
func (s *NavVolumeSearch) Status() pathfind.SearchStatus {
	if s == nil {
		return pathfind.SearchFailed
	}
	return s.status
}

// Expansions returns the cumulative number of octree leaf nodes expanded so far.
func (s *NavVolumeSearch) Expansions() int {
	if s == nil {
		return 0
	}
	return s.expansions
}

// Result returns the search outcome once finished (or a result with Found == false while still
// in progress). Completed or partial paths are materialized when the search finishes, so later
// mutations to the NavVolume never read stale octree node indices.
func (s *NavVolumeSearch) Result() NavVolumePathResult {
	if s == nil {
		return NavVolumePathResult{}
	}
	if s.resultReady {
		res := s.cachedResult
		if len(res.Path) > 0 {
			cp := make([]math3d.Vec3, len(res.Path))
			copy(cp, res.Path)
			res.Path = cp
		}
		return res
	}
	return NavVolumePathResult{
		Exhausted:  s.exhausted,
		Expansions: s.expansions,
	}
}

func (s *NavVolumeSearch) reconstructChain(endSID int32, finalPt math3d.Vec3) []math3d.Vec3 {
	var rev []math3d.Vec3
	for cur := endSID; cur >= 0; cur = s.states[cur].parent {
		rev = append(rev, s.states[cur].pos)
	}
	out := make([]math3d.Vec3, 0, len(rev)+2)
	out = append(out, s.start)
	for i := len(rev) - 1; i >= 0; i-- {
		if !out[len(out)-1].ApproxEqual(rev[i], 1e-5) {
			out = append(out, rev[i])
		}
	}
	if !out[len(out)-1].ApproxEqual(finalPt, 1e-5) {
		out = append(out, finalPt)
	}
	return out
}

// stringPull3D shortens a raw 3D waypoint chain by greedily replacing multi-segment legs with
// single straight segments whenever v.Raycast confirms the shortcut stays strictly collision-free.
func (v *NavVolume) stringPull3D(raw []math3d.Vec3) []math3d.Vec3 {
	if len(raw) <= 2 || v == nil {
		return raw
	}
	out := make([]math3d.Vec3, 0, len(raw))
	out = append(out, raw[0])
	anchor := 0
	for anchor < len(raw)-1 {
		// Find farthest reachable waypoint from raw[anchor].
		next := anchor + 1
		for cand := len(raw) - 1; cand > anchor+1; cand-- {
			if _, blocked := v.Raycast(raw[anchor], raw[cand]); !blocked {
				next = cand
				break
			}
		}
		if !out[len(out)-1].ApproxEqual(raw[next], 1e-5) {
			out = append(out, raw[next])
		}
		anchor = next
	}
	return out
}

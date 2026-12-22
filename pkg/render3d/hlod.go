package render3d

import (
	"bytes"
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/png"
	"io"
	"math"
	"slices"

	"github.com/nsgo-dev/nsgo-game/internal/glb"
	"github.com/nsgo-dev/nsgo-game/pkg/gltf"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
)

// HLOD clustering, atlas baking, and validation constants.
const (
	// DefaultHLODClusterCellSize is the default uniform 3D spatial grid cell size in world units.
	DefaultHLODClusterCellSize float32 = 32
	// DefaultHLODMaxClusterRadius is the default maximum cluster bounding radius for hierarchical clustering.
	DefaultHLODMaxClusterRadius float32 = 16
	// DefaultHLODMinClusterObjects is the default minimum number of objects required to form an HLOD cluster.
	DefaultHLODMinClusterObjects = 2

	// DefaultHLODReductionRatio is the default triangle reduction ratio when TargetTriangles is unset.
	DefaultHLODReductionRatio float32 = 0.25
	// DefaultHLODAtlasSize is the default square PBR atlas resolution in pixels.
	DefaultHLODAtlasSize = 512
	// MinHLODAtlasSize is the smallest supported HLOD PBR atlas dimension in pixels.
	MinHLODAtlasSize = 64
	// MaxHLODAtlasSize is the largest supported HLOD PBR atlas dimension in pixels.
	MaxHLODAtlasSize = 2048

	// DefaultHLODGutterPixels is the default UV chart padding and dilation width in pixels.
	DefaultHLODGutterPixels = 4
	// MaxHLODGutterPixels is the maximum UV chart padding and dilation width in pixels.
	MaxHLODGutterPixels = 32

	// DefaultHLODChartAngleDegrees is the default maximum angle in degrees between a chart seed face normal and member face normals.
	DefaultHLODChartAngleDegrees float32 = 45
	// MaxHLODSelfOcclusionSamples caps per-texel hemisphere AO raycast samples during HLOD baking.
	MaxHLODSelfOcclusionSamples = 32
	// DefaultHLODSwitchDistanceMultiplier multiplies cluster bounding radius when callers omit an explicit switch distance.
	DefaultHLODSwitchDistanceMultiplier float32 = 4

	hlodMaxGridCellCoord = 1e9
	hlodGeneratorName    = "nsgo-dev/nsgo-game render3d hlod"
)

// ErrInvalidHLOD is wrapped by errors returned when validating inputs, clustering objects, baking HLOD proxies, or encoding HLOD GLB assets.
var ErrInvalidHLOD = errors.New("render3d: invalid HLOD")

// HLODClusterMode selects the spatial clustering strategy used by [ClusterHLODObjects].
type HLODClusterMode uint8

const (
	// HLODClusterGrid groups static opaque objects into uniform 3D grid cells of CellSize world units (the zero default).
	HLODClusterGrid HLODClusterMode = iota
	// HLODClusterHierarchical greedily merges the closest bounding-volume pairs while combined cluster radius stays within MaxClusterRadius.
	HLODClusterHierarchical
)

// String returns the canonical lowercase name of m.
func (m HLODClusterMode) String() string {
	switch m {
	case HLODClusterGrid:
		return "grid"
	case HLODClusterHierarchical:
		return "hierarchical"
	default:
		return "unknown"
	}
}

func validHLODClusterMode(m HLODClusterMode) bool {
	return m == HLODClusterGrid || m == HLODClusterHierarchical
}

// HLODClusterOptions configures [ClusterHLODObjects].
type HLODClusterOptions struct {
	// Mode selects uniform grid ([HLODClusterGrid], default) or hierarchical bounding-volume ([HLODClusterHierarchical]) clustering.
	Mode HLODClusterMode
	// CellSize sets the 3D grid cell edge length in world units for [HLODClusterGrid]. Zero defaults to [DefaultHLODClusterCellSize] (32).
	CellSize float32
	// MaxClusterRadius caps the bounding sphere radius of each merged cluster for [HLODClusterHierarchical]. Zero defaults to 0.5*CellSize when CellSize > 0, else [DefaultHLODMaxClusterRadius] (16).
	MaxClusterRadius float32
	// MinClusterObjects skips clusters with fewer objects than this threshold. Zero defaults to [DefaultHLODMinClusterObjects] (2); set 1 to keep singletons.
	MinClusterObjects int
	// MinDrawCalls optionally skips clusters whose combined source draw calls are below this threshold (0 disables the check).
	MinDrawCalls int
	// MaxClusterObjects optionally caps how many objects can belong to one cluster (0 means unlimited).
	MaxClusterObjects int
}

// Validate checks every field of o. Errors wrap [ErrInvalidHLOD].
func (o HLODClusterOptions) Validate() error {
	if !validHLODClusterMode(o.Mode) {
		return fmt.Errorf("%w: unknown cluster mode %d", ErrInvalidHLOD, o.Mode)
	}
	if !finite(o.CellSize) || o.CellSize < 0 {
		return fmt.Errorf("%w: cell size %v must be finite and non-negative", ErrInvalidHLOD, o.CellSize)
	}
	if !finite(o.MaxClusterRadius) || o.MaxClusterRadius < 0 {
		return fmt.Errorf("%w: max cluster radius %v must be finite and non-negative", ErrInvalidHLOD, o.MaxClusterRadius)
	}
	if o.MinClusterObjects < 0 {
		return fmt.Errorf("%w: min cluster objects %d must not be negative", ErrInvalidHLOD, o.MinClusterObjects)
	}
	if o.MinDrawCalls < 0 {
		return fmt.Errorf("%w: min draw calls %d must not be negative", ErrInvalidHLOD, o.MinDrawCalls)
	}
	if o.MaxClusterObjects < 0 {
		return fmt.Errorf("%w: max cluster objects %d must not be negative", ErrInvalidHLOD, o.MaxClusterObjects)
	}
	minObj := o.MinClusterObjects
	if minObj == 0 {
		minObj = DefaultHLODMinClusterObjects
	}
	if o.MaxClusterObjects > 0 && o.MaxClusterObjects < minObj {
		return fmt.Errorf("%w: max cluster objects %d must be >= min cluster objects %d", ErrInvalidHLOD, o.MaxClusterObjects, minObj)
	}
	return nil
}

func (o HLODClusterOptions) normalized() (cellSize, maxRadius float32, minObj, minDraws, maxObj int) {
	cellSize = o.CellSize
	if cellSize == 0 {
		cellSize = DefaultHLODClusterCellSize
	}
	maxRadius = o.MaxClusterRadius
	if maxRadius == 0 {
		if o.CellSize > 0 {
			maxRadius = o.CellSize * 0.5
		} else {
			maxRadius = DefaultHLODMaxClusterRadius
		}
	}
	minObj = o.MinClusterObjects
	if minObj == 0 {
		minObj = DefaultHLODMinClusterObjects
	}
	minDraws = o.MinDrawCalls
	maxObj = o.MaxClusterObjects
	return cellSize, maxRadius, minObj, minDraws, maxObj
}

// HLODSourceObject describes one candidate scene object for [ClusterHLODObjects].
// Zero-value boolean flags mark a static, opaque, rigid, visible object.
type HLODSourceObject struct {
	// ID uniquely identifies the object for deterministic ordering and visibility wiring.
	ID string
	// Bounds is the object's world-space AABB. When empty, [ClusterHLODObjects] computes it from Parts.
	Bounds math3d.AABB
	// Parts holds the object's geometry parts when clustering directly from bake inputs.
	Parts []HLODBakePart
	// DrawCalls overrides the object's draw-call count for MinDrawCalls filtering (0 defaults to max(len(Parts), 1)).
	DrawCalls int
	// Dynamic excludes moving or non-static objects from HLOD clustering.
	Dynamic bool
	// Transparent excludes alpha-blended or transmissive objects from HLOD clustering.
	Transparent bool
	// Skinned excludes skeleton-deformed objects from HLOD clustering.
	Skinned bool
	// Hidden excludes hidden or disabled objects from HLOD clustering.
	Hidden bool
}

// HLODCluster describes one deterministic spatial cluster of static opaque objects produced by [ClusterHLODObjects].
type HLODCluster struct {
	// ID is the deterministic sequential cluster identifier ("hlod_0000", "hlod_0001", ...).
	ID string
	// Cell holds the integer 3D grid cell coordinates for [HLODClusterGrid] (zero for hierarchical mode).
	Cell [3]int
	// Bounds is the combined world-space AABB of every object in the cluster.
	Bounds math3d.AABB
	// Center is Bounds.Center() in world space.
	Center math3d.Vec3
	// Radius is the bounding sphere radius around Center covering Bounds.
	Radius float32
	// ObjectIDs lists the member object IDs in deterministic sorted order.
	ObjectIDs []string
	// ObjectIndices lists the original input slice indices parallel to ObjectIDs.
	ObjectIndices []int
	// DrawCalls is the total original draw-call count collapsed by this cluster.
	DrawCalls int
}

type hlodClusterItem struct {
	id        string
	origIdx   int
	bounds    math3d.AABB
	center    math3d.Vec3
	drawCalls int
}

// ClusterHLODObjects spatially partitions eligible static opaque objects into deterministic [HLODCluster] groups.
// Non-static (Dynamic), Transparent, Skinned, Hidden, empty, and all-AlphaBlend objects are skipped cleanly.
func ClusterHLODObjects(objects []HLODSourceObject, opts HLODClusterOptions) ([]HLODCluster, error) {
	if err := opts.Validate(); err != nil {
		return nil, err
	}
	if len(objects) == 0 {
		return nil, nil
	}

	// Collect explicit non-empty IDs first so synthesized IDs never collide with caller-supplied IDs.
	seenIDs := make(map[string]struct{}, len(objects))
	for i := range objects {
		id := objects[i].ID
		if id == "" {
			continue
		}
		if _, dup := seenIDs[id]; dup {
			return nil, fmt.Errorf("%w: duplicate object ID %q", ErrInvalidHLOD, id)
		}
		seenIDs[id] = struct{}{}
	}

	eligible := make([]hlodClusterItem, 0, len(objects))
	synthCounter := 0

	for i := range objects {
		obj := &objects[i]
		if obj.Dynamic || obj.Transparent || obj.Skinned || obj.Hidden {
			continue
		}

		// Filter out objects whose parts are exclusively alpha-blended.
		if len(obj.Parts) > 0 {
			hasOpaque := false
			for pi := range obj.Parts {
				if obj.Parts[pi].AlphaMode != AlphaBlend {
					hasOpaque = true
					break
				}
			}
			if !hasOpaque {
				continue
			}
		}

		bounds := obj.Bounds
		isUnset := bounds == (math3d.AABB{}) || bounds == math3d.AABBEmpty()
		if isUnset {
			var err error
			bounds, err = hlodPartsWorldBounds(obj.Parts)
			if err != nil {
				return nil, fmt.Errorf("%w: object %q: %v", ErrInvalidHLOD, obj.ID, err)
			}
			if bounds.Empty() {
				continue
			}
		} else {
			if !finite3(bounds.Min) || !finite3(bounds.Max) {
				return nil, fmt.Errorf("%w: object %q has non-finite bounds", ErrInvalidHLOD, obj.ID)
			}
			if bounds.Empty() {
				continue
			}
		}

		center := bounds.Center()
		if !finite3(center) {
			return nil, fmt.Errorf("%w: object %q bounds center is not finite", ErrInvalidHLOD, obj.ID)
		}

		draws := obj.DrawCalls
		if draws <= 0 {
			draws = len(obj.Parts)
			if draws <= 0 {
				draws = 1
			}
		}

		id := obj.ID
		if id == "" {
			for {
				cand := fmt.Sprintf("object_%04d", synthCounter)
				synthCounter++
				if _, exists := seenIDs[cand]; !exists {
					id = cand
					seenIDs[id] = struct{}{}
					break
				}
			}
		}
		eligible = append(eligible, hlodClusterItem{
			id:        id,
			origIdx:   i,
			bounds:    bounds,
			center:    center,
			drawCalls: draws,
		})
	}

	if len(eligible) == 0 {
		return nil, nil
	}

	// Canonical deterministic input order independent of caller ordering.
	slices.SortFunc(eligible, func(a, b hlodClusterItem) int {
		if c := cmp.Compare(a.id, b.id); c != 0 {
			return c
		}
		return cmp.Compare(a.origIdx, b.origIdx)
	})

	cellSize, maxRadius, minObj, minDraws, maxObj := opts.normalized()
	var clusters []HLODCluster
	if opts.Mode == HLODClusterGrid {
		var err error
		clusters, err = clusterHLODGrid(eligible, cellSize, minObj, minDraws, maxObj)
		if err != nil {
			return nil, err
		}
	} else {
		clusters = clusterHLODHierarchical(eligible, maxRadius, minObj, minDraws, maxObj)
	}

	for i := range clusters {
		clusters[i].ID = fmt.Sprintf("hlod_%04d", i)
	}
	return clusters, nil
}

func hlodPartsWorldBounds(parts []HLODBakePart) (math3d.AABB, error) {
	aabb := math3d.AABBEmpty()
	for pi := range parts {
		p := &parts[pi]
		if p.AlphaMode == AlphaBlend {
			continue
		}
		if len(p.Mesh.Positions) == 0 {
			continue
		}
		xf := p.Transform
		if xf == (math3d.Mat4{}) {
			xf = math3d.Mat4Identity()
		}
		for _, v := range xf {
			if !finite(v) {
				return math3d.AABB{}, fmt.Errorf("part %d transform contains non-finite value", pi)
			}
		}
		for vi, pos := range p.Mesh.Positions {
			if !finite3(pos) {
				return math3d.AABB{}, fmt.Errorf("part %d position %d is not finite", pi, vi)
			}
			wp := xf.TransformPoint(pos)
			if !finite3(wp) {
				return math3d.AABB{}, fmt.Errorf("part %d transformed position %d overflows float32", pi, vi)
			}
			aabb = aabb.ExpandPoint(wp)
		}
	}
	return aabb, nil
}

func makeHLODCluster(cell [3]int, items []hlodClusterItem) HLODCluster {
	sorted := slices.Clone(items)
	slices.SortFunc(sorted, func(a, b hlodClusterItem) int {
		if c := cmp.Compare(a.id, b.id); c != 0 {
			return c
		}
		return cmp.Compare(a.origIdx, b.origIdx)
	})
	bounds := math3d.AABBEmpty()
	ids := make([]string, len(sorted))
	indices := make([]int, len(sorted))
	draws := 0
	for i, it := range sorted {
		bounds = bounds.Union(it.bounds)
		ids[i] = it.id
		indices[i] = it.origIdx
		draws += it.drawCalls
	}
	center := bounds.Center()
	radius := bounds.Max.Sub(bounds.Min).Len() * 0.5
	return HLODCluster{
		Cell:          cell,
		Bounds:        bounds,
		Center:        center,
		Radius:        radius,
		ObjectIDs:     ids,
		ObjectIndices: indices,
		DrawCalls:     draws,
	}
}

func clusterHLODGrid(items []hlodClusterItem, cellSize float32, minObj, minDraws, maxObj int) ([]HLODCluster, error) {
	invCell := 1.0 / float64(cellSize)
	if math.IsNaN(invCell) || math.IsInf(invCell, 0) {
		return nil, fmt.Errorf("%w: cell size %v is too small", ErrInvalidHLOD, cellSize)
	}
	type cellKey [3]int
	groups := make(map[cellKey][]hlodClusterItem)
	keys := make([]cellKey, 0)
	for _, it := range items {
		fx := math.Floor(float64(it.center.X) * invCell)
		fy := math.Floor(float64(it.center.Y) * invCell)
		fz := math.Floor(float64(it.center.Z) * invCell)
		if math.IsNaN(fx) || math.IsInf(fx, 0) || math.Abs(fx) > hlodMaxGridCellCoord ||
			math.IsNaN(fy) || math.IsInf(fy, 0) || math.Abs(fy) > hlodMaxGridCellCoord ||
			math.IsNaN(fz) || math.IsInf(fz, 0) || math.Abs(fz) > hlodMaxGridCellCoord {
			return nil, fmt.Errorf("%w: object %q grid cell coordinate overflows supported range", ErrInvalidHLOD, it.id)
		}
		k := cellKey{int(fx), int(fy), int(fz)}
		if _, exists := groups[k]; !exists {
			keys = append(keys, k)
		}
		groups[k] = append(groups[k], it)
	}

	slices.SortFunc(keys, func(a, b cellKey) int {
		if c := cmp.Compare(a[0], b[0]); c != 0 {
			return c
		}
		if c := cmp.Compare(a[1], b[1]); c != 0 {
			return c
		}
		return cmp.Compare(a[2], b[2])
	})

	var out []HLODCluster
	for _, k := range keys {
		members := groups[k]
		if maxObj > 0 && len(members) > maxObj {
			chunks := splitClusterItemsSpatially(members, maxObj)
			for _, ch := range chunks {
				c := makeHLODCluster(k, ch)
				if len(c.ObjectIDs) >= minObj && c.DrawCalls >= minDraws {
					out = append(out, c)
				}
			}
			continue
		}
		c := makeHLODCluster(k, members)
		if len(c.ObjectIDs) >= minObj && c.DrawCalls >= minDraws {
			out = append(out, c)
		}
	}
	return out, nil
}

func splitClusterItemsSpatially(items []hlodClusterItem, maxObj int) [][]hlodClusterItem {
	if len(items) <= maxObj {
		return [][]hlodClusterItem{items}
	}
	// Sort along longest centroid axis so sub-chunks stay spatially coherent.
	cBounds := math3d.AABBEmpty()
	for _, it := range items {
		cBounds = cBounds.ExpandPoint(it.center)
	}
	ext := cBounds.Max.Sub(cBounds.Min)
	axis := 0
	if ext.Y > ext.X && ext.Y >= ext.Z {
		axis = 1
	} else if ext.Z > ext.X && ext.Z > ext.Y {
		axis = 2
	}
	sorted := slices.Clone(items)
	slices.SortFunc(sorted, func(a, b hlodClusterItem) int {
		var va, vb float32
		switch axis {
		case 0:
			va, vb = a.center.X, b.center.X
		case 1:
			va, vb = a.center.Y, b.center.Y
		default:
			va, vb = a.center.Z, b.center.Z
		}
		if c := cmp.Compare(va, vb); c != 0 {
			return c
		}
		return cmp.Compare(a.id, b.id)
	})

	// Distribute items evenly across chunks so trailing clusters avoid unnecessary singletons.
	numChunks := (len(sorted) + maxObj - 1) / maxObj
	chunks := make([][]hlodClusterItem, 0, numChunks)
	start := 0
	for ci := range numChunks {
		rem := len(sorted) - start
		remChunks := numChunks - ci
		sz := (rem + remChunks - 1) / remChunks
		chunks = append(chunks, sorted[start:start+sz])
		start += sz
	}
	return chunks
}

func clusterHLODHierarchical(items []hlodClusterItem, maxRadius float32, minObj, minDraws, maxObj int) []HLODCluster {
	type node struct {
		items   []hlodClusterItem
		bounds  math3d.AABB
		firstID string
		alive   bool
		// Cached best valid merge partner for O(N^2) agglomerative clustering.
		bestPartner int
		bestRadius  float32
		bestKeyA    string
		bestKeyB    string
	}
	n := len(items)
	nodes := make([]node, n)
	active := make([]int, n)
	for i, it := range items {
		nodes[i] = node{
			items:       []hlodClusterItem{it},
			bounds:      it.bounds,
			firstID:     it.id,
			alive:       true,
			bestPartner: -1,
			bestRadius:  float32(math.Inf(1)),
		}
		active[i] = i
	}

	pairBetter := func(rA float32, kaA, kbA string, hasB bool, rB float32, kaB, kbB string) bool {
		if !hasB || rA < rB-1e-6 {
			return true
		}
		if abs32(rA-rB) <= 1e-6 {
			return kaA < kaB || (kaA == kaB && kbA < kbB)
		}
		return false
	}

	recomputeBest := func(i int) {
		ni := &nodes[i]
		ni.bestPartner = -1
		ni.bestRadius = float32(math.Inf(1))
		ni.bestKeyA = ""
		ni.bestKeyB = ""
		for _, j := range active {
			if j == i {
				continue
			}
			nj := &nodes[j]
			if maxObj > 0 && len(ni.items)+len(nj.items) > maxObj {
				continue
			}
			comb := ni.bounds.Union(nj.bounds)
			r := comb.Max.Sub(comb.Min).Len() * 0.5
			if r > maxRadius {
				continue
			}
			ka, kb := ni.firstID, nj.firstID
			if kb < ka {
				ka, kb = kb, ka
			}
			if pairBetter(r, ka, kb, ni.bestPartner != -1, ni.bestRadius, ni.bestKeyA, ni.bestKeyB) {
				ni.bestPartner = j
				ni.bestRadius = r
				ni.bestKeyA = ka
				ni.bestKeyB = kb
			}
		}
	}

	for _, i := range active {
		recomputeBest(i)
	}

	for len(active) > 1 {
		bestA, bestB := -1, -1
		bestRadius := float32(math.Inf(1))
		bestKeyA, bestKeyB := "", ""

		for _, i := range active {
			ni := &nodes[i]
			if ni.bestPartner == -1 {
				continue
			}
			if pairBetter(ni.bestRadius, ni.bestKeyA, ni.bestKeyB, bestA != -1, bestRadius, bestKeyA, bestKeyB) {
				a, b := i, ni.bestPartner
				if b < a {
					a, b = b, a
				}
				bestA, bestB = a, b
				bestRadius = ni.bestRadius
				bestKeyA = ni.bestKeyA
				bestKeyB = ni.bestKeyB
			}
		}
		if bestA == -1 {
			break
		}

		nodes[bestA].items = append(nodes[bestA].items, nodes[bestB].items...)
		nodes[bestA].bounds = nodes[bestA].bounds.Union(nodes[bestB].bounds)
		if nodes[bestB].firstID < nodes[bestA].firstID {
			nodes[bestA].firstID = nodes[bestB].firstID
		}
		nodes[bestB].alive = false

		// Remove bestB from active list.
		for idx, id := range active {
			if id == bestB {
				active = slices.Delete(active, idx, idx+1)
				break
			}
		}

		// Merging only enlarges bestA's bounds, so only bestA and nodes previously pointing at bestA or bestB need refresh.
		recomputeBest(bestA)
		for _, k := range active {
			if k == bestA {
				continue
			}
			p := nodes[k].bestPartner
			if p == bestA || p == bestB {
				recomputeBest(k)
			}
		}
	}

	var out []HLODCluster
	for _, i := range active {
		c := makeHLODCluster([3]int{}, nodes[i].items)
		if len(c.ObjectIDs) >= minObj && c.DrawCalls >= minDraws {
			out = append(out, c)
		}
	}
	slices.SortFunc(out, func(a, b HLODCluster) int {
		if c := cmp.Compare(a.ObjectIDs[0], b.ObjectIDs[0]); c != 0 {
			return c
		}
		if c := cmp.Compare(a.Center.X, b.Center.X); c != 0 {
			return c
		}
		if c := cmp.Compare(a.Center.Y, b.Center.Y); c != 0 {
			return c
		}
		return cmp.Compare(a.Center.Z, b.Center.Z)
	})
	return out
}

// HLODBakePart describes one source mesh and its PBR material properties for [BakeHLODCluster].
type HLODBakePart struct {
	// ObjectID optionally identifies the source scene object for diagnostics.
	ObjectID string
	// Mesh is the source triangle-list geometry (required).
	Mesh Mesh
	// Transform maps Mesh vertices into world space; a zero matrix defaults to identity.
	Transform math3d.Mat4
	// BaseColor is the linear RGBA base color factor; all-zero defaults to opaque white {1, 1, 1, 1}.
	BaseColor [4]float32
	// AlbedoTexture is an optional sRGB RGBA base color texture sampled with Mesh.UVs.
	AlbedoTexture image.Image
	// NormalTexture is an optional linear tangent-space normal map sampled with Mesh.UVs.
	NormalTexture image.Image
	// NormalScale scales XY of NormalTexture; zero defaults to 1.0.
	NormalScale float32
	// Roughness is the perceptual roughness factor in [0, 1].
	Roughness float32
	// Metallic is the metallic factor in [0, 1].
	Metallic float32
	// MaterialTexture is an optional glTF linear metallic-roughness texture (G = roughness, B = metallic).
	MaterialTexture image.Image
	// RoughnessTexture is an optional separate linear roughness texture (R = roughness) used when MaterialTexture is nil.
	RoughnessTexture image.Image
	// Emissive is the linear RGB emissive factor (each channel >= 0, HDR values > 1 supported).
	Emissive [3]float32
	// EmissiveTexture is an optional sRGB emissive texture multiplied by Emissive.
	EmissiveTexture image.Image
	// OcclusionTexture is an optional linear ambient occlusion texture (R = occlusion).
	OcclusionTexture image.Image
	// OcclusionStrength blends OcclusionTexture in [0, 1]; zero defaults to 1.0 when OcclusionTexture is set.
	OcclusionStrength float32
	// UVTransform optionally scales and offsets Mesh.UVs before sampling source textures; zero defaults to identity.
	UVTransform UVTransform
	// UVRotation optionally rotates Mesh.UVs counter-clockwise in radians (glTF KHR_texture_transform).
	UVRotation float32
	// AlphaMode selects [AlphaOpaque] or [AlphaMask] ([AlphaBlend] is rejected by BakeHLODCluster).
	AlphaMode AlphaMode
	// AlphaCutoff is the discard threshold for [AlphaMask]; zero defaults to 0.5.
	AlphaCutoff float32
	// DoubleSided marks double-sided source geometry so back faces are treated as valid outward samples during projection.
	DoubleSided bool
}

// DefaultHLODBakePart returns an [HLODBakePart] for mesh with opaque white albedo, roughness 0.8, metallic 0, normal scale 1, occlusion strength 1, and identity transform.
func DefaultHLODBakePart(mesh Mesh) HLODBakePart {
	return HLODBakePart{
		Mesh:              mesh,
		Transform:         math3d.Mat4Identity(),
		BaseColor:         [4]float32{1, 1, 1, 1},
		NormalScale:       1,
		Roughness:         0.8,
		Metallic:          0,
		OcclusionStrength: 1,
		AlphaMode:         AlphaOpaque,
		AlphaCutoff:       0.5,
	}
}

// HLODBakeOptions configures [BakeHLODCluster].
type HLODBakeOptions struct {
	// TargetTriangles optionally sets an explicit proxy triangle budget (> 0). When positive, it takes precedence over ReductionRatio.
	TargetTriangles int
	// ReductionRatio sets the target triangle fraction in (0, 1] when TargetTriangles is 0. Zero defaults to [DefaultHLODReductionRatio] (0.25).
	ReductionRatio float32
	// MaxSimplifyError optionally bounds the object-space quadric error during [SimplifyMesh] (0 means no error cap).
	MaxSimplifyError float32
	// AtlasSize is the square power-of-two PBR atlas resolution in [MinHLODAtlasSize, MaxHLODAtlasSize]. Zero defaults to [DefaultHLODAtlasSize] (512).
	AtlasSize int
	// GutterPixels sets chart spacing and morphological dilation width in pixels. Zero defaults to [DefaultHLODGutterPixels] (4); negative disables dilation while keeping 1px chart spacing.
	GutterPixels int
	// ChartAngleDegrees sets the maximum angle in degrees between a UV chart's seed face normal and member triangles in (0, 90]. Zero defaults to [DefaultHLODChartAngleDegrees] (45).
	ChartAngleDegrees float32
	// ProjectionRayDistance optionally sets the maximum cage raycast half-distance in world units (0 auto-derives a bound from the cluster extent).
	ProjectionRayDistance float32
	// SelfOcclusionSamples optionally casts deterministic Fibonacci-hemisphere ambient occlusion rays per texel against the source cluster (0 disables self-AO; capped at [MaxHLODSelfOcclusionSamples]).
	SelfOcclusionSamples int
	// SkipCentering keeps proxy vertices in world space at Position = (0, 0, 0) instead of centering at the cluster AABB center.
	SkipCentering bool
}

// Validate checks every field of o. Errors wrap [ErrInvalidHLOD].
func (o HLODBakeOptions) Validate() error {
	if o.TargetTriangles < 0 {
		return fmt.Errorf("%w: target triangles %d must not be negative", ErrInvalidHLOD, o.TargetTriangles)
	}
	if !finite(o.ReductionRatio) || o.ReductionRatio < 0 || o.ReductionRatio > 1 {
		return fmt.Errorf("%w: reduction ratio %v must be finite in [0, 1]", ErrInvalidHLOD, o.ReductionRatio)
	}
	if !finite(o.MaxSimplifyError) || o.MaxSimplifyError < 0 {
		return fmt.Errorf("%w: max simplify error %v must be finite and non-negative", ErrInvalidHLOD, o.MaxSimplifyError)
	}
	atlas := o.AtlasSize
	if atlas == 0 {
		atlas = DefaultHLODAtlasSize
	}
	if atlas < MinHLODAtlasSize || atlas > MaxHLODAtlasSize || atlas&(atlas-1) != 0 {
		return fmt.Errorf("%w: atlas size %d must be a power of two in [%d, %d]", ErrInvalidHLOD, atlas, MinHLODAtlasSize, MaxHLODAtlasSize)
	}
	if o.GutterPixels > MaxHLODGutterPixels {
		return fmt.Errorf("%w: gutter pixels %d exceeds cap %d", ErrInvalidHLOD, o.GutterPixels, MaxHLODGutterPixels)
	}
	if !finite(o.ChartAngleDegrees) || o.ChartAngleDegrees < 0 || o.ChartAngleDegrees > 90 {
		return fmt.Errorf("%w: chart angle %v must be finite in [0, 90]", ErrInvalidHLOD, o.ChartAngleDegrees)
	}
	if !finite(o.ProjectionRayDistance) || o.ProjectionRayDistance < 0 {
		return fmt.Errorf("%w: projection ray distance %v must be finite and non-negative", ErrInvalidHLOD, o.ProjectionRayDistance)
	}
	if o.SelfOcclusionSamples < 0 || o.SelfOcclusionSamples > MaxHLODSelfOcclusionSamples {
		return fmt.Errorf("%w: self occlusion samples %d out of range [0, %d]", ErrInvalidHLOD, o.SelfOcclusionSamples, MaxHLODSelfOcclusionSamples)
	}
	return nil
}

func (o HLODBakeOptions) normalized() (atlasSize, gutter, dilation int, ratio, chartCos float32) {
	atlasSize = o.AtlasSize
	if atlasSize == 0 {
		atlasSize = DefaultHLODAtlasSize
	}
	if o.GutterPixels < 0 {
		gutter = 1
		dilation = 0
	} else if o.GutterPixels == 0 {
		gutter = DefaultHLODGutterPixels
		dilation = DefaultHLODGutterPixels
	} else {
		gutter = o.GutterPixels
		dilation = o.GutterPixels
	}
	ratio = o.ReductionRatio
	if ratio == 0 {
		ratio = DefaultHLODReductionRatio
	}
	angleDeg := o.ChartAngleDegrees
	if angleDeg == 0 {
		angleDeg = DefaultHLODChartAngleDegrees
	}
	chartCos = float32(math.Cos(float64(angleDeg) * math.Pi / 180.0))
	return atlasSize, gutter, dilation, ratio, chartCos
}

// HLODChart describes one planar-projected, non-overlapping UV chart in an [HLODProxy] atlas.
type HLODChart struct {
	// Triangles holds the 0-based proxy triangle indices belonging to this chart.
	Triangles []int
	// X, Y, W, H are the packed integer pixel rectangle coordinates inside [0, AtlasSize)^2.
	X, Y, W, H int
	// Normal is the area-weighted average cluster-local normal of the chart.
	Normal math3d.Vec3
}

// HLODProxy holds the single-draw decimated proxy mesh, packed PBR texture atlases, and spatial placement metadata produced by [BakeHLODCluster].
type HLODProxy struct {
	// Mesh is the decimated, UV-unwrapped single-primitive proxy mesh in cluster-local space with Normals, UVs, MikkTSpace Tangents, and Indices.
	Mesh Mesh
	// Position is the cluster center in world space; placing the proxy node at Position aligns Mesh with the original cluster.
	Position math3d.Vec3
	// LocalBounds is Mesh.Bounds() in cluster-local space.
	LocalBounds math3d.AABB
	// WorldBounds is the combined world-space AABB of the source cluster.
	WorldBounds math3d.AABB
	// AtlasSize is the width and height in pixels of every baked PBR atlas map.
	AtlasSize int
	// Charts lists every non-overlapping UV chart packed into the atlas.
	Charts []HLODChart

	// Albedo stores baked sRGB RGBA8 base color (with UV gutter dilation).
	Albedo *image.NRGBA
	// Normal stores baked linear RGB8 tangent-space normals in Mesh's MikkTSpace frame (with UV gutter dilation).
	Normal *image.NRGBA
	// MetallicRoughness stores baked linear RGBA8 glTF metallic-roughness channels (G = roughness, B = metallic, with UV gutter dilation).
	MetallicRoughness *image.NRGBA
	// Emissive stores baked sRGB RGBA8 emission normalized by EmissiveStrength, or nil when the cluster has zero emission.
	Emissive *image.NRGBA
	// EmissiveStrength is the HDR emissive multiplier (>= 1 when Emissive != nil, 0 when Emissive == nil).
	EmissiveStrength float32
	// Occlusion stores baked linear RGBA8 ambient occlusion (R = G = B = AO, with UV gutter dilation).
	Occlusion *image.NRGBA

	// SourceTriangles is the merged source triangle count before decimation.
	SourceTriangles int
	// ProxyTriangles is the decimated proxy triangle count.
	ProxyTriangles int
	// SourceParts is the number of source parts merged into this proxy.
	SourceParts int
}

// Validate checks that p holds a valid proxy mesh, finite bounds, and matching atlas dimensions. Errors wrap [ErrInvalidHLOD].
func (p *HLODProxy) Validate() error {
	if p == nil {
		return fmt.Errorf("%w: nil proxy", ErrInvalidHLOD)
	}
	if err := p.Mesh.Validate(); err != nil {
		return fmt.Errorf("%w: invalid proxy mesh: %v", ErrInvalidHLOD, err)
	}
	if len(p.Mesh.Normals) != len(p.Mesh.Positions) {
		return fmt.Errorf("%w: proxy mesh missing normals", ErrInvalidHLOD)
	}
	if len(p.Mesh.UVs) != len(p.Mesh.Positions) {
		return fmt.Errorf("%w: proxy mesh missing UVs", ErrInvalidHLOD)
	}
	if len(p.Mesh.Tangents) != len(p.Mesh.Positions) {
		return fmt.Errorf("%w: proxy mesh missing tangents", ErrInvalidHLOD)
	}
	if !finite3(p.Position) {
		return fmt.Errorf("%w: non-finite proxy position", ErrInvalidHLOD)
	}
	if p.AtlasSize < MinHLODAtlasSize || p.AtlasSize > MaxHLODAtlasSize || p.AtlasSize&(p.AtlasSize-1) != 0 {
		return fmt.Errorf("%w: invalid atlas size %d", ErrInvalidHLOD, p.AtlasSize)
	}
	checkImg := func(name string, img *image.NRGBA, required bool) error {
		if img == nil {
			if required {
				return fmt.Errorf("%w: missing %s atlas", ErrInvalidHLOD, name)
			}
			return nil
		}
		b := img.Bounds()
		if b.Dx() != p.AtlasSize || b.Dy() != p.AtlasSize {
			return fmt.Errorf("%w: %s atlas size %dx%d does not match %dx%d", ErrInvalidHLOD, name, b.Dx(), b.Dy(), p.AtlasSize, p.AtlasSize)
		}
		return nil
	}
	if err := checkImg("albedo", p.Albedo, true); err != nil {
		return err
	}
	if err := checkImg("normal", p.Normal, true); err != nil {
		return err
	}
	if err := checkImg("metallicRoughness", p.MetallicRoughness, true); err != nil {
		return err
	}
	if err := checkImg("occlusion", p.Occlusion, true); err != nil {
		return err
	}
	if err := checkImg("emissive", p.Emissive, false); err != nil {
		return err
	}
	if p.Emissive != nil && (!finite(p.EmissiveStrength) || p.EmissiveStrength <= 0) {
		return fmt.Errorf("%w: emissive strength %v must be finite and positive when emissive atlas is set", ErrInvalidHLOD, p.EmissiveStrength)
	}
	return nil
}

type preparedHLODPart struct {
	baseColor         [4]float32
	albedoTex         *bakeNRGBA
	normalTex         *bakeNRGBA
	normalScale       float32
	roughness         float32
	metallic          float32
	matTex            *bakeNRGBA
	roughTex          *bakeNRGBA
	emissive          [3]float32
	emissiveTex       *bakeNRGBA
	occTex            *bakeNRGBA
	occlusionStrength float32
	uvTransform       gltf.TextureTransform
	hasUVTransform    bool
	alphaMode         AlphaMode
	alphaCutoff       float32
	doubleSided       bool
}

type hlodSrcTri struct {
	p          [3]math3d.Vec3
	n          [3]math3d.Vec3
	uv         [3]math3d.Vec2
	col        [3][4]float32
	faceN      math3d.Vec3
	tangent    math3d.Vec3
	bitangent  math3d.Vec3
	hasTangent bool
	bounds     math3d.AABB
	centroid   math3d.Vec3
	partIdx    int
}

// BakeHLODCluster merges source parts into cluster-local space, decimates the merged geometry to the
// target triangle budget with [SimplifyMesh], unwraps and packs non-overlapping UV charts, and bakes
// deterministic PBR texture atlases (albedo, tangent-space normal, metallic-roughness, occlusion, and
// optional emissive) from the high-detail source meshes via a BVH-accelerated surface baker.
func BakeHLODCluster(parts []HLODBakePart, opts HLODBakeOptions) (*HLODProxy, error) {
	if err := opts.Validate(); err != nil {
		return nil, err
	}
	if len(parts) == 0 {
		return nil, fmt.Errorf("%w: at least one mesh part is required", ErrInvalidHLOD)
	}

	atlasSize, gutter, dilation, ratio, chartCos := opts.normalized()
	prepared := make([]preparedHLODPart, len(parts))
	transforms := make([]math3d.Mat4, len(parts))
	normalMats := make([][9]float64, len(parts))
	mirroredFlags := make([]bool, len(parts))
	worldBounds := math3d.AABBEmpty()

	// Pass 1: validate every part and compute combined world-space bounds.
	for pi := range parts {
		p := &parts[pi]
		if err := p.Mesh.Validate(); err != nil {
			return nil, fmt.Errorf("%w: part %d: %v", ErrInvalidHLOD, pi, err)
		}
		if p.AlphaMode != AlphaOpaque && p.AlphaMode != AlphaMask {
			return nil, fmt.Errorf("%w: part %d unsupported alpha mode %v (only opaque and mask are supported)", ErrInvalidHLOD, pi, p.AlphaMode)
		}
		for ci, c := range p.BaseColor {
			if !finite(c) || c < 0 || c > 1 {
				return nil, fmt.Errorf("%w: part %d BaseColor[%d] = %v out of [0, 1]", ErrInvalidHLOD, pi, ci, c)
			}
		}
		if !finite(p.Roughness) || p.Roughness < 0 || p.Roughness > 1 {
			return nil, fmt.Errorf("%w: part %d Roughness = %v out of [0, 1]", ErrInvalidHLOD, pi, p.Roughness)
		}
		if !finite(p.Metallic) || p.Metallic < 0 || p.Metallic > 1 {
			return nil, fmt.Errorf("%w: part %d Metallic = %v out of [0, 1]", ErrInvalidHLOD, pi, p.Metallic)
		}
		if !finite(p.NormalScale) {
			return nil, fmt.Errorf("%w: part %d NormalScale = %v must be finite", ErrInvalidHLOD, pi, p.NormalScale)
		}
		for ci, c := range p.Emissive {
			if !finite(c) || c < 0 {
				return nil, fmt.Errorf("%w: part %d Emissive[%d] = %v must be finite and >= 0", ErrInvalidHLOD, pi, ci, c)
			}
		}
		if !finite(p.OcclusionStrength) || p.OcclusionStrength < 0 || p.OcclusionStrength > 1 {
			return nil, fmt.Errorf("%w: part %d OcclusionStrength = %v out of [0, 1]", ErrInvalidHLOD, pi, p.OcclusionStrength)
		}
		if !finite(p.AlphaCutoff) || p.AlphaCutoff < 0 || p.AlphaCutoff > 1 {
			return nil, fmt.Errorf("%w: part %d AlphaCutoff = %v out of [0, 1]", ErrInvalidHLOD, pi, p.AlphaCutoff)
		}
		if !finite(p.UVRotation) || !finite(p.UVTransform.Scale[0]) || !finite(p.UVTransform.Scale[1]) || !finite(p.UVTransform.Offset[0]) || !finite(p.UVTransform.Offset[1]) {
			return nil, fmt.Errorf("%w: part %d UV transform contains non-finite value", ErrInvalidHLOD, pi)
		}

		xf := p.Transform
		if xf == (math3d.Mat4{}) {
			xf = math3d.Mat4Identity()
		}
		for _, v := range xf {
			if !finite(v) {
				return nil, fmt.Errorf("%w: part %d transform contains non-finite value", ErrInvalidHLOD, pi)
			}
		}
		transforms[pi] = xf
		normalMats[pi], mirroredFlags[pi] = hlodNormalTransformMat3(xf)

		for vi, pos := range p.Mesh.Positions {
			wp := xf.TransformPoint(pos)
			if !finite3(wp) {
				return nil, fmt.Errorf("%w: part %d position %d overflows float32 after transform", ErrInvalidHLOD, pi, vi)
			}
			worldBounds = worldBounds.ExpandPoint(wp)
		}

		bc := p.BaseColor
		if bc == [4]float32{} {
			bc = [4]float32{1, 1, 1, 1}
		}
		nScale := p.NormalScale
		if nScale == 0 {
			nScale = 1
		}
		occStrength := p.OcclusionStrength
		if occStrength == 0 && p.OcclusionTexture != nil {
			occStrength = 1
		}
		cutoff := p.AlphaCutoff
		if cutoff == 0 && p.AlphaMode == AlphaMask {
			cutoff = 0.5
		}
		uvNorm := p.UVTransform.Normalized()
		uvT := gltf.TextureTransform{
			Offset:   uvNorm.Offset,
			Rotation: p.UVRotation,
			Scale:    uvNorm.Scale,
		}
		prepared[pi] = preparedHLODPart{
			baseColor:         bc,
			albedoTex:         extractBakeNRGBA(p.AlbedoTexture),
			normalTex:         extractBakeNRGBA(p.NormalTexture),
			normalScale:       nScale,
			roughness:         clamp01(p.Roughness),
			metallic:          clamp01(p.Metallic),
			matTex:            extractBakeNRGBA(p.MaterialTexture),
			roughTex:          extractBakeNRGBA(p.RoughnessTexture),
			emissive:          p.Emissive,
			emissiveTex:       extractBakeNRGBA(p.EmissiveTexture),
			occTex:            extractBakeNRGBA(p.OcclusionTexture),
			occlusionStrength: occStrength,
			uvTransform:       uvT,
			hasUVTransform:    !uvT.IsIdentity(),
			alphaMode:         p.AlphaMode,
			alphaCutoff:       cutoff,
			doubleSided:       p.DoubleSided,
		}
	}

	if worldBounds.Empty() {
		return nil, fmt.Errorf("%w: source parts contain no geometry", ErrInvalidHLOD)
	}
	center := math3d.Vec3Zero()
	if !opts.SkipCentering {
		center = worldBounds.Center()
		if !finite3(center) {
			return nil, fmt.Errorf("%w: cluster center is not finite", ErrInvalidHLOD)
		}
	}

	// Pass 2: build cluster-local merged geometry for QEM decimation and high-detail source triangles for BVH baking.
	var mergedPositions []math3d.Vec3
	var mergedNormals []math3d.Vec3
	var mergedIndices []uint32
	var srcTris []hlodSrcTri

	for pi := range parts {
		m := parts[pi].Mesh
		xf := transforms[pi]
		nMat := normalMats[pi]
		mirrored := mirroredFlags[pi]
		pp := &prepared[pi]

		hasNormals := len(m.Normals) == len(m.Positions)
		hasUVs := len(m.UVs) == len(m.Positions)
		hasLinColors := len(m.LinearColors) == len(m.Positions)
		hasColors := len(m.Colors) == len(m.Positions)

		vertColor := func(idx uint32) [4]float32 {
			if hasLinColors {
				c := m.LinearColors[idx]
				return [4]float32{clamp01(c.X), clamp01(c.Y), clamp01(c.Z), clamp01(c.W)}
			}
			if hasColors {
				c := uint32(m.Colors[idx])
				return [4]float32{
					srgbToLinear32(float32((c>>24)&0xff) * (1.0 / 255.0)),
					srgbToLinear32(float32((c>>16)&0xff) * (1.0 / 255.0)),
					srgbToLinear32(float32((c>>8)&0xff) * (1.0 / 255.0)),
					float32(c&0xff) * (1.0 / 255.0),
				}
			}
			return [4]float32{1, 1, 1, 1}
		}

		// Transform this part's vertices into cluster-local space.
		localPos := make([]math3d.Vec3, len(m.Positions))
		for vi, pos := range m.Positions {
			localPos[vi] = xf.TransformPoint(pos).Sub(center)
		}

		var localNorm []math3d.Vec3
		if hasNormals {
			localNorm = make([]math3d.Vec3, len(m.Positions))
			for vi, n := range m.Normals {
				localNorm[vi] = hlodTransformNormal3(nMat, n)
			}
		}

		triCount := len(m.Positions) / 3
		if len(m.Indices) > 0 {
			triCount = len(m.Indices) / 3
		}

		// Map original part vertex indices to merged vertex indices when normals are present,
		// preserving shared vertices for QEM simplification; flat-shaded parts emit per-triangle vertices.
		var remap []uint32
		if hasNormals {
			remap = make([]uint32, len(m.Positions))
			for i := range remap {
				remap[i] = math.MaxUint32
			}
		}

		for ti := range triCount {
			var i0, i1, i2 uint32
			if len(m.Indices) > 0 {
				i0, i1, i2 = m.Indices[ti*3], m.Indices[ti*3+1], m.Indices[ti*3+2]
			} else {
				i0, i1, i2 = uint32(ti*3), uint32(ti*3+1), uint32(ti*3+2)
			}
			// Flip triangle winding for mirrored (det < 0) transforms so outward faces remain CCW.
			if mirrored {
				i1, i2 = i2, i1
			}
			p0, p1, p2 := localPos[i0], localPos[i1], localPos[i2]
			faceN, okFace := hlodFaceNormal(p0, p1, p2)
			if !okFace {
				continue
			}

			var n0, n1, n2 math3d.Vec3
			if hasNormals {
				n0, n1, n2 = localNorm[i0], localNorm[i1], localNorm[i2]
				for _, orig := range [3]uint32{i0, i1, i2} {
					mv := remap[orig]
					if mv == math.MaxUint32 {
						mv = uint32(len(mergedPositions))
						remap[orig] = mv
						mergedPositions = append(mergedPositions, localPos[orig])
						mergedNormals = append(mergedNormals, localNorm[orig])
					}
					mergedIndices = append(mergedIndices, mv)
				}
			} else {
				n0, n1, n2 = faceN, faceN, faceN
				base := uint32(len(mergedPositions))
				mergedPositions = append(mergedPositions, p0, p1, p2)
				mergedNormals = append(mergedNormals, faceN, faceN, faceN)
				mergedIndices = append(mergedIndices, base, base+1, base+2)
			}

			var uv0, uv1, uv2 math3d.Vec2
			if hasUVs {
				uv0, uv1, uv2 = m.UVs[i0], m.UVs[i1], m.UVs[i2]
			}
			triBounds := math3d.AABBEmpty().ExpandPoint(p0).ExpandPoint(p1).ExpandPoint(p2)
			st := hlodSrcTri{
				p:        [3]math3d.Vec3{p0, p1, p2},
				n:        [3]math3d.Vec3{n0, n1, n2},
				uv:       [3]math3d.Vec2{uv0, uv1, uv2},
				col:      [3][4]float32{vertColor(i0), vertColor(i1), vertColor(i2)},
				faceN:    faceN,
				bounds:   triBounds,
				centroid: p0.Add(p1).Add(p2).Scale(1.0 / 3.0),
				partIdx:  pi,
			}
			if pp.normalTex != nil && hasUVs {
				tu0, tv0 := uv0.X, uv0.Y
				tu1, tv1 := uv1.X, uv1.Y
				tu2, tv2 := uv2.X, uv2.Y
				if pp.hasUVTransform {
					tu0, tv0 = pp.uvTransform.ApplyUV(tu0, tv0)
					tu1, tv1 = pp.uvTransform.ApplyUV(tu1, tv1)
					tu2, tv2 = pp.uvTransform.ApplyUV(tu2, tv2)
				}
				dp1x, dp1y, dp1z := float64(p1.X)-float64(p0.X), float64(p1.Y)-float64(p0.Y), float64(p1.Z)-float64(p0.Z)
				dp2x, dp2y, dp2z := float64(p2.X)-float64(p0.X), float64(p2.Y)-float64(p0.Y), float64(p2.Z)-float64(p0.Z)
				du1 := float64(tu1) - float64(tu0)
				dv1 := float64(tv1) - float64(tv0)
				du2 := float64(tu2) - float64(tu0)
				dv2 := float64(tv2) - float64(tv0)
				det := du1*dv2 - du2*dv1
				if math.Abs(det) > 1e-12 {
					invDet := 1.0 / det
					tx := (dp1x*dv2 - dp2x*dv1) * invDet
					ty := (dp1y*dv2 - dp2y*dv1) * invDet
					tz := (dp1z*dv2 - dp2z*dv1) * invDet
					// Negate dP/dv so +Y normal map green aligns with -V (up the image), matching glTF 2.0.
					bx := (dp1x*du2 - dp2x*du1) * invDet
					by := (dp1y*du2 - dp2y*du1) * invDet
					bz := (dp1z*du2 - dp2z*du1) * invDet
					if tu, okT := hlodUnitVec64(tx, ty, tz); okT {
						if bu, okB := hlodUnitVec64(bx, by, bz); okB {
							st.tangent = tu
							st.bitangent = bu
							st.hasTangent = true
						}
					}
				}
			}
			srcTris = append(srcTris, st)
		}
	}

	sourceTriCount := len(srcTris)
	if sourceTriCount == 0 || len(mergedIndices) == 0 {
		return nil, fmt.Errorf("%w: source parts contain only degenerate triangles", ErrInvalidHLOD)
	}

	mergedMesh := Mesh{
		Positions: mergedPositions,
		Normals:   mergedNormals,
		Indices:   mergedIndices,
	}

	// Pass 3: QEM decimation via SimplifyMesh.
	targetTris := opts.TargetTriangles
	if targetTris == 0 {
		targetTris = max(1, int(math.Round(float64(sourceTriCount)*float64(ratio))))
	}
	proxyMesh := mergedMesh
	if targetTris < sourceTriCount {
		var err error
		proxyMesh, err = SimplifyMesh(mergedMesh, SimplifyOptions{
			TargetTriangles: targetTris,
			MaxError:        opts.MaxSimplifyError,
		})
		if err != nil {
			return nil, fmt.Errorf("%w: simplify merged mesh: %v", ErrInvalidHLOD, err)
		}
	}
	if len(proxyMesh.Normals) != len(proxyMesh.Positions) {
		if err := proxyMesh.GenerateNormals(true, 0); err != nil {
			return nil, fmt.Errorf("%w: generate proxy normals: %v", ErrInvalidHLOD, err)
		}
	}

	// Pass 4: deterministic planar UV unwrap, skyline packing, chart seam splitting, and MikkTSpace tangents.
	proxyMesh, charts, err := hlodUnwrapAndPack(proxyMesh, atlasSize, gutter, chartCos)
	if err != nil {
		return nil, fmt.Errorf("%w: unwrap proxy UVs: %v", ErrInvalidHLOD, err)
	}
	if err := proxyMesh.GenerateMikkTSpaceTangents(); err != nil {
		return nil, fmt.Errorf("%w: generate proxy tangents: %v", ErrInvalidHLOD, err)
	}

	// Pass 5: BVH-accelerated pure-Go PBR atlas re-baking.
	bvh := buildHLODBVH(srcTris)
	localBounds := proxyMesh.Bounds()
	clusterRadius := localBounds.Max.Sub(localBounds.Min).Len() * 0.5
	cageHalfDist := opts.ProjectionRayDistance
	if cageHalfDist == 0 {
		cageHalfDist = max(clusterRadius*0.15, 0.25)
		if opts.MaxSimplifyError > 0 {
			cageHalfDist = max(cageHalfDist, opts.MaxSimplifyError*4)
		}
	}

	albedoImg, normalImg, mrImg, occImg, emissiveImg, emissiveStrength := bakeHLODAtlases(
		proxyMesh,
		srcTris,
		prepared,
		bvh,
		atlasSize,
		dilation,
		cageHalfDist,
		opts.SelfOcclusionSamples,
	)

	proxyTriCount := len(proxyMesh.Positions) / 3
	if len(proxyMesh.Indices) > 0 {
		proxyTriCount = len(proxyMesh.Indices) / 3
	}

	proxy := &HLODProxy{
		Mesh:              proxyMesh,
		Position:          center,
		LocalBounds:       localBounds,
		WorldBounds:       worldBounds,
		AtlasSize:         atlasSize,
		Charts:            charts,
		Albedo:            albedoImg,
		Normal:            normalImg,
		MetallicRoughness: mrImg,
		Emissive:          emissiveImg,
		EmissiveStrength:  emissiveStrength,
		Occlusion:         occImg,
		SourceTriangles:   sourceTriCount,
		ProxyTriangles:    proxyTriCount,
		SourceParts:       len(parts),
	}
	if err := proxy.Validate(); err != nil {
		return nil, err
	}
	return proxy, nil
}

// ============================================================================
// Scale-Invariant Float64 Normal & Geometry Helpers
// ============================================================================

// hlodNormalTransformMat3 computes the float64 cofactor matrix of m's upper-left 3x3
// normalized by its largest magnitude entry (negated when det < 0) so extreme scales
// (e.g. 0.001 or 1e10) never underflow or overflow normal normalization.
func hlodNormalTransformMat3(m math3d.Mat4) (nm [9]float64, mirrored bool) {
	m00, m10, m20 := float64(m[0]), float64(m[1]), float64(m[2])
	m01, m11, m21 := float64(m[4]), float64(m[5]), float64(m[6])
	m02, m12, m22 := float64(m[8]), float64(m[9]), float64(m[10])

	c := [9]float64{
		m11*m22 - m12*m21,
		-(m01*m22 - m02*m21),
		m01*m12 - m02*m11,
		-(m10*m22 - m12*m20),
		m00*m22 - m02*m20,
		-(m00*m12 - m02*m10),
		m10*m21 - m11*m20,
		-(m00*m21 - m01*m20),
		m00*m11 - m01*m10,
	}
	det := m00*c[0] + m10*c[1] + m20*c[2]
	if det < 0 {
		mirrored = true
		for i := range c {
			c[i] = -c[i]
		}
	}
	maxAbs := 0.0
	for _, v := range c {
		if a := math.Abs(v); a > maxAbs {
			maxAbs = a
		}
	}
	if maxAbs > 0 && !math.IsInf(maxAbs, 0) && !math.IsNaN(maxAbs) {
		inv := 1.0 / maxAbs
		for i := range c {
			c[i] *= inv
		}
	}
	return c, mirrored
}

func hlodTransformNormal3(nm [9]float64, n math3d.Vec3) math3d.Vec3 {
	nx, ny, nz := float64(n.X), float64(n.Y), float64(n.Z)
	vx := nm[0]*nx + nm[3]*ny + nm[6]*nz
	vy := nm[1]*nx + nm[4]*ny + nm[7]*nz
	vz := nm[2]*nx + nm[5]*ny + nm[8]*nz
	if u, ok := hlodUnitVec64(vx, vy, vz); ok {
		return u
	}
	return math3d.Vec3Up()
}

func hlodUnitVec64(x, y, z float64) (math3d.Vec3, bool) {
	maxAbs := max(math.Abs(x), max(math.Abs(y), math.Abs(z)))
	if maxAbs == 0 || math.IsNaN(maxAbs) || math.IsInf(maxAbs, 0) {
		return math3d.Vec3{}, false
	}
	sx, sy, sz := x/maxAbs, y/maxAbs, z/maxAbs
	l := math.Sqrt(sx*sx + sy*sy + sz*sz)
	if l == 0 || math.IsNaN(l) || math.IsInf(l, 0) {
		return math3d.Vec3{}, false
	}
	return math3d.Vec3{
		X: float32(sx / l),
		Y: float32(sy / l),
		Z: float32(sz / l),
	}, true
}

func hlodFaceNormal(p0, p1, p2 math3d.Vec3) (math3d.Vec3, bool) {
	e1x, e1y, e1z := float64(p1.X)-float64(p0.X), float64(p1.Y)-float64(p0.Y), float64(p1.Z)-float64(p0.Z)
	e2x, e2y, e2z := float64(p2.X)-float64(p0.X), float64(p2.Y)-float64(p0.Y), float64(p2.Z)-float64(p0.Z)
	cx := e1y*e2z - e1z*e2y
	cy := e1z*e2x - e1x*e2z
	cz := e1x*e2y - e1y*e2x
	lenSq := cx*cx + cy*cy + cz*cz
	if lenSq <= 1e-24 || math.IsNaN(lenSq) || math.IsInf(lenSq, 0) {
		return math3d.Vec3{}, false
	}
	return hlodUnitVec64(cx, cy, cz)
}

// ============================================================================
// Deterministic Planar UV Chart Unwrapping & Skyline Packing
// ============================================================================

type hlodPosKey struct {
	x, y, z int64
}

func hlodQuantizePosScaled(p, origin math3d.Vec3, invDiag float64) hlodPosKey {
	const scale = 1e6
	clampCoord := func(v float64) int64 {
		if math.IsNaN(v) || math.IsInf(v, 0) {
			return 0
		}
		if v > 1e12 {
			v = 1e12
		} else if v < -1e12 {
			v = -1e12
		}
		return int64(math.Round(v))
	}
	return hlodPosKey{
		x: clampCoord((float64(p.X) - float64(origin.X)) * invDiag * scale),
		y: clampCoord((float64(p.Y) - float64(origin.Y)) * invDiag * scale),
		z: clampCoord((float64(p.Z) - float64(origin.Z)) * invDiag * scale),
	}
}

type hlodEdgeKey struct {
	a, b hlodPosKey
}

func hlodLessPosKey(a, b hlodPosKey) bool {
	if a.x != b.x {
		return a.x < b.x
	}
	if a.y != b.y {
		return a.y < b.y
	}
	return a.z < b.z
}

func makeHLODEdgeKey(a, b hlodPosKey) hlodEdgeKey {
	if hlodLessPosKey(b, a) {
		a, b = b, a
	}
	return hlodEdgeKey{a: a, b: b}
}

type hlodUVTri2D struct {
	a, b, c    math3d.Vec2
	minX, minY float32
	maxX, maxY float32
}

func makeHLODUVTri2D(a, b, c math3d.Vec2) hlodUVTri2D {
	return hlodUVTri2D{
		a:    a,
		b:    b,
		c:    c,
		minX: min(a.X, min(b.X, c.X)),
		minY: min(a.Y, min(b.Y, c.Y)),
		maxX: max(a.X, max(b.X, c.X)),
		maxY: max(a.Y, max(b.Y, c.Y)),
	}
}

func hlodSignedArea2D(a, b, c math3d.Vec2) float32 {
	return (b.X-a.X)*(c.Y-a.Y) - (b.Y-a.Y)*(c.X-a.X)
}

func hlodTrianglesOverlap2D(t1, t2 hlodUVTri2D) bool {
	const eps float32 = 1e-5
	if t1.maxX <= t2.minX+eps || t2.maxX <= t1.minX+eps || t1.maxY <= t2.minY+eps || t2.maxY <= t1.minY+eps {
		return false
	}
	p1 := [3]math3d.Vec2{t1.a, t1.b, t1.c}
	p2 := [3]math3d.Vec2{t2.a, t2.b, t2.c}
	separated := func(polyA, polyB [3]math3d.Vec2) bool {
		for i := range 3 {
			e := polyA[(i+1)%3].Sub(polyA[i])
			axis := math3d.Vec2{X: -e.Y, Y: e.X}
			alen := float32(math.Hypot(float64(axis.X), float64(axis.Y)))
			if alen < 1e-8 {
				continue
			}
			axis = math3d.Vec2{X: axis.X / alen, Y: axis.Y / alen}
			minA, maxA := float32(math.Inf(1)), float32(math.Inf(-1))
			minB, maxB := float32(math.Inf(1)), float32(math.Inf(-1))
			for k := range 3 {
				da := polyA[k].X*axis.X + polyA[k].Y*axis.Y
				if da < minA {
					minA = da
				}
				if da > maxA {
					maxA = da
				}
				db := polyB[k].X*axis.X + polyB[k].Y*axis.Y
				if db < minB {
					minB = db
				}
				if db > maxB {
					maxB = db
				}
			}
			if maxA <= minB+eps || maxB <= minA+eps {
				return true
			}
		}
		return false
	}
	return !separated(p1, p2) && !separated(p2, p1)
}

func hlodOrthonormalBasis(n math3d.Vec3) (t, b math3d.Vec3) {
	ref := math3d.Vec3Up()
	if abs32(n.Y) > 0.9 {
		ref = math3d.Vec3Right()
	}
	t, ok := unitVec(ref.Cross(n))
	if !ok {
		t = anyPerpendicular(n)
	}
	b, ok = unitVec(n.Cross(t))
	if !ok {
		b = math3d.Vec3UnitZ()
	}
	return t, b
}

type hlodRawChart struct {
	tris       []int
	normal     math3d.Vec3
	origin     math3d.Vec3
	tAxis      math3d.Vec3
	bAxis      math3d.Vec3
	minU, minV float32
	maxU, maxV float32
}

type hlodPackItem struct {
	id int
	w  int
	h  int
}

type hlodPackRect struct {
	x, y, w, h int
}

type hlodSkylineNode struct {
	x, y, w int
}

func hlodUnwrapAndPack(m Mesh, atlasSize, gutter int, chartCos float32) (Mesh, []HLODChart, error) {
	triCount := len(m.Positions) / 3
	if len(m.Indices) > 0 {
		triCount = len(m.Indices) / 3
	}
	if triCount == 0 {
		return Mesh{}, nil, errors.New("empty mesh")
	}

	triIdx := func(t, corner int) uint32 {
		if len(m.Indices) > 0 {
			return m.Indices[t*3+corner]
		}
		return uint32(t*3 + corner)
	}

	bounds := m.Bounds()
	origin := bounds.Min
	diag := float64(bounds.Max.Sub(bounds.Min).Len())
	if diag < 1e-6 || math.IsNaN(diag) || math.IsInf(diag, 0) {
		diag = 1
	}
	invDiag := 1.0 / diag
	invDiag32 := float32(invDiag)

	quantPos := make([]hlodPosKey, len(m.Positions))
	for i, p := range m.Positions {
		quantPos[i] = hlodQuantizePosScaled(p, origin, invDiag)
	}

	faceNormals := make([]math3d.Vec3, triCount)
	faceAreas := make([]float32, triCount)
	edgeMap := make(map[hlodEdgeKey][]int, triCount*2)

	for t := range triCount {
		i0, i1, i2 := triIdx(t, 0), triIdx(t, 1), triIdx(t, 2)
		p0, p1, p2 := m.Positions[i0], m.Positions[i1], m.Positions[i2]
		e1x, e1y, e1z := float64(p1.X)-float64(p0.X), float64(p1.Y)-float64(p0.Y), float64(p1.Z)-float64(p0.Z)
		e2x, e2y, e2z := float64(p2.X)-float64(p0.X), float64(p2.Y)-float64(p0.Y), float64(p2.Z)-float64(p0.Z)
		cx := e1y*e2z - e1z*e2y
		cy := e1z*e2x - e1x*e2z
		cz := e1x*e2y - e1y*e2x
		area2 := math.Sqrt(cx*cx + cy*cy + cz*cz)
		faceAreas[t] = float32(0.5 * area2 * invDiag * invDiag)
		if fn, ok := hlodUnitVec64(cx, cy, cz); ok {
			faceNormals[t] = fn
		} else {
			faceNormals[t] = math3d.Vec3Up()
		}
		q0, q1, q2 := quantPos[i0], quantPos[i1], quantPos[i2]
		e0 := makeHLODEdgeKey(q0, q1)
		e1 := makeHLODEdgeKey(q1, q2)
		e2 := makeHLODEdgeKey(q2, q0)
		edgeMap[e0] = append(edgeMap[e0], t)
		edgeMap[e1] = append(edgeMap[e1], t)
		edgeMap[e2] = append(edgeMap[e2], t)
	}

	adj := make([][]int, triCount)
	for t := range triCount {
		i0, i1, i2 := triIdx(t, 0), triIdx(t, 1), triIdx(t, 2)
		q0, q1, q2 := quantPos[i0], quantPos[i1], quantPos[i2]
		edges := [3]hlodEdgeKey{makeHLODEdgeKey(q0, q1), makeHLODEdgeKey(q1, q2), makeHLODEdgeKey(q2, q0)}
		var nbrs []int
		for _, ek := range edges {
			for _, other := range edgeMap[ek] {
				if other != t && !slices.Contains(nbrs, other) {
					nbrs = append(nbrs, other)
				}
			}
		}
		slices.Sort(nbrs)
		adj[t] = nbrs
	}

	// Deterministic seed order: largest area first, breaking ties by triangle index.
	seedOrder := make([]int, triCount)
	for i := range seedOrder {
		seedOrder[i] = i
	}
	slices.SortFunc(seedOrder, func(a, b int) int {
		if c := cmp.Compare(faceAreas[b], faceAreas[a]); c != 0 {
			return c
		}
		return cmp.Compare(a, b)
	})

	visited := make([]bool, triCount)
	var rawCharts []hlodRawChart
	queue := make([]int, 0, 64)
	placedUVs := make([]hlodUVTri2D, 0, 64)

	for _, seed := range seedOrder {
		if visited[seed] {
			continue
		}
		seedN := faceNormals[seed]
		seedOrigin := m.Positions[triIdx(seed, 0)]
		tAxis, bAxis := hlodOrthonormalBasis(seedN)
		projTri := func(t int) (hlodUVTri2D, float32) {
			p0 := m.Positions[triIdx(t, 0)].Sub(seedOrigin).Scale(invDiag32)
			p1 := m.Positions[triIdx(t, 1)].Sub(seedOrigin).Scale(invDiag32)
			p2 := m.Positions[triIdx(t, 2)].Sub(seedOrigin).Scale(invDiag32)
			a := math3d.Vec2{X: p0.Dot(tAxis), Y: p0.Dot(bAxis)}
			b := math3d.Vec2{X: p1.Dot(tAxis), Y: p1.Dot(bAxis)}
			c := math3d.Vec2{X: p2.Dot(tAxis), Y: p2.Dot(bAxis)}
			return makeHLODUVTri2D(a, b, c), hlodSignedArea2D(a, b, c)
		}

		visited[seed] = true
		seedUV, seedArea2D := projTri(seed)
		if seedArea2D < 0 {
			bAxis = bAxis.Neg()
			seedUV, _ = projTri(seed)
		}
		placedUVs = append(placedUVs[:0], seedUV)
		chartTris := []int{seed}
		nSum := seedN.Scale(max(faceAreas[seed], 1e-8))

		queue = append(queue[:0], seed)
		for head := 0; head < len(queue); head++ {
			cur := queue[head]
			for _, nb := range adj[cur] {
				if visited[nb] {
					continue
				}
				if faceNormals[nb].Dot(seedN) < chartCos {
					continue
				}
				uvTri, area2 := projTri(nb)
				if area2 <= 1e-9 {
					continue
				}
				overlaps := false
				for _, prev := range placedUVs {
					if hlodTrianglesOverlap2D(uvTri, prev) {
						overlaps = true
						break
					}
				}
				if overlaps {
					continue
				}
				visited[nb] = true
				chartTris = append(chartTris, nb)
				placedUVs = append(placedUVs, uvTri)
				nSum = nSum.Add(faceNormals[nb].Scale(max(faceAreas[nb], 1e-8)))
				queue = append(queue, nb)
			}
		}

		slices.Sort(chartTris)
		minU, minV := float32(math.Inf(1)), float32(math.Inf(1))
		maxU, maxV := float32(math.Inf(-1)), float32(math.Inf(-1))
		for _, ut := range placedUVs {
			minU = min(minU, ut.minX)
			minV = min(minV, ut.minY)
			maxU = max(maxU, ut.maxX)
			maxV = max(maxV, ut.maxY)
		}
		avgN := seedN
		if nu, ok := unitVec(nSum); ok {
			avgN = nu
		}
		rawCharts = append(rawCharts, hlodRawChart{
			tris:   chartTris,
			normal: avgN,
			origin: seedOrigin,
			tAxis:  tAxis,
			bAxis:  bAxis,
			minU:   minU,
			minV:   minV,
			maxU:   maxU,
			maxV:   maxV,
		})
	}

	// Pack charts into the square atlasSize x atlasSize texture maximizing uniform world-space texel density.
	rects, err := hlodPackChartsIntoAtlas(rawCharts, atlasSize, gutter)
	if err != nil {
		return Mesh{}, nil, err
	}

	// Build a clean indexed proxy mesh splitting vertices only across chart seams (vertices shared inside a chart stay shared).
	outPos := make([]math3d.Vec3, 0, len(m.Positions))
	outNorm := make([]math3d.Vec3, 0, len(m.Positions))
	outUV := make([]math3d.Vec2, 0, len(m.Positions))
	outIndices := make([]uint32, triCount*3)
	outCharts := make([]HLODChart, len(rawCharts))

	invAtlas := 1.0 / float32(atlasSize)
	chartVertMap := make(map[uint32]uint32, 64)

	for ci, c := range rawCharts {
		rc := rects[ci]
		outCharts[ci] = HLODChart{
			Triangles: c.tris,
			X:         rc.x,
			Y:         rc.y,
			W:         rc.w,
			H:         rc.h,
			Normal:    c.normal,
		}

		spanU := max(c.maxU-c.minU, 1e-6)
		spanV := max(c.maxV-c.minV, 1e-6)
		insetX := float32(0.5)
		insetY := float32(0.5)
		usableW := float32(rc.w) - 1.0
		usableH := float32(rc.h) - 1.0
		if usableW <= 0 {
			insetX = 0.5
			usableW = 0
		}
		if usableH <= 0 {
			insetY = 0.5
			usableH = 0
		}

		clear(chartVertMap)
		for _, t := range c.tris {
			for k := range 3 {
				origVI := triIdx(t, k)
				newVI, exists := chartVertMap[origVI]
				if !exists {
					wp := m.Positions[origVI]
					rel := wp.Sub(c.origin).Scale(invDiag32)
					lu := clamp01((rel.Dot(c.tAxis) - c.minU) / spanU)
					lv := clamp01((rel.Dot(c.bAxis) - c.minV) / spanV)
					px := float32(rc.x) + insetX + lu*usableW
					py := float32(rc.y) + insetY + lv*usableH
					newVI = uint32(len(outPos))
					chartVertMap[origVI] = newVI
					outPos = append(outPos, wp)
					outNorm = append(outNorm, m.Normals[origVI])
					outUV = append(outUV, math3d.Vec2{X: px * invAtlas, Y: py * invAtlas})
				}
				outIndices[t*3+k] = newVI
			}
		}
	}

	return Mesh{
		Positions: outPos,
		Normals:   outNorm,
		UVs:       outUV,
		Indices:   outIndices,
	}, outCharts, nil
}

func hlodPackChartsIntoAtlas(charts []hlodRawChart, atlasSize, gutter int) ([]hlodPackRect, error) {
	n := len(charts)
	chartW := make([]float32, n)
	chartH := make([]float32, n)
	var totalArea float64
	var maxSpan float32
	for i, c := range charts {
		w := max(c.maxU-c.minU, 1e-4)
		h := max(c.maxV-c.minV, 1e-4)
		chartW[i] = w
		chartH[i] = h
		totalArea += float64(w) * float64(h)
		maxSpan = max(maxSpan, max(w, h))
	}
	if totalArea <= 0 {
		totalArea = 1e-6
	}

	tryScale := func(scale float32, pad, minTex int) ([]hlodPackRect, bool) {
		usable := atlasSize - 2*pad
		if usable <= 0 {
			return nil, false
		}
		items := make([]hlodPackItem, n)
		for i := range n {
			pw := max(minTex, int(math.Ceil(float64(chartW[i]*scale))))
			ph := max(minTex, int(math.Ceil(float64(chartH[i]*scale))))
			if pw > usable || ph > usable {
				return nil, false
			}
			items[i] = hlodPackItem{id: i, w: pw, h: ph}
		}
		return hlodTrySkyline(items, pad, atlasSize)
	}

	// Upper bound on scale: either largest single chart fills atlas or total chart area fills atlas.
	hiFromArea := float32(float64(atlasSize) / math.Sqrt(totalArea))
	hiFromSpan := float32(atlasSize) / max(maxSpan, 1e-4)
	hiScale := min(hiFromArea*1.5, hiFromSpan)
	if !finite(hiScale) || hiScale <= 0 {
		hiScale = float32(atlasSize)
	}

	// Try requested gutter first; gracefully reduce gutter/minTex only when chart count exceeds capacity.
	gutterPlan := []struct{ pad, minTex int }{
		{gutter, 2},
		{max(1, gutter/2), 2},
		{1, 2},
		{1, 1},
		{0, 1},
	}
	for _, cfg := range gutterPlan {
		if cfg.pad > gutter {
			continue
		}
		lo, hi := float32(0), hiScale
		var best []hlodPackRect
		for range 20 {
			mid := 0.5 * (lo + hi)
			if r, ok := tryScale(mid, cfg.pad, cfg.minTex); ok {
				best = r
				lo = mid
			} else {
				hi = mid
			}
		}
		if best != nil {
			return best, nil
		}
		// Check minimum-size pack at this padding level.
		if r, ok := tryScale(0, cfg.pad, cfg.minTex); ok {
			return r, nil
		}
	}
	return nil, fmt.Errorf("cannot pack %d UV charts into %dx%d atlas", n, atlasSize, atlasSize)
}

func hlodTrySkyline(items []hlodPackItem, padding, binSize int) ([]hlodPackRect, bool) {
	sorted := slices.Clone(items)
	slices.SortFunc(sorted, func(a, b hlodPackItem) int {
		if c := cmp.Compare(max(b.h, b.w), max(a.h, a.w)); c != 0 {
			return c
		}
		if c := cmp.Compare(b.w*b.h, a.w*a.h); c != 0 {
			return c
		}
		return cmp.Compare(a.id, b.id)
	})

	usableW := binSize - 2*padding
	usableH := binSize - 2*padding
	if usableW <= 0 || usableH <= 0 {
		return nil, false
	}
	skyline := []hlodSkylineNode{{x: 0, y: 0, w: usableW}}
	rects := make([]hlodPackRect, len(items))

	for _, it := range sorted {
		reqW := it.w + padding
		reqH := it.h + padding
		bestY := math.MaxInt
		bestX := math.MaxInt
		bestIdx := -1

		for i := range skyline {
			// Check if placing it at skyline[i].x fits horizontally within usableW.
			x := skyline[i].x
			if x+it.w > usableW {
				break
			}
			// Compute max y across the skyline segments overlapped by [x, min(x+reqW, usableW)).
			spanEnd := min(x+reqW, usableW)
			y := 0
			for j := i; j < len(skyline) && skyline[j].x < spanEnd; j++ {
				if skyline[j].y > y {
					y = skyline[j].y
				}
			}
			if y+it.h > usableH {
				continue
			}
			if y < bestY || (y == bestY && x < bestX) {
				bestY = y
				bestX = x
				bestIdx = i
			}
		}
		if bestIdx == -1 {
			return nil, false
		}

		rects[it.id] = hlodPackRect{
			x: padding + bestX,
			y: padding + bestY,
			w: it.w,
			h: it.h,
		}

		// Update skyline over [bestX, min(bestX+reqW, usableW)) to height min(bestY+reqH, usableH).
		newX := bestX
		newEnd := min(bestX+reqW, usableW)
		newY := min(bestY+reqH, usableH)

		var next []hlodSkylineNode
		next = append(next, skyline[:bestIdx]...)
		next = append(next, hlodSkylineNode{x: newX, y: newY, w: newEnd - newX})
		for j := bestIdx; j < len(skyline); j++ {
			seg := skyline[j]
			segEnd := seg.x + seg.w
			if segEnd <= newEnd {
				continue
			}
			if seg.x < newEnd {
				next = append(next, hlodSkylineNode{x: newEnd, y: seg.y, w: segEnd - newEnd})
			} else {
				next = append(next, seg)
			}
		}
		// Merge adjacent skyline nodes with equal Y.
		merged := next[:0]
		for _, nd := range next {
			if nd.w <= 0 {
				continue
			}
			if len(merged) > 0 && merged[len(merged)-1].y == nd.y {
				merged[len(merged)-1].w += nd.w
			} else {
				merged = append(merged, nd)
			}
		}
		skyline = merged
	}
	return rects, true
}

// ============================================================================
// Deterministic Binary AABB BVH for Source Surface Projection & Self-AO
// ============================================================================

type hlodBVHNode struct {
	bounds math3d.AABB
	left   int32 // >= 0: left child index; < 0: leaf
	right  int32 // >= 0: right child index; for leaf: start offset into triOrder
	count  int32 // > 0 for leaf
}

type hlodBVH struct {
	nodes    []hlodBVHNode
	triOrder []int
	tris     []hlodSrcTri
}

func buildHLODBVH(tris []hlodSrcTri) *hlodBVH {
	n := len(tris)
	order := make([]int, n)
	for i := range order {
		order[i] = i
	}
	bvh := &hlodBVH{
		nodes:    make([]hlodBVHNode, 0, max(1, 2*n/4)),
		triOrder: order,
		tris:     tris,
	}
	if n > 0 {
		bvh.buildNode(0, n)
	}
	return bvh
}

func (b *hlodBVH) buildNode(start, end int) int32 {
	nodeIdx := int32(len(b.nodes))
	b.nodes = append(b.nodes, hlodBVHNode{})

	bounds := math3d.AABBEmpty()
	cBounds := math3d.AABBEmpty()
	for i := start; i < end; i++ {
		t := &b.tris[b.triOrder[i]]
		bounds = bounds.Union(t.bounds)
		cBounds = cBounds.ExpandPoint(t.centroid)
	}
	count := end - start
	const leafMax = 4
	if count <= leafMax {
		b.nodes[nodeIdx] = hlodBVHNode{
			bounds: bounds,
			left:   -1,
			right:  int32(start),
			count:  int32(count),
		}
		return nodeIdx
	}

	ext := cBounds.Max.Sub(cBounds.Min)
	axis := 0
	if ext.Y > ext.X && ext.Y >= ext.Z {
		axis = 1
	} else if ext.Z > ext.X && ext.Z > ext.Y {
		axis = 2
	}

	slice := b.triOrder[start:end]
	slices.SortFunc(slice, func(ai, bi int) int {
		a := b.tris[ai].centroid
		bC := b.tris[bi].centroid
		var va, vb float32
		switch axis {
		case 0:
			va, vb = a.X, bC.X
		case 1:
			va, vb = a.Y, bC.Y
		default:
			va, vb = a.Z, bC.Z
		}
		if c := cmp.Compare(va, vb); c != 0 {
			return c
		}
		return cmp.Compare(ai, bi)
	})

	mid := start + count/2
	left := b.buildNode(start, mid)
	right := b.buildNode(mid, end)
	b.nodes[nodeIdx] = hlodBVHNode{
		bounds: bounds,
		left:   left,
		right:  right,
		count:  0,
	}
	return nodeIdx
}

type hlodHit struct {
	triIdx   int
	b0, b1   float32
	b2       float32
	backFace bool
	valid    bool
}

func hlodSlabAxis(orig, dir, lo, hi float64, tmin, tmax *float64) bool {
	if math.Abs(dir) < 1e-15 {
		return orig >= lo-1e-6 && orig <= hi+1e-6
	}
	inv := 1.0 / dir
	t1 := (lo - orig) * inv
	t2 := (hi - orig) * inv
	if t1 > t2 {
		t1, t2 = t2, t1
	}
	if t1 > *tmin {
		*tmin = t1
	}
	if t2 < *tmax {
		*tmax = t2
	}
	return *tmax >= *tmin
}

func hlodRayAABB(orig, dir math3d.Vec3, box math3d.AABB, tMin, tMax float32) (float32, bool) {
	tmin, tmax := float64(tMin), float64(tMax)
	if !hlodSlabAxis(float64(orig.X), float64(dir.X), float64(box.Min.X), float64(box.Max.X), &tmin, &tmax) {
		return 0, false
	}
	if !hlodSlabAxis(float64(orig.Y), float64(dir.Y), float64(box.Min.Y), float64(box.Max.Y), &tmin, &tmax) {
		return 0, false
	}
	if !hlodSlabAxis(float64(orig.Z), float64(dir.Z), float64(box.Min.Z), float64(box.Max.Z), &tmin, &tmax) {
		return 0, false
	}
	return float32(tmin), true
}

func hlodRayTri(orig, dir math3d.Vec3, p0, p1, p2 math3d.Vec3, tMin, tMax float32) (t, b0, b1, b2 float32, ok bool) {
	e1 := p1.Sub(p0)
	e2 := p2.Sub(p0)
	h := dir.Cross(e2)
	a := e1.Dot(h)
	if abs32(a) < 1e-10 {
		return 0, 0, 0, 0, false
	}
	f := 1 / a
	s := orig.Sub(p0)
	u := f * s.Dot(h)
	if u < -1e-5 || u > 1+1e-5 {
		return 0, 0, 0, 0, false
	}
	q := s.Cross(e1)
	v := f * dir.Dot(q)
	if v < -1e-5 || u+v > 1+1e-5 {
		return 0, 0, 0, 0, false
	}
	t = f * e2.Dot(q)
	if t < tMin || t > tMax {
		return 0, 0, 0, 0, false
	}
	b1 = clamp01(u)
	b2 = clamp01(v)
	b0 = max(0, 1-b1-b2)
	sum := b0 + b1 + b2
	if sum > 0 {
		inv := 1 / sum
		b0 *= inv
		b1 *= inv
		b2 *= inv
	}
	return t, b0, b1, b2, true
}

// queryProjection casts a bidirectional cage ray along proxyN centered at p and selects the hit
// closest to p that passes AlphaMask and aligns with proxyN (preferring front-aligned hits).
func (b *hlodBVH) queryProjection(p, proxyN math3d.Vec3, cageHalfDist float32, parts []preparedHLODPart) hlodHit {
	if len(b.nodes) == 0 {
		return hlodHit{}
	}
	orig := p.Add(proxyN.Scale(cageHalfDist))
	dir := proxyN.Neg()
	maxT := cageHalfDist * 2

	var bestFront, bestAny hlodHit
	bestFrontDelta := float32(math.Inf(1))
	bestAnyDelta := float32(math.Inf(1))

	var stack [64]int32
	sp := 0
	stack[sp] = 0
	sp++

	for sp > 0 {
		sp--
		nd := &b.nodes[stack[sp]]
		if _, hit := hlodRayAABB(orig, dir, nd.bounds, 0, maxT); !hit {
			continue
		}
		if nd.left < 0 {
			start := int(nd.right)
			end := start + int(nd.count)
			for i := start; i < end; i++ {
				ti := b.triOrder[i]
				tri := &b.tris[ti]
				t, b0, b1, b2, ok := hlodRayTri(orig, dir, tri.p[0], tri.p[1], tri.p[2], 0, maxT)
				if !ok {
					continue
				}
				pp := &parts[tri.partIdx]
				if pp.alphaMode == AlphaMask && !hlodPassAlphaMask(tri, pp, b0, b1, b2) {
					continue
				}
				delta := abs32(t - cageHalfDist)
				dotN := tri.faceN.Dot(proxyN)
				front := dotN >= 0.05 || pp.doubleSided
				if front {
					if delta < bestFrontDelta-1e-6 || (abs32(delta-bestFrontDelta) <= 1e-6 && (!bestFront.valid || ti < bestFront.triIdx)) {
						bestFrontDelta = delta
						bestFront = hlodHit{triIdx: ti, b0: b0, b1: b1, b2: b2, backFace: dotN < 0, valid: true}
					}
				} else {
					if delta < bestAnyDelta-1e-6 || (abs32(delta-bestAnyDelta) <= 1e-6 && (!bestAny.valid || ti < bestAny.triIdx)) {
						bestAnyDelta = delta
						bestAny = hlodHit{triIdx: ti, b0: b0, b1: b1, b2: b2, backFace: true, valid: true}
					}
				}
			}
			continue
		}
		if sp+2 <= len(stack) {
			stack[sp] = nd.right
			stack[sp+1] = nd.left
			sp += 2
		}
	}

	if bestFront.valid {
		return bestFront
	}
	if bestAny.valid {
		return bestAny
	}
	return b.queryClosest(p, proxyN, parts)
}

func hlodPointAABBDistSq(p math3d.Vec3, box math3d.AABB) float32 {
	var dx, dy, dz float32
	if p.X < box.Min.X {
		dx = box.Min.X - p.X
	} else if p.X > box.Max.X {
		dx = p.X - box.Max.X
	}
	if p.Y < box.Min.Y {
		dy = box.Min.Y - p.Y
	} else if p.Y > box.Max.Y {
		dy = p.Y - box.Max.Y
	}
	if p.Z < box.Min.Z {
		dz = box.Min.Z - p.Z
	} else if p.Z > box.Max.Z {
		dz = p.Z - box.Max.Z
	}
	return dx*dx + dy*dy + dz*dz
}

// hlodClosestPointOnTri computes the closest point on triangle (a, b, c) to p (Ericson, Real-Time Collision Detection)
// and returns its barycentric coordinates and squared Euclidean distance.
func hlodClosestPointOnTri(p, a, b, c math3d.Vec3) (b0, b1, b2, distSq float32) {
	ab := b.Sub(a)
	ac := c.Sub(a)
	ap := p.Sub(a)
	d1 := ab.Dot(ap)
	d2 := ac.Dot(ap)
	if d1 <= 0 && d2 <= 0 {
		return 1, 0, 0, p.Sub(a).LenSq()
	}

	bp := p.Sub(b)
	d3 := ab.Dot(bp)
	d4 := ac.Dot(bp)
	if d3 >= 0 && d4 <= d3 {
		return 0, 1, 0, p.Sub(b).LenSq()
	}

	vc := d1*d4 - d3*d2
	if vc <= 0 && d1 >= 0 && d3 <= 0 {
		v := d1 / (d1 - d3)
		q := a.Add(ab.Scale(v))
		return 1 - v, v, 0, p.Sub(q).LenSq()
	}

	cp := p.Sub(c)
	d5 := ab.Dot(cp)
	d6 := ac.Dot(cp)
	if d6 >= 0 && d5 <= d6 {
		return 0, 0, 1, p.Sub(c).LenSq()
	}

	vb := d5*d2 - d1*d6
	if vb <= 0 && d2 >= 0 && d6 <= 0 {
		w := d2 / (d2 - d6)
		q := a.Add(ac.Scale(w))
		return 1 - w, 0, w, p.Sub(q).LenSq()
	}

	va := d3*d6 - d5*d4
	if va <= 0 && (d4-d3) >= 0 && (d5-d6) >= 0 {
		w := (d4 - d3) / ((d4 - d3) + (d5 - d6))
		q := b.Add(c.Sub(b).Scale(w))
		return 0, 1 - w, w, p.Sub(q).LenSq()
	}

	denom := 1 / (va + vb + vc)
	v := vb * denom
	w := vc * denom
	u := 1 - v - w
	q := a.Add(ab.Scale(v)).Add(ac.Scale(w))
	return u, v, w, p.Sub(q).LenSq()
}

// queryClosest returns the nearest source triangle to p that passes AlphaMask,
// preferring front-aligned faces over back-facing ones and never pruning front-facing
// subtrees based on a closer back-facing hit.
func (b *hlodBVH) queryClosest(p, proxyN math3d.Vec3, parts []preparedHLODPart) hlodHit {
	if len(b.nodes) == 0 {
		return hlodHit{}
	}
	var bestFront, bestAny, bestMasked hlodHit
	bestFrontDistSq := float32(math.Inf(1))
	bestAnyDistSq := float32(math.Inf(1))
	bestMaskedDistSq := float32(math.Inf(1))

	type stackEntry struct {
		idx    int32
		distSq float32
	}
	var stack [64]stackEntry
	sp := 0
	stack[sp] = stackEntry{idx: 0, distSq: hlodPointAABBDistSq(p, b.nodes[0].bounds)}
	sp++

	for sp > 0 {
		sp--
		cur := stack[sp]
		// Only prune nodes once a front-facing hit has been found so a closer back-facing leaf cannot mask a front-facing hit.
		if bestFront.valid && cur.distSq > bestFrontDistSq+1e-6 {
			continue
		}
		nd := &b.nodes[cur.idx]
		if nd.left < 0 {
			start := int(nd.right)
			end := start + int(nd.count)
			for i := start; i < end; i++ {
				ti := b.triOrder[i]
				tri := &b.tris[ti]
				b0, b1, b2, d2 := hlodClosestPointOnTri(p, tri.p[0], tri.p[1], tri.p[2])
				pp := &parts[tri.partIdx]
				dotN := tri.faceN.Dot(proxyN)
				if pp.alphaMode == AlphaMask && !hlodPassAlphaMask(tri, pp, b0, b1, b2) {
					if d2 < bestMaskedDistSq-1e-7 || (abs32(d2-bestMaskedDistSq) <= 1e-7 && (!bestMasked.valid || ti < bestMasked.triIdx)) {
						bestMaskedDistSq = d2
						bestMasked = hlodHit{triIdx: ti, b0: b0, b1: b1, b2: b2, backFace: dotN < 0, valid: true}
					}
					continue
				}
				front := dotN >= 0.05 || pp.doubleSided
				if front {
					if d2 < bestFrontDistSq-1e-7 || (abs32(d2-bestFrontDistSq) <= 1e-7 && (!bestFront.valid || ti < bestFront.triIdx)) {
						bestFrontDistSq = d2
						bestFront = hlodHit{triIdx: ti, b0: b0, b1: b1, b2: b2, backFace: dotN < 0, valid: true}
					}
				}
				if d2 < bestAnyDistSq-1e-7 || (abs32(d2-bestAnyDistSq) <= 1e-7 && (!bestAny.valid || ti < bestAny.triIdx)) {
					bestAnyDistSq = d2
					bestAny = hlodHit{triIdx: ti, b0: b0, b1: b1, b2: b2, backFace: dotN < 0, valid: true}
				}
			}
			continue
		}
		dL := hlodPointAABBDistSq(p, b.nodes[nd.left].bounds)
		dR := hlodPointAABBDistSq(p, b.nodes[nd.right].bounds)
		// Push farther child first so nearer child pops first for tighter pruning.
		if dL < dR {
			if sp < len(stack) {
				stack[sp] = stackEntry{idx: nd.right, distSq: dR}
				sp++
			}
			if sp < len(stack) {
				stack[sp] = stackEntry{idx: nd.left, distSq: dL}
				sp++
			}
		} else {
			if sp < len(stack) {
				stack[sp] = stackEntry{idx: nd.left, distSq: dL}
				sp++
			}
			if sp < len(stack) {
				stack[sp] = stackEntry{idx: nd.right, distSq: dR}
				sp++
			}
		}
	}

	if bestFront.valid {
		return bestFront
	}
	if bestAny.valid {
		return bestAny
	}
	return bestMasked
}

func (b *hlodBVH) rayOccluded(orig, dir math3d.Vec3, tMin, tMax float32, parts []preparedHLODPart) bool {
	if len(b.nodes) == 0 {
		return false
	}
	var stack [64]int32
	sp := 0
	stack[sp] = 0
	sp++
	for sp > 0 {
		sp--
		nd := &b.nodes[stack[sp]]
		if _, hit := hlodRayAABB(orig, dir, nd.bounds, tMin, tMax); !hit {
			continue
		}
		if nd.left < 0 {
			start := int(nd.right)
			end := start + int(nd.count)
			for i := start; i < end; i++ {
				tri := &b.tris[b.triOrder[i]]
				_, b0, b1, b2, ok := hlodRayTri(orig, dir, tri.p[0], tri.p[1], tri.p[2], tMin, tMax)
				if !ok {
					continue
				}
				pp := &parts[tri.partIdx]
				if pp.alphaMode == AlphaMask && !hlodPassAlphaMask(tri, pp, b0, b1, b2) {
					continue
				}
				return true
			}
			continue
		}
		if sp+2 <= len(stack) {
			stack[sp] = nd.right
			stack[sp+1] = nd.left
			sp += 2
		}
	}
	return false
}

// ============================================================================
// Pure-Go PBR Atlas Rasterizer & Gutter Dilation
// ============================================================================

func hlodSampleUV(tri *hlodSrcTri, pp *preparedHLODPart, b0, b1, b2 float32) (float32, float32) {
	u := b0*tri.uv[0].X + b1*tri.uv[1].X + b2*tri.uv[2].X
	v := b0*tri.uv[0].Y + b1*tri.uv[1].Y + b2*tri.uv[2].Y
	if pp.hasUVTransform {
		u, v = pp.uvTransform.ApplyUV(u, v)
	}
	return u, v
}

func hlodPassAlphaMask(tri *hlodSrcTri, pp *preparedHLODPart, b0, b1, b2 float32) bool {
	aa := pp.baseColor[3] * (b0*tri.col[0][3] + b1*tri.col[1][3] + b2*tri.col[2][3])
	if pp.albedoTex != nil {
		u, v := hlodSampleUV(tri, pp, b0, b1, b2)
		s := pp.albedoTex.sampleBilinear(u, v, true)
		aa *= s[3]
	}
	return aa >= pp.alphaCutoff
}

func hlodHemisphereDirs(n int) []math3d.Vec3 {
	if n <= 0 {
		return nil
	}
	// Deterministic golden-angle Fibonacci hemisphere samples in local tangent space (+Z up).
	const goldenAngle = 2.39996322972865332
	dirs := make([]math3d.Vec3, n)
	for i := range n {
		z := (float64(i) + 0.5) / float64(n)
		r := math.Sqrt(max(0, 1-z*z))
		phi := float64(i) * goldenAngle
		dirs[i] = math3d.Vec3{
			X: float32(r * math.Cos(phi)),
			Y: float32(r * math.Sin(phi)),
			Z: float32(z),
		}
	}
	return dirs
}

func bakeHLODAtlases(
	proxyMesh Mesh,
	srcTris []hlodSrcTri,
	parts []preparedHLODPart,
	bvh *hlodBVH,
	atlasSize, dilation int,
	cageHalfDist float32,
	selfAOSamples int,
) (albedo, normal, mr, occ, emissive *image.NRGBA, emissiveStrength float32) {
	totalPixels := atlasSize * atlasSize
	albedo = image.NewNRGBA(image.Rect(0, 0, atlasSize, atlasSize))
	normal = image.NewNRGBA(image.Rect(0, 0, atlasSize, atlasSize))
	mr = image.NewNRGBA(image.Rect(0, 0, atlasSize, atlasSize))
	occ = image.NewNRGBA(image.Rect(0, 0, atlasSize, atlasSize))

	// Initialize neutral background pixels for unfilled atlas regions.
	for i := 0; i < len(albedo.Pix); i += 4 {
		albedo.Pix[i+3] = 255
		normal.Pix[i] = 128
		normal.Pix[i+1] = 128
		normal.Pix[i+2] = 255
		normal.Pix[i+3] = 255
		mr.Pix[i] = 255
		mr.Pix[i+1] = 204
		mr.Pix[i+2] = 0
		mr.Pix[i+3] = 255
		occ.Pix[i] = 255
		occ.Pix[i+1] = 255
		occ.Pix[i+2] = 255
		occ.Pix[i+3] = 255
	}

	filled := make([]bool, totalPixels)
	albedoLin := make([][3]float32, totalPixels)
	emissiveLin := make([][3]float32, totalPixels)
	var maxEmissive float32

	aoDirs := hlodHemisphereDirs(selfAOSamples)
	aoMaxDist := max(cageHalfDist*4, 1.0)
	aoBias := max(cageHalfDist*0.02, 1e-3)

	triCount := len(proxyMesh.Positions) / 3
	if len(proxyMesh.Indices) > 0 {
		triCount = len(proxyMesh.Indices) / 3
	}
	fAtlas := float32(atlasSize)

	bakeTexel := func(px, py int, w0, w1, w2 float32, i0, i1, i2 uint32) {
		p0, p1, p2 := proxyMesh.Positions[i0], proxyMesh.Positions[i1], proxyMesh.Positions[i2]
		n0, n1, n2 := proxyMesh.Normals[i0], proxyMesh.Normals[i1], proxyMesh.Normals[i2]
		t0, t1, t2 := proxyMesh.Tangents[i0], proxyMesh.Tangents[i1], proxyMesh.Tangents[i2]

		pos := math3d.Vec3{
			X: w0*p0.X + w1*p1.X + w2*p2.X,
			Y: w0*p0.Y + w1*p1.Y + w2*p2.Y,
			Z: w0*p0.Z + w1*p1.Z + w2*p2.Z,
		}
		nVec := math3d.Vec3{
			X: w0*n0.X + w1*n1.X + w2*n2.X,
			Y: w0*n0.Y + w1*n1.Y + w2*n2.Y,
			Z: w0*n0.Z + w1*n1.Z + w2*n2.Z,
		}
		proxyN, okN := unitVec(nVec)
		if !okN {
			if fn, okF := unitVec(p1.Sub(p0).Cross(p2.Sub(p0))); okF {
				proxyN = fn
			} else {
				proxyN = math3d.Vec3Up()
			}
		}

		// Reconstruct proxy MikkTSpace tangent frame (T, B = cross(N, T) * W, N).
		tRaw := math3d.Vec3{
			X: w0*t0.X + w1*t1.X + w2*t2.X,
			Y: w0*t0.Y + w1*t1.Y + w2*t2.Y,
			Z: w0*t0.Z + w1*t1.Z + w2*t2.Z,
		}
		tOrtho := tRaw.Sub(proxyN.Scale(tRaw.Dot(proxyN)))
		proxyT, okT := unitVec(tOrtho)
		if !okT {
			proxyT, _ = hlodOrthonormalBasis(proxyN)
		}
		signW := float32(1)
		if w0*t0.W+w1*t1.W+w2*t2.W < 0 {
			signW = -1
		}
		proxyB := proxyN.Cross(proxyT).Scale(signW)
		if bu, okB := unitVec(proxyB); okB {
			proxyB = bu
		}

		hit := bvh.queryProjection(pos, proxyN, cageHalfDist, parts)
		if !hit.valid {
			return
		}

		tri := &srcTris[hit.triIdx]
		pp := &parts[tri.partIdx]
		b0, b1, b2 := hit.b0, hit.b1, hit.b2
		u, v := hlodSampleUV(tri, pp, b0, b1, b2)

		// 1. Albedo (linear RGB).
		ar := pp.baseColor[0] * (b0*tri.col[0][0] + b1*tri.col[1][0] + b2*tri.col[2][0])
		ag := pp.baseColor[1] * (b0*tri.col[0][1] + b1*tri.col[1][1] + b2*tri.col[2][1])
		ab := pp.baseColor[2] * (b0*tri.col[0][2] + b1*tri.col[1][2] + b2*tri.col[2][2])
		if pp.albedoTex != nil {
			s := pp.albedoTex.sampleBilinear(u, v, true)
			ar *= s[0]
			ag *= s[1]
			ab *= s[2]
		}
		ar = clamp01(ar)
		ag = clamp01(ag)
		ab = clamp01(ab)

		// 2. Source world/cluster-local normal -> proxy MikkTSpace tangent-space normal.
		srcN := math3d.Vec3{
			X: b0*tri.n[0].X + b1*tri.n[1].X + b2*tri.n[2].X,
			Y: b0*tri.n[0].Y + b1*tri.n[1].Y + b2*tri.n[2].Y,
			Z: b0*tri.n[0].Z + b1*tri.n[1].Z + b2*tri.n[2].Z,
		}
		if nu, ok := unitVec(srcN); ok {
			srcN = nu
		} else {
			srcN = tri.faceN
		}
		if hit.backFace && pp.doubleSided {
			srcN = srcN.Neg()
		}
		if pp.normalTex != nil && tri.hasTangent {
			ns := pp.normalTex.sampleBilinear(u, v, false)
			ntx := (ns[0]*2 - 1) * pp.normalScale
			nty := (ns[1]*2 - 1) * pp.normalScale
			ntz := ns[2]*2 - 1
			sTOrtho := tri.tangent.Sub(srcN.Scale(tri.tangent.Dot(srcN)))
			if stu, okST := unitVec(sTOrtho); okST {
				sbu := srcN.Cross(stu)
				if sbu.Dot(tri.bitangent) < 0 {
					sbu = sbu.Neg()
				}
				perturbed := stu.Scale(ntx).Add(sbu.Scale(nty)).Add(srcN.Scale(ntz))
				if pu, okP := unitVec(perturbed); okP {
					srcN = pu
				}
			}
		}

		// Project srcN into proxy (proxyT, proxyB, proxyN) tangent frame.
		tsX := srcN.Dot(proxyT)
		tsY := srcN.Dot(proxyB)
		tsZ := srcN.Dot(proxyN)
		if tsZ < 0.05 {
			tsZ = 0.05
		}
		tsN, okTS := unitVec(math3d.Vec3{X: tsX, Y: tsY, Z: tsZ})
		if !okTS {
			tsN = math3d.Vec3{Z: 1}
		}

		// 3. Metallic-Roughness (glTF: G = roughness, B = metallic).
		rough := pp.roughness
		metal := pp.metallic
		if pp.matTex != nil {
			ms := pp.matTex.sampleBilinear(u, v, false)
			rough *= ms[1]
			metal *= ms[2]
		} else if pp.roughTex != nil {
			rs := pp.roughTex.sampleBilinear(u, v, false)
			rough *= rs[0]
		}
		rough = math3d.Clamp(rough, minPBRRoughness, 1)
		metal = clamp01(metal)

		// 4. Emissive (linear HDR RGB).
		er, eg, eb := pp.emissive[0], pp.emissive[1], pp.emissive[2]
		if er > 0 || eg > 0 || eb > 0 {
			if pp.emissiveTex != nil {
				es := pp.emissiveTex.sampleBilinear(u, v, true)
				er *= es[0]
				eg *= es[1]
				eb *= es[2]
			}
			if er > maxEmissive {
				maxEmissive = er
			}
			if eg > maxEmissive {
				maxEmissive = eg
			}
			if eb > maxEmissive {
				maxEmissive = eb
			}
		}

		// 5. Ambient Occlusion (source texture * optional cluster self-AO).
		ao := float32(1)
		if pp.occTex != nil && pp.occlusionStrength > 0 {
			os := pp.occTex.sampleBilinear(u, v, false)
			ao = 1 + pp.occlusionStrength*(os[0]-1)
		}
		if len(aoDirs) > 0 {
			hitPos := math3d.Vec3{
				X: b0*tri.p[0].X + b1*tri.p[1].X + b2*tri.p[2].X,
				Y: b0*tri.p[0].Y + b1*tri.p[1].Y + b2*tri.p[2].Y,
				Z: b0*tri.p[0].Z + b1*tri.p[1].Z + b2*tri.p[2].Z,
			}
			aoOrig := hitPos.Add(srcN.Scale(aoBias))
			aoT, aoB := hlodOrthonormalBasis(srcN)
			unoccluded := 0
			for _, d := range aoDirs {
				wDir := aoT.Scale(d.X).Add(aoB.Scale(d.Y)).Add(srcN.Scale(d.Z))
				if !bvh.rayOccluded(aoOrig, wDir, 0, aoMaxDist, parts) {
					unoccluded++
				}
			}
			ao *= float32(unoccluded) / float32(len(aoDirs))
		}
		ao = clamp01(ao)

		idx := py*atlasSize + px
		filled[idx] = true
		albedoLin[idx] = [3]float32{ar, ag, ab}
		emissiveLin[idx] = [3]float32{er, eg, eb}

		off := albedo.PixOffset(px, py)
		albedo.Pix[off] = impostorLinearToSRGBByte(ar)
		albedo.Pix[off+1] = impostorLinearToSRGBByte(ag)
		albedo.Pix[off+2] = impostorLinearToSRGBByte(ab)
		albedo.Pix[off+3] = 255

		normal.Pix[off] = linearToUnormByte(tsN.X*0.5 + 0.5)
		normal.Pix[off+1] = linearToUnormByte(tsN.Y*0.5 + 0.5)
		normal.Pix[off+2] = linearToUnormByte(tsN.Z*0.5 + 0.5)
		normal.Pix[off+3] = 255

		mr.Pix[off] = 255
		mr.Pix[off+1] = linearToUnormByte(rough)
		mr.Pix[off+2] = linearToUnormByte(metal)
		mr.Pix[off+3] = 255

		aoByte := linearToUnormByte(ao)
		occ.Pix[off] = aoByte
		occ.Pix[off+1] = aoByte
		occ.Pix[off+2] = aoByte
		occ.Pix[off+3] = 255
	}

	for ti := range triCount {
		var i0, i1, i2 uint32
		if len(proxyMesh.Indices) > 0 {
			i0, i1, i2 = proxyMesh.Indices[ti*3], proxyMesh.Indices[ti*3+1], proxyMesh.Indices[ti*3+2]
		} else {
			i0, i1, i2 = uint32(ti*3), uint32(ti*3+1), uint32(ti*3+2)
		}
		uv0, uv1, uv2 := proxyMesh.UVs[i0], proxyMesh.UVs[i1], proxyMesh.UVs[i2]
		x0, y0 := uv0.X*fAtlas, uv0.Y*fAtlas
		x1, y1 := uv1.X*fAtlas, uv1.Y*fAtlas
		x2, y2 := uv2.X*fAtlas, uv2.Y*fAtlas

		area := edge2D(x0, y0, x1, y1, x2, y2)
		minX := max(0, int(math.Floor(float64(min(x0, min(x1, x2))))))
		maxX := min(atlasSize-1, int(math.Ceil(float64(max(x0, max(x1, x2))))))
		minY := max(0, int(math.Floor(float64(min(y0, min(y1, y2))))))
		maxY := min(atlasSize-1, int(math.Ceil(float64(max(y0, max(y1, y2))))))

		covered := 0
		if abs32(area) > 1e-6 {
			invArea := 1 / area
			for py := minY; py <= maxY; py++ {
				cy := float32(py) + 0.5
				for px := minX; px <= maxX; px++ {
					cx := float32(px) + 0.5
					w0 := edge2D(x1, y1, x2, y2, cx, cy) * invArea
					w1 := edge2D(x2, y2, x0, y0, cx, cy) * invArea
					w2 := edge2D(x0, y0, x1, y1, cx, cy) * invArea
					if w0 < -1e-3 || w1 < -1e-3 || w2 < -1e-3 {
						continue
					}
					w0 = max(0, w0)
					w1 = max(0, w1)
					w2 = max(0, w2)
					sum := w0 + w1 + w2
					if sum <= 0 {
						continue
					}
					inv := 1 / sum
					bakeTexel(px, py, w0*inv, w1*inv, w2*inv, i0, i1, i2)
					covered++
				}
			}
		}

		// Guarantee sub-pixel triangles still receive at least their centroid texel so no triangle reads unbaked background.
		if covered == 0 {
			cx := min(atlasSize-1, max(0, int(math.Floor(float64((x0+x1+x2)/3.0)))))
			cy := min(atlasSize-1, max(0, int(math.Floor(float64((y0+y1+y2)/3.0)))))
			if !filled[cy*atlasSize+cx] {
				bakeTexel(cx, cy, 1.0/3.0, 1.0/3.0, 1.0/3.0, i0, i1, i2)
			}
		}
	}

	// Build emissive atlas only when the cluster actually emits light.
	if maxEmissive > 1e-6 {
		emissiveStrength = max(1, maxEmissive)
		invStrength := 1 / emissiveStrength
		emissive = image.NewNRGBA(image.Rect(0, 0, atlasSize, atlasSize))
		for py := range atlasSize {
			row := py * atlasSize
			for px := range atlasSize {
				off := emissive.PixOffset(px, py)
				if filled[row+px] {
					e := emissiveLin[row+px]
					emissive.Pix[off] = impostorLinearToSRGBByte(e[0] * invStrength)
					emissive.Pix[off+1] = impostorLinearToSRGBByte(e[1] * invStrength)
					emissive.Pix[off+2] = impostorLinearToSRGBByte(e[2] * invStrength)
				}
				emissive.Pix[off+3] = 255
			}
		}
	}

	if dilation > 0 {
		dilateHLODAtlases(albedo, normal, mr, occ, emissive, albedoLin, emissiveLin, emissiveStrength, atlasSize, dilation, filled)
	}
	return albedo, normal, mr, occ, emissive, emissiveStrength
}

// dilateHLODAtlases performs morphological 8-neighbor gutter dilation across all baked PBR maps
// so bilinear filtering and mipmap downsampling never sample dark or mismatched chart seams.
func dilateHLODAtlases(
	albedo, normal, mr, occ, emissive *image.NRGBA,
	albedoLin, emissiveLin [][3]float32,
	emissiveStrength float32,
	size, iterations int,
	filled []bool,
) {
	nextFilled := make([]bool, len(filled))
	nextAlbedoLin := make([][3]float32, len(albedoLin))
	var nextEmissiveLin [][3]float32
	if emissive != nil {
		nextEmissiveLin = make([][3]float32, len(emissiveLin))
	}
	invEmissive := float32(0)
	if emissiveStrength > 0 {
		invEmissive = 1 / emissiveStrength
	}

	for range iterations {
		copy(nextFilled, filled)
		copy(nextAlbedoLin, albedoLin)
		if emissive != nil {
			copy(nextEmissiveLin, emissiveLin)
		}
		changed := false

		for py := range size {
			rowBase := py * size
			for px := range size {
				idx := rowBase + px
				if filled[idx] {
					continue
				}
				var sumAR, sumAG, sumAB float32
				var sumER, sumEG, sumEB float32
				var sumNX, sumNY, sumNZ float32
				var sumRough, sumMetal, sumAO float32
				var count float32

				for dy := -1; dy <= 1; dy++ {
					ny := py + dy
					if ny < 0 || ny >= size {
						continue
					}
					nRow := ny * size
					for dx := -1; dx <= 1; dx++ {
						if dx == 0 && dy == 0 {
							continue
						}
						nx := px + dx
						if nx < 0 || nx >= size {
							continue
						}
						nIdx := nRow + nx
						if !filled[nIdx] {
							continue
						}
						sumAR += albedoLin[nIdx][0]
						sumAG += albedoLin[nIdx][1]
						sumAB += albedoLin[nIdx][2]
						if emissive != nil {
							sumER += emissiveLin[nIdx][0]
							sumEG += emissiveLin[nIdx][1]
							sumEB += emissiveLin[nIdx][2]
						}

						nOff := normal.PixOffset(nx, ny)
						sumNX += float32(normal.Pix[nOff])*(2.0/255.0) - 1.0
						sumNY += float32(normal.Pix[nOff+1])*(2.0/255.0) - 1.0
						sumNZ += float32(normal.Pix[nOff+2])*(2.0/255.0) - 1.0

						sumRough += float32(mr.Pix[nOff+1])
						sumMetal += float32(mr.Pix[nOff+2])
						sumAO += float32(occ.Pix[nOff])
						count++
					}
				}
				if count == 0 {
					continue
				}
				inv := 1 / count
				off := albedo.PixOffset(px, py)

				ar, ag, ab := sumAR*inv, sumAG*inv, sumAB*inv
				nextAlbedoLin[idx] = [3]float32{ar, ag, ab}
				albedo.Pix[off] = impostorLinearToSRGBByte(ar)
				albedo.Pix[off+1] = impostorLinearToSRGBByte(ag)
				albedo.Pix[off+2] = impostorLinearToSRGBByte(ab)
				albedo.Pix[off+3] = 255

				nVec, okN := unitVec(math3d.Vec3{X: sumNX, Y: sumNY, Z: sumNZ})
				if !okN {
					nVec = math3d.Vec3{Z: 1}
				}
				normal.Pix[off] = linearToUnormByte(nVec.X*0.5 + 0.5)
				normal.Pix[off+1] = linearToUnormByte(nVec.Y*0.5 + 0.5)
				normal.Pix[off+2] = linearToUnormByte(nVec.Z*0.5 + 0.5)
				normal.Pix[off+3] = 255

				mr.Pix[off] = 255
				mr.Pix[off+1] = uint8(math.Round(float64(sumRough * inv)))
				mr.Pix[off+2] = uint8(math.Round(float64(sumMetal * inv)))
				mr.Pix[off+3] = 255

				aoByte := uint8(math.Round(float64(sumAO * inv)))
				occ.Pix[off] = aoByte
				occ.Pix[off+1] = aoByte
				occ.Pix[off+2] = aoByte
				occ.Pix[off+3] = 255

				if emissive != nil {
					er, eg, eb := sumER*inv, sumEG*inv, sumEB*inv
					nextEmissiveLin[idx] = [3]float32{er, eg, eb}
					emissive.Pix[off] = impostorLinearToSRGBByte(er * invEmissive)
					emissive.Pix[off+1] = impostorLinearToSRGBByte(eg * invEmissive)
					emissive.Pix[off+2] = impostorLinearToSRGBByte(eb * invEmissive)
					emissive.Pix[off+3] = 255
				}

				nextFilled[idx] = true
				changed = true
			}
		}
		if !changed {
			break
		}
		copy(filled, nextFilled)
		copy(albedoLin, nextAlbedoLin)
		if emissive != nil {
			copy(emissiveLin, nextEmissiveLin)
		}
	}
}

// ============================================================================
// Deterministic Single-Draw glTF 2.0 (.glb) Export
// ============================================================================

// EncodeGLB encodes p into a deterministic, single-draw binary glTF 2.0 (.glb) document
// containing 1 mesh, 1 primitive (POSITION, NORMAL, TEXCOORD_0, TANGENT, indices), and 1 PBR
// metallic-roughness material with embedded PNG textures.
func (p *HLODProxy) EncodeGLB() ([]byte, error) {
	var buf bytes.Buffer
	if err := p.WriteGLB(&buf); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// WriteGLB writes p as a deterministic, single-draw binary glTF 2.0 (.glb) document to w.
func (p *HLODProxy) WriteGLB(w io.Writer) error {
	if w == nil {
		return fmt.Errorf("%w: nil writer", ErrInvalidHLOD)
	}
	if err := p.Validate(); err != nil {
		return err
	}

	type gltfAsset struct {
		Version   string `json:"version"`
		Generator string `json:"generator"`
	}
	type gltfScene struct {
		Nodes []int `json:"nodes"`
	}
	type gltfNode struct {
		Name string `json:"name,omitempty"`
		Mesh int    `json:"mesh"`
	}
	type gltfPrimitive struct {
		Attributes map[string]int `json:"attributes"`
		Indices    *int           `json:"indices,omitempty"`
		Material   int            `json:"material"`
		Mode       int            `json:"mode"`
	}
	type gltfMesh struct {
		Name       string          `json:"name,omitempty"`
		Primitives []gltfPrimitive `json:"primitives"`
	}
	type gltfSampler struct {
		MagFilter int `json:"magFilter"`
		MinFilter int `json:"minFilter"`
		WrapS     int `json:"wrapS"`
		WrapT     int `json:"wrapT"`
	}
	type gltfImage struct {
		Name       string `json:"name,omitempty"`
		BufferView int    `json:"bufferView"`
		MimeType   string `json:"mimeType"`
	}
	type gltfTexture struct {
		Sampler int `json:"sampler"`
		Source  int `json:"source"`
	}
	type gltfTexInfo struct {
		Index int `json:"index"`
	}
	type gltfNormalTexInfo struct {
		Index int     `json:"index"`
		Scale float32 `json:"scale,omitempty"`
	}
	type gltfOcclusionTexInfo struct {
		Index    int     `json:"index"`
		Strength float32 `json:"strength,omitempty"`
	}
	type gltfPBR struct {
		BaseColorFactor          [4]float32   `json:"baseColorFactor"`
		BaseColorTexture         *gltfTexInfo `json:"baseColorTexture,omitempty"`
		MetallicFactor           float32      `json:"metallicFactor"`
		RoughnessFactor          float32      `json:"roughnessFactor"`
		MetallicRoughnessTexture *gltfTexInfo `json:"metallicRoughnessTexture,omitempty"`
	}
	type gltfMaterial struct {
		Name                 string                `json:"name,omitempty"`
		PBRMetallicRoughness gltfPBR               `json:"pbrMetallicRoughness"`
		NormalTexture        *gltfNormalTexInfo    `json:"normalTexture,omitempty"`
		OcclusionTexture     *gltfOcclusionTexInfo `json:"occlusionTexture,omitempty"`
		EmissiveTexture      *gltfTexInfo          `json:"emissiveTexture,omitempty"`
		EmissiveFactor       *[3]float32           `json:"emissiveFactor,omitempty"`
		AlphaMode            string                `json:"alphaMode"`
		Extensions           map[string]any        `json:"extensions,omitempty"`
	}
	type gltfRoot struct {
		Asset          gltfAsset        `json:"asset"`
		ExtensionsUsed []string         `json:"extensionsUsed,omitempty"`
		Scene          int              `json:"scene"`
		Scenes         []gltfScene      `json:"scenes"`
		Nodes          []gltfNode       `json:"nodes"`
		Meshes         []gltfMesh       `json:"meshes"`
		Materials      []gltfMaterial   `json:"materials"`
		Textures       []gltfTexture    `json:"textures"`
		Images         []gltfImage      `json:"images"`
		Samplers       []gltfSampler    `json:"samplers"`
		Accessors      []glb.Accessor   `json:"accessors"`
		BufferViews    []glb.BufferView `json:"bufferViews"`
		Buffers        []glb.Buffer     `json:"buffers"`
	}

	var bb glb.BufferBuilder
	posAcc := bb.AddVec3(p.Mesh.Positions, glb.TargetArrayBuffer, true)
	normAcc := bb.AddVec3(p.Mesh.Normals, glb.TargetArrayBuffer, false)
	uvAcc := bb.AddVec2(p.Mesh.UVs, glb.TargetArrayBuffer)
	tanAcc := bb.AddVec4(p.Mesh.Tangents, glb.TargetArrayBuffer)

	var idxAccPtr *int
	if len(p.Mesh.Indices) > 0 {
		acc := bb.AddIndicesCompact(p.Mesh.Indices, len(p.Mesh.Positions))
		idxAccPtr = &acc
	}

	var images []gltfImage
	var textures []gltfTexture
	addPNG := func(name string, img *image.NRGBA) (int, error) {
		var pngBuf bytes.Buffer
		enc := png.Encoder{CompressionLevel: png.BestSpeed}
		if err := enc.Encode(&pngBuf, img); err != nil {
			return -1, fmt.Errorf("%w: encode %s PNG: %v", ErrInvalidHLOD, name, err)
		}
		bv := bb.AddBufferView(pngBuf.Bytes(), 0)
		imgIdx := len(images)
		images = append(images, gltfImage{
			Name:       name,
			BufferView: bv,
			MimeType:   "image/png",
		})
		texIdx := len(textures)
		textures = append(textures, gltfTexture{
			Sampler: 0,
			Source:  imgIdx,
		})
		return texIdx, nil
	}

	albedoTex, err := addPNG("hlod_albedo", p.Albedo)
	if err != nil {
		return err
	}
	mrTex, err := addPNG("hlod_metallic_roughness", p.MetallicRoughness)
	if err != nil {
		return err
	}
	normTex, err := addPNG("hlod_normal", p.Normal)
	if err != nil {
		return err
	}
	occTex, err := addPNG("hlod_occlusion", p.Occlusion)
	if err != nil {
		return err
	}

	mat := gltfMaterial{
		Name: "hlod_material",
		PBRMetallicRoughness: gltfPBR{
			BaseColorFactor:          [4]float32{1, 1, 1, 1},
			BaseColorTexture:         &gltfTexInfo{Index: albedoTex},
			MetallicFactor:           1,
			RoughnessFactor:          1,
			MetallicRoughnessTexture: &gltfTexInfo{Index: mrTex},
		},
		NormalTexture:    &gltfNormalTexInfo{Index: normTex, Scale: 1},
		OcclusionTexture: &gltfOcclusionTexInfo{Index: occTex, Strength: 1},
		AlphaMode:        "OPAQUE",
	}

	var extUsed []string
	if p.Emissive != nil {
		emTex, err := addPNG("hlod_emissive", p.Emissive)
		if err != nil {
			return err
		}
		mat.EmissiveTexture = &gltfTexInfo{Index: emTex}
		if p.EmissiveStrength > 1 {
			ef := [3]float32{1, 1, 1}
			mat.EmissiveFactor = &ef
			extUsed = append(extUsed, "KHR_materials_emissive_strength")
			mat.Extensions = map[string]any{
				"KHR_materials_emissive_strength": map[string]any{
					"emissiveStrength": p.EmissiveStrength,
				},
			}
		} else {
			s := p.EmissiveStrength
			ef := [3]float32{s, s, s}
			mat.EmissiveFactor = &ef
		}
	}

	root := gltfRoot{
		Asset: gltfAsset{
			Version:   "2.0",
			Generator: hlodGeneratorName,
		},
		ExtensionsUsed: extUsed,
		Scene:          0,
		Scenes:         []gltfScene{{Nodes: []int{0}}},
		Nodes:          []gltfNode{{Name: "hlod_proxy", Mesh: 0}},
		Meshes: []gltfMesh{{
			Name: "hlod_proxy",
			Primitives: []gltfPrimitive{{
				Attributes: map[string]int{
					"POSITION":   posAcc,
					"NORMAL":     normAcc,
					"TEXCOORD_0": uvAcc,
					"TANGENT":    tanAcc,
				},
				Indices:  idxAccPtr,
				Material: 0,
				Mode:     glb.ModeTriangles,
			}},
		}},
		Materials: []gltfMaterial{mat},
		Textures:  textures,
		Images:    images,
		Samplers: []gltfSampler{{
			MagFilter: 9729,  // LINEAR
			MinFilter: 9987,  // LINEAR_MIPMAP_LINEAR
			WrapS:     33071, // CLAMP_TO_EDGE
			WrapT:     33071, // CLAMP_TO_EDGE
		}},
		Accessors:   bb.Accessors(),
		BufferViews: bb.BufferViews(),
		Buffers:     bb.Buffers(),
	}

	jsonBytes, err := json.Marshal(root)
	if err != nil {
		return fmt.Errorf("%w: marshal GLB JSON: %v", ErrInvalidHLOD, err)
	}
	return glb.Write(w, jsonBytes, bb.Bytes())
}

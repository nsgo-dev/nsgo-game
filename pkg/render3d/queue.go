package render3d

import (
	"cmp"
	"math"
	"slices"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
)

// BlendMode controls how a [DrawItem] is partitioned and sorted in the render
// queue (#245, #248).
type BlendMode uint8

const (
	// BlendOpaque renders fully opaque geometry with depth writes enabled,
	// sorted by pipeline/material/mesh and front-to-back depth.
	BlendOpaque BlendMode = iota
	// BlendAlphaMask renders alpha-tested cutout geometry in the opaque pass
	// (separate batch key from BlendOpaque).
	BlendAlphaMask
	// BlendAlphaBlend renders translucent geometry strictly back-to-front by
	// distance from the camera.
	BlendAlphaBlend
)

// String returns a human-readable blend mode name.
func (b BlendMode) String() string {
	switch b {
	case BlendOpaque:
		return "opaque"
	case BlendAlphaMask:
		return "alpha_mask"
	case BlendAlphaBlend:
		return "alpha_blend"
	default:
		return "unknown"
	}
}

// DrawItem describes a single renderable 3D object submitted to [Queue.Build].
type DrawItem struct {
	ID              uint64
	MeshID          uint32
	MaterialID      uint32
	PipelineID      uint32
	Blend           BlendMode
	Shadow          ShadowMode // shadow casting mode; zero value is ShadowOn (#1370)
	NoReceiveShadow bool       // skips shadow-map evaluation when true; zero value receives shadows (#4269)
	Layer           uint32     // render layer bitmask; zero defaults to scene3d.LayerDefault (#1370)
	LightMask       uint32     // optional 3D light-linking layer bitmask; zero falls back to Layer (#4864)
	ShadowMask      uint32     // optional 3D shadow-linking layer bitmask; zero falls back to Layer (#4864)
	RenderOrder     int        // primary ascending draw-order tier for both opaque and transparent queues (0 by default)
	Transform       math3d.Mat4
	WorldBounds     math3d.AABB
	ExtraCullMargin float32         // expands WorldBounds on all axes for frustum & occlusion culling (#1370)
	SkipOcclusion   bool            // skips OcclusionBuffer.TestAABB when true (#1370)
	SkipFrustumCull bool            // skips frustum culling in Queue.Build* and BuildShadowCasters when true (#4289)
	Visibility      VisibilityRange // optional distance culling & screen-door fade (#1370)
	// VisibilityOrigins, when Set, replaces the centre of WorldBounds as the points Visibility's bands are measured from (#4086).
	VisibilityOrigins VisibilityOrigins
	Triangles         uint32
	Vertices          uint32
	LODs              []LODLevel // optional; ordered from finest (index 0) to coarsest; a [LODLevel.Hidden] level draws nothing
}

// EffectiveLayer returns d.Layer, defaulting zero to [scene3d.LayerDefault].
func (d DrawItem) EffectiveLayer() uint32 {
	return EffectiveLayer(d.Layer)
}

// EffectiveLightLayer returns d.LightMask when non-zero, otherwise d.EffectiveLayer().
func (d DrawItem) EffectiveLightLayer() uint32 {
	if d.LightMask != 0 {
		return d.LightMask
	}
	return d.EffectiveLayer()
}

// EffectiveShadowLayer returns d.ShadowMask when non-zero, otherwise d.EffectiveLayer().
func (d DrawItem) EffectiveShadowLayer() uint32 {
	if d.ShadowMask != 0 {
		return d.ShadowMask
	}
	return d.EffectiveLayer()
}

// ReceivesShadow reports whether d evaluates scene shadow maps (true by default).
func (d DrawItem) ReceivesShadow() bool {
	return !d.NoReceiveShadow
}

// ResolvedDraw is a visible draw item after frustum culling, range evaluation, and LOD selection.
type ResolvedDraw struct {
	ID              uint64
	MeshID          uint32
	MaterialID      uint32
	PipelineID      uint32
	Blend           BlendMode
	Shadow          ShadowMode
	NoReceiveShadow bool
	Layer           uint32  // effective render layer bitmask (never zero)
	LightMask       uint32  // effective light-linking layer bitmask; zero falls back to Layer
	ShadowMask      uint32  // effective shadow-linking layer bitmask; zero falls back to Layer
	RenderOrder     int     // primary ascending draw-order tier copied from DrawItem.RenderOrder
	Fade            float32 // screen-door visibility fade factor in (0, 1]; 1 when not fading
	InvertDither    bool    // inverts 4x4 Bayer screen-door test for complementary LOD cross-fading (#4290) and for a VisibilityFadeDependencies item fading in over its Begin band (#4086)
	LODIndex        int     // selected index into DrawItem.LODs, or -1 if LODs is empty
	// LODSecondary marks the second draw of an item cross-fading between two LODs ([Queue].LODCrossFade), which shares the item's ID with the first, so a renderer keeps separate per-draw state for it (#4290). InvertDither alone does not imply it: a VisibilityFadeDependencies item fading in inverts its only draw (#4086).
	LODSecondary bool
	Transform    math3d.Mat4
	DistanceSq   float32
	// SortDepth is the center's clip-space depth after perspective divide:
	// larger is farther. Ordering by it keeps transparent draws correct
	// off-axis and under rotation, where Euclidean distance misorders (#546).
	SortDepth float32
	Triangles uint32
	Vertices  uint32
}

// EffectiveLightLayer returns d.LightMask when non-zero, otherwise EffectiveLayer(d.Layer).
func (d ResolvedDraw) EffectiveLightLayer() uint32 {
	if d.LightMask != 0 {
		return d.LightMask
	}
	return EffectiveLayer(d.Layer)
}

// EffectiveShadowLayer returns d.ShadowMask when non-zero, otherwise EffectiveLayer(d.Layer).
func (d ResolvedDraw) EffectiveShadowLayer() uint32 {
	if d.ShadowMask != 0 {
		return d.ShadowMask
	}
	return EffectiveLayer(d.Layer)
}

// InstanceBatch groups consecutive opaque/alpha-mask draws sharing an identical
// (RenderOrder, PipelineID, MaterialID, MeshID, Blend) state key so a GPU
// backend can submit them in a single instanced draw call (#246).
type InstanceBatch struct {
	RenderOrder int
	PipelineID  uint32
	MaterialID  uint32
	MeshID      uint32
	Blend       BlendMode
	Transforms  []math3d.Mat4
	Triangles   uint32 // per-instance triangle count
	Vertices    uint32 // per-instance vertex count
}

// RenderPlan is the deterministic CPU draw plan produced by [Queue.Build].
//
// Its slices alias internal buffers owned by [Queue] to keep steady-state frame
// builds allocation-free; they remain valid until the next call to [Queue.Build].
type RenderPlan struct {
	Opaque      []ResolvedDraw
	Batches     []InstanceBatch
	Transparent []ResolvedDraw
	Stats       RenderStats
}

// Queue performs frustum culling, LOD selection, opaque sorting, instanced
// batching, back-to-front transparency sorting, and statistics accumulation
// using reusable internal storage (0 allocs/op in steady state).
type Queue struct {
	// LODHysteresis is the relative deadband [0, 0.5] used by [SelectLOD] when
	// DrawItem.ID != 0 to prevent LOD popping near distance/screen thresholds.
	LODHysteresis float32
	// LODCrossFade is the optional relative transition band width [0, 0.5] used
	// by [SelectLODCrossFade] to cross-fade between adjacent [LODLevel]s with
	// complementary 4x4 Bayer dithering (#4290). Zero preserves discrete single-LOD
	// selection unless an individual [LODLevel.CrossFade] is set.
	LODCrossFade float32
	// FrustumNO is kept for source compatibility and ignored: [Queue.Build]
	// always extracts the [-1, 1] form, which is conservative for both depth
	// conventions. A [0, 1] extraction of an OpenGL [-1, 1] matrix, such as
	// [math3d.OrthoNO] or [math3d.PerspectiveNO], puts the near plane halfway
	// into the view and culls visible geometry; the [-1, 1] form only admits
	// a thin slab in front of a [0, 1] projection's near plane, which the
	// depth test still discards.
	FrustumNO bool
	// DisableInstancing emits one InstanceBatch per opaque draw when true.
	DisableInstancing bool
	// Occluder is an optional software depth-buffer / Hi-Z occlusion buffer
	// (#380). When non-nil, [Queue.Build] skips frustum-visible items whose
	// WorldBounds fail [OcclusionBuffer.TestAABB] and records them in
	// [RenderStats.Occluded].
	Occluder *OcclusionBuffer
	// LayerMask filters submitted items by [DrawItem.Layer] in [Queue.Build]
	// and [Queue.BuildWithOcclusion]. Zero defaults to all layers ([scene3d.LayerAll]).
	LayerMask uint32
	// OpaqueSort optionally replaces the default opaque/alpha-mask draw sort
	// comparator in [Queue.Build] and [Queue.BuildWithLODViewProj]. Follow
	// [slices.SortFunc] conventions: return a negative number when a should draw
	// before b, positive when b should draw before a, and 0 when equal (ties
	// break stably by submission order). When nil, [DefaultOpaqueSort] ordering
	// is used (ascending RenderOrder, then PipelineID, MaterialID, MeshID,
	// Blend, front-to-back SortDepth, and ID).
	OpaqueSort func(a, b ResolvedDraw) int
	// TransparentSort optionally replaces the default alpha-blend draw sort
	// comparator in [Queue.Build] and [Queue.BuildWithLODViewProj]. Follow
	// [slices.SortFunc] conventions: return a negative number when a should draw
	// before b, positive when b should draw before a, and 0 when equal (ties
	// break stably by submission order). When nil, [DefaultTransparentSort]
	// ordering is used (ascending RenderOrder, then back-to-front SortDepth,
	// PipelineID, MaterialID, MeshID, and ID).
	TransparentSort func(a, b ResolvedDraw) int
	// TextureBytes and BufferBytes are optional resident GPU memory totals
	// copied into RenderPlan.Stats for budget checking.
	TextureBytes uint64
	BufferBytes  uint64

	opaque           []ResolvedDraw
	opaqueRaw        []ResolvedDraw
	opaqueMeta       []queuedDrawMeta
	opaqueSort       []queueSortEntry
	opaqueScratch    []queueSortEntry
	transparent      []ResolvedDraw
	transparentRaw   []ResolvedDraw
	transparentMeta  []queuedDrawMeta
	transparentSort  []queueSortEntry
	transScratch     []queueSortEntry
	shadowCasters    []ResolvedDraw
	batches          []InstanceBatch
	transforms       []math3d.Mat4
	prevLOD          map[uint64]int // ID -> index in lodSlots
	lodSlots         []lodHistorySlot
	lodGen           uint32
	prevRangeVisible map[uint64]int // ID -> index in rangeSlots
	rangeSlots       []rangeHistorySlot
	rangeGen         uint32
	visibleIDList    []uint64
	visibleIDs       map[uint64]struct{}
	visibleMapBuilt  bool
}

type lodHistorySlot struct {
	id  uint64
	lod int
	gen uint32
}

type rangeHistorySlot struct {
	id      uint64
	visible bool
	gen     uint32
}

const (
	queuedFlagInvertDither uint8 = 1 << 0
	queuedFlagLODSecondary uint8 = 1 << 1
)

type queuedDrawMeta struct {
	itemIdx   uint32
	meshID    uint32
	tris      uint32
	verts     uint32
	fade      float32
	distSq    float32
	sortDepth float32
	lodIdx    int32
	flags     uint8
}

type queueSortEntry struct {
	order int
	key   uint64
	sub   uint64
	depth uint32
	idx   uint32
}

type frustumCuller struct {
	planes     [6]math3d.Plane
	absNormals [6]math3d.Vec3
	negTol     [6]float32
	thresh     [6]float32
}

func newFrustumCuller(vp math3d.Mat4) frustumCuller {
	return newFrustumCullerFromFrustum(math3d.FrustumFromMat4NO(vp))
}

func newFrustumCullerFromFrustum(f math3d.Frustum) frustumCuller {
	var fc frustumCuller
	fc.planes = f.Planes
	for i := range 6 {
		p := f.Planes[i]
		fc.absNormals[i] = math3d.Vec3{
			X: math.Float32frombits(math.Float32bits(p.Normal.X) & 0x7fffffff),
			Y: math.Float32frombits(math.Float32bits(p.Normal.Y) & 0x7fffffff),
			Z: math.Float32frombits(math.Float32bits(p.Normal.Z) & 0x7fffffff),
		}
		d := math.Float32frombits(math.Float32bits(p.D) & 0x7fffffff)
		negTol := -1e-5 * (1 + d)
		fc.negTol[i] = negTol
		fc.thresh[i] = negTol - p.D
	}
	return fc
}

func (fc *frustumCuller) intersectsCenterExtents(cx, cy, cz, ex, ey, ez float32) bool {
	{
		p := fc.planes[0]
		a := fc.absNormals[0]
		if p.Normal.X*cx+p.Normal.Y*cy+p.Normal.Z*cz+a.X*ex+a.Y*ey+a.Z*ez < fc.thresh[0] {
			return false
		}
	}
	{
		p := fc.planes[1]
		a := fc.absNormals[1]
		if p.Normal.X*cx+p.Normal.Y*cy+p.Normal.Z*cz+a.X*ex+a.Y*ey+a.Z*ez < fc.thresh[1] {
			return false
		}
	}
	{
		p := fc.planes[2]
		a := fc.absNormals[2]
		if p.Normal.X*cx+p.Normal.Y*cy+p.Normal.Z*cz+a.X*ex+a.Y*ey+a.Z*ez < fc.thresh[2] {
			return false
		}
	}
	{
		p := fc.planes[3]
		a := fc.absNormals[3]
		if p.Normal.X*cx+p.Normal.Y*cy+p.Normal.Z*cz+a.X*ex+a.Y*ey+a.Z*ez < fc.thresh[3] {
			return false
		}
	}
	{
		p := fc.planes[4]
		a := fc.absNormals[4]
		if p.Normal.X*cx+p.Normal.Y*cy+p.Normal.Z*cz+a.X*ex+a.Y*ey+a.Z*ez < fc.thresh[4] {
			return false
		}
	}
	{
		p := fc.planes[5]
		a := fc.absNormals[5]
		if p.Normal.X*cx+p.Normal.Y*cy+p.Normal.Z*cz+a.X*ex+a.Y*ey+a.Z*ez < fc.thresh[5] {
			return false
		}
	}
	return true
}

func (fc *frustumCuller) intersectsAABB(b math3d.AABB) bool {
	if b.Min.X > b.Max.X || b.Min.Y > b.Max.Y || b.Min.Z > b.Max.Z {
		return false
	}
	// Unrolled 6-plane AABB test preserving exact floating-point arithmetic.
	{
		p := fc.planes[0]
		px, py, pz := b.Min.X, b.Min.Y, b.Min.Z
		if p.Normal.X >= 0 {
			px = b.Max.X
		}
		if p.Normal.Y >= 0 {
			py = b.Max.Y
		}
		if p.Normal.Z >= 0 {
			pz = b.Max.Z
		}
		if p.Normal.X*px+p.Normal.Y*py+p.Normal.Z*pz+p.D < fc.negTol[0] {
			return false
		}
	}
	{
		p := fc.planes[1]
		px, py, pz := b.Min.X, b.Min.Y, b.Min.Z
		if p.Normal.X >= 0 {
			px = b.Max.X
		}
		if p.Normal.Y >= 0 {
			py = b.Max.Y
		}
		if p.Normal.Z >= 0 {
			pz = b.Max.Z
		}
		if p.Normal.X*px+p.Normal.Y*py+p.Normal.Z*pz+p.D < fc.negTol[1] {
			return false
		}
	}
	{
		p := fc.planes[2]
		px, py, pz := b.Min.X, b.Min.Y, b.Min.Z
		if p.Normal.X >= 0 {
			px = b.Max.X
		}
		if p.Normal.Y >= 0 {
			py = b.Max.Y
		}
		if p.Normal.Z >= 0 {
			pz = b.Max.Z
		}
		if p.Normal.X*px+p.Normal.Y*py+p.Normal.Z*pz+p.D < fc.negTol[2] {
			return false
		}
	}
	{
		p := fc.planes[3]
		px, py, pz := b.Min.X, b.Min.Y, b.Min.Z
		if p.Normal.X >= 0 {
			px = b.Max.X
		}
		if p.Normal.Y >= 0 {
			py = b.Max.Y
		}
		if p.Normal.Z >= 0 {
			pz = b.Max.Z
		}
		if p.Normal.X*px+p.Normal.Y*py+p.Normal.Z*pz+p.D < fc.negTol[3] {
			return false
		}
	}
	{
		p := fc.planes[4]
		px, py, pz := b.Min.X, b.Min.Y, b.Min.Z
		if p.Normal.X >= 0 {
			px = b.Max.X
		}
		if p.Normal.Y >= 0 {
			py = b.Max.Y
		}
		if p.Normal.Z >= 0 {
			pz = b.Max.Z
		}
		if p.Normal.X*px+p.Normal.Y*py+p.Normal.Z*pz+p.D < fc.negTol[4] {
			return false
		}
	}
	{
		p := fc.planes[5]
		px, py, pz := b.Min.X, b.Min.Y, b.Min.Z
		if p.Normal.X >= 0 {
			px = b.Max.X
		}
		if p.Normal.Y >= 0 {
			py = b.Max.Y
		}
		if p.Normal.Z >= 0 {
			pz = b.Max.Z
		}
		if p.Normal.X*px+p.Normal.Y*py+p.Normal.Z*pz+p.D < fc.negTol[5] {
			return false
		}
	}
	return true
}

const queueRadixThreshold = 128

func radixSortOpaque(entries []queueSortEntry, scratch *[]queueSortEntry, meta []queuedDrawMeta, items []DrawItem) []queueSortEntry {
	n := len(entries)
	if n < 2 {
		return entries
	}
	first := entries[0]
	firstOrder := uint64(int64(first.order)) ^ (1 << 63)
	var diffDepth uint32
	var diffSub, diffKey, diffOrder uint64

	// Compute all common byte histograms in a single scan over entries so each
	// scatter pass avoids re-reading the entire slice just to count buckets.
	var (
		hDepth0, hDepth1, hDepth2, hDepth3 [256]uint32
		hSub0, hSub4, hSub5                [256]uint32
		hKey0, hKey1, hKey4, hKey5         [256]uint32
	)
	for i := range entries {
		e := entries[i]
		diffDepth |= e.depth ^ first.depth
		diffSub |= e.sub ^ first.sub
		diffKey |= e.key ^ first.key
		diffOrder |= (uint64(int64(e.order)) ^ (1 << 63)) ^ firstOrder
		hDepth0[byte(e.depth)]++
		hDepth1[byte(e.depth>>8)]++
		hDepth2[byte(e.depth>>16)]++
		hDepth3[byte(e.depth>>24)]++
		hSub0[byte(e.sub)]++
		hSub4[byte(e.sub>>32)]++
		hSub5[byte(e.sub>>40)]++
		hKey0[byte(e.key)]++
		hKey1[byte(e.key>>8)]++
		hKey4[byte(e.key>>32)]++
		hKey5[byte(e.key>>40)]++
	}
	if cap(*scratch) < n {
		*scratch = make([]queueSortEntry, n)
	}
	src := entries
	dst := (*scratch)[:n]
	var counts [256]uint32

	prefixSum := func(h *[256]uint32) {
		var sum uint32
		for i := range 256 {
			c := h[i]
			h[i] = sum
			sum += c
		}
	}

	if diffDepth != 0 {
		hDepth := [4]*[256]uint32{&hDepth0, &hDepth1, &hDepth2, &hDepth3}
		for pass := uint(0); pass < 4; pass++ {
			shift := pass * 8
			if (diffDepth>>shift)&0xff == 0 {
				continue
			}
			h := hDepth[pass]
			prefixSum(h)
			for i := range src {
				e := src[i]
				b := byte(e.depth >> shift)
				pos := h[b]
				h[b] = pos + 1
				dst[pos] = e
			}
			src, dst = dst, src
		}
	}
	if diffSub != 0 {
		for shift := uint(0); shift < 64; shift += 8 {
			if (diffSub>>shift)&0xff == 0 {
				continue
			}
			var h *[256]uint32
			switch shift {
			case 0:
				h = &hSub0
			case 32:
				h = &hSub4
			case 40:
				h = &hSub5
			default:
				clear(counts[:])
				for i := range src {
					counts[byte(src[i].sub>>shift)]++
				}
				h = &counts
			}
			prefixSum(h)
			for i := range src {
				e := src[i]
				b := byte(e.sub >> shift)
				pos := h[b]
				h[b] = pos + 1
				dst[pos] = e
			}
			src, dst = dst, src
		}
	}
	if diffKey != 0 {
		for shift := uint(0); shift < 64; shift += 8 {
			if (diffKey>>shift)&0xff == 0 {
				continue
			}
			var h *[256]uint32
			switch shift {
			case 0:
				h = &hKey0
			case 8:
				h = &hKey1
			case 32:
				h = &hKey4
			case 40:
				h = &hKey5
			default:
				clear(counts[:])
				for i := range src {
					counts[byte(src[i].key>>shift)]++
				}
				h = &counts
			}
			prefixSum(h)
			for i := range src {
				e := src[i]
				b := byte(e.key >> shift)
				pos := h[b]
				h[b] = pos + 1
				dst[pos] = e
			}
			src, dst = dst, src
		}
	}
	if diffOrder != 0 {
		for shift := uint(0); shift < 64; shift += 8 {
			if (diffOrder>>shift)&0xff == 0 {
				continue
			}
			clear(counts[:])
			for i := range src {
				counts[byte((uint64(int64(src[i].order))^(1<<63))>>shift)]++
			}
			prefixSum(&counts)
			for i := range src {
				e := src[i]
				b := byte((uint64(int64(e.order)) ^ (1 << 63)) >> shift)
				pos := counts[b]
				counts[b] = pos + 1
				dst[pos] = e
			}
			src, dst = dst, src
		}
	}
	*scratch = dst

	// Resolve rare exact-(order, key, sub, depth) ties by (ID, idx).
	for i := 0; i < n-1; {
		e := src[i]
		if src[i+1].depth != e.depth || src[i+1].sub != e.sub || src[i+1].key != e.key || src[i+1].order != e.order {
			i++
			continue
		}
		j := i + 2
		for j < n && src[j].depth == e.depth && src[j].sub == e.sub && src[j].key == e.key && src[j].order == e.order {
			j++
		}
		slices.SortFunc(src[i:j], func(a, b queueSortEntry) int {
			if c := cmp.Compare(items[meta[a.idx].itemIdx].ID, items[meta[b.idx].itemIdx].ID); c != 0 {
				return c
			}
			return cmp.Compare(a.idx, b.idx)
		})
		i = j
	}
	return src
}

func radixSortTransparent(entries []queueSortEntry, scratch *[]queueSortEntry, meta []queuedDrawMeta, items []DrawItem) []queueSortEntry {
	n := len(entries)
	if n < 2 {
		return entries
	}
	first := entries[0]
	firstOrder := uint64(int64(first.order)) ^ (1 << 63)
	var diffSub, diffKey, diffOrder uint64
	var (
		hSub0, hSub4               [256]uint32
		hKey0, hKey4, hKey5, hKey6 [256]uint32
		hKey7                      [256]uint32
	)
	for i := range entries {
		e := entries[i]
		diffSub |= e.sub ^ first.sub
		diffKey |= e.key ^ first.key
		diffOrder |= (uint64(int64(e.order)) ^ (1 << 63)) ^ firstOrder
		hSub0[byte(e.sub)]++
		hSub4[byte(e.sub>>32)]++
		hKey0[byte(e.key)]++
		hKey4[byte(e.key>>32)]++
		hKey5[byte(e.key>>40)]++
		hKey6[byte(e.key>>48)]++
		hKey7[byte(e.key>>56)]++
	}
	if cap(*scratch) < n {
		*scratch = make([]queueSortEntry, n)
	}
	src := entries
	dst := (*scratch)[:n]
	var counts [256]uint32

	prefixSum := func(h *[256]uint32) {
		var sum uint32
		for i := range 256 {
			c := h[i]
			h[i] = sum
			sum += c
		}
	}

	if diffSub != 0 {
		for shift := uint(0); shift < 64; shift += 8 {
			if (diffSub>>shift)&0xff == 0 {
				continue
			}
			var h *[256]uint32
			switch shift {
			case 0:
				h = &hSub0
			case 32:
				h = &hSub4
			default:
				clear(counts[:])
				for i := range src {
					counts[byte(src[i].sub>>shift)]++
				}
				h = &counts
			}
			prefixSum(h)
			for i := range src {
				e := src[i]
				b := byte(e.sub >> shift)
				pos := h[b]
				h[b] = pos + 1
				dst[pos] = e
			}
			src, dst = dst, src
		}
	}
	if diffKey != 0 {
		for shift := uint(0); shift < 64; shift += 8 {
			if (diffKey>>shift)&0xff == 0 {
				continue
			}
			var h *[256]uint32
			switch shift {
			case 0:
				h = &hKey0
			case 32:
				h = &hKey4
			case 40:
				h = &hKey5
			case 48:
				h = &hKey6
			case 56:
				h = &hKey7
			default:
				clear(counts[:])
				for i := range src {
					counts[byte(src[i].key>>shift)]++
				}
				h = &counts
			}
			prefixSum(h)
			for i := range src {
				e := src[i]
				b := byte(e.key >> shift)
				pos := h[b]
				h[b] = pos + 1
				dst[pos] = e
			}
			src, dst = dst, src
		}
	}
	if diffOrder != 0 {
		for shift := uint(0); shift < 64; shift += 8 {
			if (diffOrder>>shift)&0xff == 0 {
				continue
			}
			clear(counts[:])
			for i := range src {
				counts[byte((uint64(int64(src[i].order))^(1<<63))>>shift)]++
			}
			prefixSum(&counts)
			for i := range src {
				e := src[i]
				b := byte((uint64(int64(e.order)) ^ (1 << 63)) >> shift)
				pos := counts[b]
				counts[b] = pos + 1
				dst[pos] = e
			}
			src, dst = dst, src
		}
	}
	*scratch = dst

	// Resolve rare exact-(order, key, sub) ties by (ID, idx).
	for i := 0; i < n-1; {
		e := src[i]
		if src[i+1].sub != e.sub || src[i+1].key != e.key || src[i+1].order != e.order {
			i++
			continue
		}
		j := i + 2
		for j < n && src[j].sub == e.sub && src[j].key == e.key && src[j].order == e.order {
			j++
		}
		slices.SortFunc(src[i:j], func(a, b queueSortEntry) int {
			if c := cmp.Compare(items[meta[a.idx].itemIdx].ID, items[meta[b.idx].itemIdx].ID); c != 0 {
				return c
			}
			return cmp.Compare(a.idx, b.idx)
		})
		i = j
	}
	return src
}

func float32SortKeyAsc(f float32) uint32 {
	if f != f {
		// NaN sorts before all finite and infinite values, matching cmp.Compare.
		return 0
	}
	if f == 0 {
		f = 0
	}
	u := math.Float32bits(f)
	if u&(1<<31) != 0 {
		return ^u
	}
	return u ^ (1 << 31)
}

func float32SortKeyDesc(f float32) uint32 {
	if f != f {
		return 0xffffffff
	}
	if f == 0 {
		f = 0
	}
	u := math.Float32bits(f)
	if u&(1<<31) != 0 {
		u = ^u
	} else {
		u ^= 1 << 31
	}
	return ^u
}

// ResetLODHistory clears cached per-ID LOD indices used for hysteresis.
func (q *Queue) ResetLODHistory() {
	clear(q.prevLOD)
	q.lodSlots = q.lodSlots[:0]
}

// ResetVisibilityHistory clears cached per-ID visibility-range hysteresis and
// last-frame [Queue.Visible] state.
func (q *Queue) ResetVisibilityHistory() {
	clear(q.prevRangeVisible)
	q.rangeSlots = q.rangeSlots[:0]
	q.visibleIDList = q.visibleIDList[:0]
	q.visibleMapBuilt = false
	clear(q.visibleIDs)
}

// Visible reports whether the non-zero DrawItem ID passed culling (layer,
// shadow mode, frustum, occlusion, and visibility range) on the most recent
// [Queue.Build] or [Queue.BuildWithOcclusion] call (#1370).
func (q *Queue) Visible(id uint64) bool {
	if q == nil || id == 0 {
		return false
	}
	if !q.visibleMapBuilt {
		if len(q.visibleIDList) == 0 {
			return false
		}
		if q.visibleIDs == nil {
			q.visibleIDs = make(map[uint64]struct{}, len(q.visibleIDList))
		} else {
			clear(q.visibleIDs)
		}
		for _, vid := range q.visibleIDList {
			q.visibleIDs[vid] = struct{}{}
		}
		q.visibleMapBuilt = true
	}
	_, ok := q.visibleIDs[id]
	return ok
}

// BuildShadowCasters filters items for a shadow pass with light frustum
// lightViewProj and caster layer mask shadowMask (0 meaning all layers),
// skipping [ShadowOff] items, items hidden at their finest LOD level and
// layers excluded by shadowMask, and returns the visible casters in reusable
// internal storage (0 steady-state allocs).
func (q *Queue) BuildShadowCasters(lightViewProj math3d.Mat4, shadowMask uint32, items []DrawItem) []ResolvedDraw {
	q.shadowCasters = q.shadowCasters[:0]
	frustum := newFrustumCuller(lightViewProj)
	effMask := EffectiveLightMask(shadowMask)
	for i := range items {
		item := &items[i]
		if !item.Shadow.CastsShadow() || len(item.LODs) > 0 && item.LODs[0].Hidden {
			continue
		}
		layer := item.EffectiveLayer()
		shadowLayer := item.EffectiveShadowLayer()
		if shadowLayer&effMask == 0 {
			continue
		}
		bounds := item.WorldBounds
		if item.ExtraCullMargin > 0 {
			bounds = expandedCullBounds(bounds, item.ExtraCullMargin)
		}
		if !item.SkipFrustumCull && !frustum.intersectsAABB(bounds) {
			continue
		}
		q.shadowCasters = append(q.shadowCasters, ResolvedDraw{
			ID:              item.ID,
			MeshID:          item.MeshID,
			MaterialID:      item.MaterialID,
			PipelineID:      item.PipelineID,
			Blend:           item.Blend,
			Shadow:          item.Shadow,
			NoReceiveShadow: item.NoReceiveShadow,
			Layer:           layer,
			LightMask:       item.EffectiveLightLayer(),
			ShadowMask:      shadowLayer,
			RenderOrder:     item.RenderOrder,
			Fade:            1,
			LODIndex:        -1,
			Transform:       item.Transform,
			Triangles:       item.Triangles,
			Vertices:        item.Vertices,
		})
	}
	return q.shadowCasters
}

func expandedCullBounds(b math3d.AABB, extraMargin float32) math3d.AABB {
	if b.Empty() || !finite(extraMargin) || extraMargin <= 0 {
		return b
	}
	pad := math3d.Vec3{X: extraMargin, Y: extraMargin, Z: extraMargin}
	return math3d.AABB{
		Min: b.Min.Sub(pad),
		Max: b.Max.Add(pad),
	}
}

// Build culls items against the frustum of viewProj (and against [Queue.Occluder]
// when non-nil), selects active LODs, sorts opaque and transparent queues,
// builds instanced batches, and computes exact [RenderStats].
func (q *Queue) Build(viewProj math3d.Mat4, camPos math3d.Vec3, items []DrawItem) RenderPlan {
	return q.BuildWithOcclusion(viewProj, camPos, items, q.Occluder)
}

// BuildWithOcclusion performs the same culling, LOD selection, sorting, and
// batching pipeline as [Queue.Build] using the provided [OcclusionBuffer]
// (which may be nil to disable occlusion culling). Items that pass frustum
// culling but fail [OcclusionBuffer.TestAABB] are skipped and counted in both
// [RenderStats.Occluded] and [RenderStats.CulledItems].
func (q *Queue) BuildWithOcclusion(viewProj math3d.Mat4, camPos math3d.Vec3, items []DrawItem, occluder *OcclusionBuffer) RenderPlan {
	return q.BuildWithLODViewProj(viewProj, viewProj, camPos, items, occluder)
}

// BuildWithLODViewProj is [Queue.BuildWithOcclusion] with LOD selection measuring screen coverage through lodViewProj instead of viewProj. A camera rendering a projection region culls, occludes and sorts with its region matrix ([scene3d.Camera.ViewProj]) and passes its full-frame matrix ([scene3d.Camera.FullViewProj]) as lodViewProj, so the region draws the same LOD levels as the full frame.
func (q *Queue) BuildWithLODViewProj(viewProj, lodViewProj math3d.Mat4, camPos math3d.Vec3, items []DrawItem, occluder *OcclusionBuffer) RenderPlan {
	q.opaque = q.opaque[:0]
	q.opaqueRaw = q.opaqueRaw[:0]
	q.opaqueMeta = q.opaqueMeta[:0]
	q.opaqueSort = q.opaqueSort[:0]
	q.transparent = q.transparent[:0]
	q.transparentRaw = q.transparentRaw[:0]
	q.transparentMeta = q.transparentMeta[:0]
	q.transparentSort = q.transparentSort[:0]
	q.batches = q.batches[:0]
	q.transforms = q.transforms[:0]
	q.visibleIDList = q.visibleIDList[:0]
	q.visibleMapBuilt = false

	q.lodGen++
	if q.lodGen == 0 {
		for i := range q.lodSlots {
			q.lodSlots[i].gen = 0
		}
		q.lodGen = 1
	}
	lodGen := q.lodGen
	lodSeenCount := 0

	q.rangeGen++
	if q.rangeGen == 0 {
		for i := range q.rangeSlots {
			q.rangeSlots[i].gen = 0
		}
		q.rangeGen = 1
	}
	rangeGen := q.rangeGen
	rangeSeenCount := 0

	// Always use the [-1, 1] extraction: it is correct for NO projections and
	// conservative for ZO ones, while the [0, 1] extraction silently culls the
	// near half of an NO projection (#546).
	frustum := newFrustumCuller(viewProj)
	layerMask := EffectiveLightMask(q.LayerMask)
	occActive := occluder != nil && occluder.prepareForView(&viewProj)

	summary := ResourceSummary()
	texBytes := q.TextureBytes
	bufBytes := q.BufferBytes
	if texBytes == 0 && bufBytes == 0 {
		texBytes, bufBytes = summary.TextureBytes, summary.BufferBytes
	}
	stats := RenderStats{
		TotalItems:    len(items),
		TextureBytes:  texBytes,
		BufferBytes:   bufBytes,
		TextureCount:  summary.TextureCount,
		BufferCount:   summary.BufferCount,
		PipelineCount: summary.PipelineCount,
	}

	customOpaque := q.OpaqueSort != nil
	customTrans := q.TransparentSort != nil
	opaqueRaw := q.opaqueRaw
	opaqueMeta := q.opaqueMeta
	opaqueSort := q.opaqueSort
	transparentRaw := q.transparentRaw
	transparentMeta := q.transparentMeta
	transparentSort := q.transparentSort
	visibleIDList := q.visibleIDList
	var lodScaleY float32
	hasLODScaleY := false

	for i := range items {
		item := &items[i]
		if !item.Shadow.DrawsMain() {
			stats.CulledItems++
			continue
		}
		layer := item.EffectiveLayer()
		if layer&layerMask == 0 {
			stats.CulledItems++
			continue
		}

		cullBounds := item.WorldBounds
		if item.ExtraCullMargin > 0 {
			cullBounds = expandedCullBounds(cullBounds, item.ExtraCullMargin)
		}
		if !item.SkipFrustumCull && !frustum.intersectsAABB(cullBounds) {
			stats.CulledItems++
			continue
		}
		if occActive && !item.SkipFrustumCull && !item.SkipOcclusion && !occluder.testAABBPrepared(cullBounds, &viewProj) {
			stats.CulledItems++
			stats.Occluded++
			continue
		}

		var center math3d.Vec3
		boundsEmpty := item.SkipFrustumCull && item.WorldBounds.Empty()
		if boundsEmpty {
			center = math3d.Vec3{X: item.Transform[12], Y: item.Transform[13], Z: item.Transform[14]}
			if !center.IsFinite() {
				center = math3d.Vec3Zero()
			}
		} else {
			center = math3d.Vec3{
				X: (item.WorldBounds.Min.X + item.WorldBounds.Max.X) * 0.5,
				Y: (item.WorldBounds.Min.Y + item.WorldBounds.Max.Y) * 0.5,
				Z: (item.WorldBounds.Min.Z + item.WorldBounds.Max.Z) * 0.5,
			}
		}
		dx := center.X - camPos.X
		dy := center.Y - camPos.Y
		dz := center.Z - camPos.Z
		distSq := dx*dx + dy*dy + dz*dz
		dist := float32(-1)

		fade := float32(1)
		fadeInverted := false
		if (item.Visibility.Begin != 0 || item.Visibility.End != 0 || item.Visibility.BeginMargin != 0 || item.Visibility.EndMargin != 0) && item.Visibility.Active() {
			dist = float32(math.Sqrt(float64(distSq)))
			wasVisible := false
			trackHysteresis := item.ID != 0 && item.Visibility.Fade == VisibilityFadeDisabled && (item.Visibility.BeginMargin > 0 || item.Visibility.EndMargin > 0)
			rangeSlotIdx := -1
			if trackHysteresis && q.prevRangeVisible != nil {
				if idx, ok := q.prevRangeVisible[item.ID]; ok {
					rangeSlotIdx = idx
					wasVisible = q.rangeSlots[idx].visible
				}
			}
			beginDist, endDist := dist, dist
			if o := &item.VisibilityOrigins; o.Set {
				beginDist = float32(math.Sqrt(float64(o.Begin.DistSq(camPos))))
				endDist = float32(math.Sqrt(float64(o.End.DistSq(camPos))))
			}
			visOK, f, inv := item.Visibility.EvaluateBands(beginDist, endDist, wasVisible)
			if trackHysteresis {
				if rangeSlotIdx >= 0 {
					slot := &q.rangeSlots[rangeSlotIdx]
					slot.visible = visOK
					if slot.gen != rangeGen {
						slot.gen = rangeGen
						rangeSeenCount++
					}
				} else {
					if q.prevRangeVisible == nil {
						q.prevRangeVisible = make(map[uint64]int)
					}
					idx := len(q.rangeSlots)
					q.prevRangeVisible[item.ID] = idx
					q.rangeSlots = append(q.rangeSlots, rangeHistorySlot{id: item.ID, visible: visOK, gen: rangeGen})
					rangeSeenCount++
				}
			}
			if !visOK {
				stats.CulledItems++
				continue
			}
			fade, fadeInverted = f, inv
		}

		meshID := item.MeshID
		tris := item.Triangles
		verts := item.Vertices
		lodIdx := -1
		primaryFade := fade
		secondaryIdx := -1
		var secondaryFade float32
		if len(item.LODs) > 0 {
			if dist < 0 {
				dist = float32(math.Sqrt(float64(distSq)))
			}
			var screenRatio float32
			if !boundsEmpty {
				if !hasLODScaleY {
					lodScaleY = lodViewProj.Row(1).XYZ().Len()
					hasLODScaleY = true
				}
				screenRatio = projectScreenRatioWithScaleY(item.WorldBounds, lodViewProj, lodScaleY)
			}
			prev := -1
			lodSlotIdx := -1
			trackLOD := q.LODHysteresis > 0 && item.ID != 0
			if trackLOD && q.prevLOD != nil {
				if idx, ok := q.prevLOD[item.ID]; ok {
					lodSlotIdx = idx
					prev = q.lodSlots[idx].lod
				}
			}
			sel := SelectLODCrossFade(item.LODs, dist, screenRatio, q.LODHysteresis, q.LODCrossFade, prev)
			lodIdx = sel.PrimaryIndex
			if lodIdx >= 0 {
				lv := item.LODs[lodIdx]
				meshID = lv.MeshID
				// A level may override only one count; keep the item's other
				// count rather than reporting zero (#546).
				if lv.Triangles > 0 {
					tris = lv.Triangles
				}
				if lv.Vertices > 0 {
					verts = lv.Vertices
				}
				if sel.CrossFading() {
					// Multiplying VisibilityRange fade v by (1-t) (!invert) and t (invert)
					// keeps the two Bayer pixel subsets strictly disjoint (v*(1-t) <= 1 - v*t)
					// with combined pixel coverage equal to v (1.0 with zero holes when v == 1).
					// The LOD pair's own complementary patterns take the place of an inverted VisibilityRange fade (#4086).
					primaryFade = fade * sel.PrimaryFade
					secondaryIdx = sel.SecondaryIndex
					secondaryFade = fade * sel.SecondaryFade
					fadeInverted = false
				}
				if trackLOD {
					if lodSlotIdx >= 0 {
						slot := &q.lodSlots[lodSlotIdx]
						slot.lod = lodIdx
						if slot.gen != lodGen {
							slot.gen = lodGen
							lodSeenCount++
						}
					} else {
						if q.prevLOD == nil {
							q.prevLOD = make(map[uint64]int)
						}
						idx := len(q.lodSlots)
						q.prevLOD[item.ID] = idx
						q.lodSlots = append(q.lodSlots, lodHistorySlot{id: item.ID, lod: lodIdx, gen: lodGen})
						lodSeenCount++
					}
				}
				// The level history is kept above, so the item comes back with hysteresis when a finer level is selected again.
				if lv.Hidden {
					// Cross-fading into a level the item draws, it draws only that level's share: the item drawing the hidden level, another part's record, draws the other share.
					if secondaryIdx < 0 || secondaryFade <= 0 || item.LODs[secondaryIdx].Hidden {
						stats.CulledItems++
						continue
					}
					primaryFade = 0
				}
			}
		}

		clipZ := viewProj[2]*center.X + viewProj[6]*center.Y + viewProj[10]*center.Z + viewProj[14]
		clipW := viewProj[3]*center.X + viewProj[7]*center.Y + viewProj[11]*center.Z + viewProj[15]
		sortDepth := clipZ
		if math.Float32frombits(math.Float32bits(clipW)&0x7fffffff) > 1e-9 {
			sortDepth /= clipW
		}

		if item.ID != 0 {
			visibleIDList = append(visibleIDList, item.ID)
		}
		stats.VisibleItems++

		if primaryFade > 0 {
			stats.Triangles += uint64(tris)
			stats.Vertices += uint64(verts)
			if item.Blend == BlendAlphaBlend {
				if customTrans {
					idx := uint32(len(transparentRaw))
					transparentRaw = append(transparentRaw, ResolvedDraw{
						ID:              item.ID,
						MeshID:          meshID,
						MaterialID:      item.MaterialID,
						PipelineID:      item.PipelineID,
						Blend:           item.Blend,
						Shadow:          item.Shadow,
						NoReceiveShadow: item.NoReceiveShadow,
						Layer:           layer,
						LightMask:       item.EffectiveLightLayer(),
						ShadowMask:      item.EffectiveShadowLayer(),
						RenderOrder:     item.RenderOrder,
						Fade:            primaryFade,
						InvertDither:    fadeInverted,
						LODIndex:        lodIdx,
						Transform:       item.Transform,
						DistanceSq:      distSq,
						SortDepth:       sortDepth,
						Triangles:       tris,
						Vertices:        verts,
					})
					transparentSort = append(transparentSort, queueSortEntry{idx: idx})
				} else {
					var flags uint8
					if fadeInverted {
						flags = queuedFlagInvertDither
					}
					idx := uint32(len(transparentMeta))
					transparentMeta = append(transparentMeta, queuedDrawMeta{
						itemIdx:   uint32(i),
						meshID:    meshID,
						tris:      tris,
						verts:     verts,
						fade:      primaryFade,
						distSq:    distSq,
						sortDepth: sortDepth,
						lodIdx:    int32(lodIdx),
						flags:     flags,
					})
					transparentSort = append(transparentSort, queueSortEntry{
						order: item.RenderOrder,
						key:   uint64(float32SortKeyDesc(sortDepth))<<32 | uint64(item.PipelineID),
						sub:   uint64(item.MaterialID)<<32 | uint64(meshID),
						idx:   idx,
					})
				}
			} else {
				if customOpaque {
					idx := uint32(len(opaqueRaw))
					opaqueRaw = append(opaqueRaw, ResolvedDraw{
						ID:              item.ID,
						MeshID:          meshID,
						MaterialID:      item.MaterialID,
						PipelineID:      item.PipelineID,
						Blend:           item.Blend,
						Shadow:          item.Shadow,
						NoReceiveShadow: item.NoReceiveShadow,
						Layer:           layer,
						LightMask:       item.EffectiveLightLayer(),
						ShadowMask:      item.EffectiveShadowLayer(),
						RenderOrder:     item.RenderOrder,
						Fade:            primaryFade,
						InvertDither:    fadeInverted,
						LODIndex:        lodIdx,
						Transform:       item.Transform,
						DistanceSq:      distSq,
						SortDepth:       sortDepth,
						Triangles:       tris,
						Vertices:        verts,
					})
					opaqueSort = append(opaqueSort, queueSortEntry{idx: idx})
				} else {
					var flags uint8
					if fadeInverted {
						flags = queuedFlagInvertDither
					}
					idx := uint32(len(opaqueMeta))
					opaqueMeta = append(opaqueMeta, queuedDrawMeta{
						itemIdx:   uint32(i),
						meshID:    meshID,
						tris:      tris,
						verts:     verts,
						fade:      primaryFade,
						distSq:    distSq,
						sortDepth: sortDepth,
						lodIdx:    int32(lodIdx),
						flags:     flags,
					})
					opaqueSort = append(opaqueSort, queueSortEntry{
						order: item.RenderOrder,
						key:   uint64(item.PipelineID)<<32 | uint64(item.MaterialID),
						sub:   uint64(meshID)<<32 | uint64(item.Blend),
						depth: float32SortKeyAsc(sortDepth),
						idx:   idx,
					})
				}
			}
		}
		if secondaryIdx >= 0 && secondaryFade > 0 && !item.LODs[secondaryIdx].Hidden {
			secLv := item.LODs[secondaryIdx]
			secTris := item.Triangles
			secVerts := item.Vertices
			if secLv.Triangles > 0 {
				secTris = secLv.Triangles
			}
			if secLv.Vertices > 0 {
				secVerts = secLv.Vertices
			}
			stats.Triangles += uint64(secTris)
			stats.Vertices += uint64(secVerts)
			if item.Blend == BlendAlphaBlend {
				if customTrans {
					idx := uint32(len(transparentRaw))
					transparentRaw = append(transparentRaw, ResolvedDraw{
						ID:              item.ID,
						MeshID:          secLv.MeshID,
						MaterialID:      item.MaterialID,
						PipelineID:      item.PipelineID,
						Blend:           item.Blend,
						Shadow:          item.Shadow,
						NoReceiveShadow: item.NoReceiveShadow,
						Layer:           layer,
						LightMask:       item.EffectiveLightLayer(),
						ShadowMask:      item.EffectiveShadowLayer(),
						RenderOrder:     item.RenderOrder,
						Fade:            secondaryFade,
						InvertDither:    true,
						LODSecondary:    true,
						LODIndex:        secondaryIdx,
						Transform:       item.Transform,
						DistanceSq:      distSq,
						SortDepth:       sortDepth,
						Triangles:       secTris,
						Vertices:        secVerts,
					})
					transparentSort = append(transparentSort, queueSortEntry{idx: idx})
				} else {
					idx := uint32(len(transparentMeta))
					transparentMeta = append(transparentMeta, queuedDrawMeta{
						itemIdx:   uint32(i),
						meshID:    secLv.MeshID,
						tris:      secTris,
						verts:     secVerts,
						fade:      secondaryFade,
						distSq:    distSq,
						sortDepth: sortDepth,
						lodIdx:    int32(secondaryIdx),
						flags:     queuedFlagInvertDither | queuedFlagLODSecondary,
					})
					transparentSort = append(transparentSort, queueSortEntry{
						order: item.RenderOrder,
						key:   uint64(float32SortKeyDesc(sortDepth))<<32 | uint64(item.PipelineID),
						sub:   uint64(item.MaterialID)<<32 | uint64(secLv.MeshID),
						idx:   idx,
					})
				}
			} else {
				if customOpaque {
					idx := uint32(len(opaqueRaw))
					opaqueRaw = append(opaqueRaw, ResolvedDraw{
						ID:              item.ID,
						MeshID:          secLv.MeshID,
						MaterialID:      item.MaterialID,
						PipelineID:      item.PipelineID,
						Blend:           item.Blend,
						Shadow:          item.Shadow,
						NoReceiveShadow: item.NoReceiveShadow,
						Layer:           layer,
						LightMask:       item.EffectiveLightLayer(),
						ShadowMask:      item.EffectiveShadowLayer(),
						RenderOrder:     item.RenderOrder,
						Fade:            secondaryFade,
						InvertDither:    true,
						LODSecondary:    true,
						LODIndex:        secondaryIdx,
						Transform:       item.Transform,
						DistanceSq:      distSq,
						SortDepth:       sortDepth,
						Triangles:       secTris,
						Vertices:        secVerts,
					})
					opaqueSort = append(opaqueSort, queueSortEntry{idx: idx})
				} else {
					idx := uint32(len(opaqueMeta))
					opaqueMeta = append(opaqueMeta, queuedDrawMeta{
						itemIdx:   uint32(i),
						meshID:    secLv.MeshID,
						tris:      secTris,
						verts:     secVerts,
						fade:      secondaryFade,
						distSq:    distSq,
						sortDepth: sortDepth,
						lodIdx:    int32(secondaryIdx),
						flags:     queuedFlagInvertDither | queuedFlagLODSecondary,
					})
					opaqueSort = append(opaqueSort, queueSortEntry{
						order: item.RenderOrder,
						key:   uint64(item.PipelineID)<<32 | uint64(item.MaterialID),
						sub:   uint64(secLv.MeshID)<<32 | uint64(item.Blend),
						depth: float32SortKeyAsc(sortDepth),
						idx:   idx,
					})
				}
			}
		}
	}

	q.opaqueRaw = opaqueRaw
	q.opaqueMeta = opaqueMeta
	q.opaqueSort = opaqueSort
	q.transparentRaw = transparentRaw
	q.transparentMeta = transparentMeta
	q.transparentSort = transparentSort
	q.visibleIDList = visibleIDList

	// Sort compact (order, key, sub, depth, idx) entries instead of swapping 160-byte ResolvedDraw structs directly.
	// Final tie-break on submission index preserves stable ordering (#546).
	if opaqueCmp := q.OpaqueSort; opaqueCmp != nil {
		slices.SortFunc(q.opaqueSort, func(a, b queueSortEntry) int {
			if c := opaqueCmp(opaqueRaw[a.idx], opaqueRaw[b.idx]); c != 0 {
				return c
			}
			return cmp.Compare(a.idx, b.idx)
		})
	} else if len(q.opaqueSort) >= queueRadixThreshold {
		q.opaqueSort = radixSortOpaque(q.opaqueSort, &q.opaqueScratch, opaqueMeta, items)
	} else {
		slices.SortFunc(q.opaqueSort, func(a, b queueSortEntry) int {
			if a.order != b.order {
				if a.order < b.order {
					return -1
				}
				return 1
			}
			if a.key != b.key {
				if a.key < b.key {
					return -1
				}
				return 1
			}
			if a.sub != b.sub {
				if a.sub < b.sub {
					return -1
				}
				return 1
			}
			if a.depth != b.depth {
				if a.depth < b.depth {
					return -1
				}
				return 1
			}
			if c := cmp.Compare(items[opaqueMeta[a.idx].itemIdx].ID, items[opaqueMeta[b.idx].itemIdx].ID); c != 0 {
				return c
			}
			return cmp.Compare(a.idx, b.idx)
		})
	}

	if transCmp := q.TransparentSort; transCmp != nil {
		slices.SortFunc(q.transparentSort, func(a, b queueSortEntry) int {
			if c := transCmp(transparentRaw[a.idx], transparentRaw[b.idx]); c != 0 {
				return c
			}
			return cmp.Compare(a.idx, b.idx)
		})
	} else if len(q.transparentSort) >= queueRadixThreshold {
		q.transparentSort = radixSortTransparent(q.transparentSort, &q.transScratch, transparentMeta, items)
	} else {
		slices.SortFunc(q.transparentSort, func(a, b queueSortEntry) int {
			if a.order != b.order {
				if a.order < b.order {
					return -1
				}
				return 1
			}
			if a.key != b.key {
				if a.key < b.key {
					return -1
				}
				return 1
			}
			if a.sub != b.sub {
				if a.sub < b.sub {
					return -1
				}
				return 1
			}
			if c := cmp.Compare(items[transparentMeta[a.idx].itemIdx].ID, items[transparentMeta[b.idx].itemIdx].ID); c != 0 {
				return c
			}
			return cmp.Compare(a.idx, b.idx)
		})
	}

	// Gather sorted opaque draws, contiguous transform buffer, InstanceBatches,
	// and exact pipeline/material state switches in one cache-friendly pass so
	// batch subslices never alias a reallocated backing array (#246).
	nOpaque := len(q.opaqueSort)
	if cap(q.opaque) < nOpaque {
		q.opaque = make([]ResolvedDraw, nOpaque)
	} else {
		q.opaque = q.opaque[:nOpaque]
	}
	if cap(q.transforms) < nOpaque {
		q.transforms = make([]math3d.Mat4, nOpaque)
	} else {
		q.transforms = q.transforms[:nOpaque]
	}

	var (
		hasState bool
		curPipe  uint32
		curMat   uint32
	)
	if nOpaque > 0 {
		opaque := q.opaque
		transforms := q.transforms
		batches := q.batches
		disableInst := q.DisableInstancing
		if customOpaque {
			d0 := &opaqueRaw[q.opaqueSort[0].idx]
			opaque[0] = *d0
			transforms[0] = d0.Transform
			batchStart := 0
			batchFirst := &opaque[0]
			for i := 1; i < nOpaque; i++ {
				d := &opaqueRaw[q.opaqueSort[i].idx]
				opaque[i] = *d
				transforms[i] = d.Transform
				if disableInst || !canInstanceTogetherResolved(batchFirst, &opaque[i]) {
					batches = append(batches, InstanceBatch{
						RenderOrder: batchFirst.RenderOrder,
						PipelineID:  batchFirst.PipelineID,
						MaterialID:  batchFirst.MaterialID,
						MeshID:      batchFirst.MeshID,
						Blend:       batchFirst.Blend,
						Transforms:  transforms[batchStart:i:i],
						Triangles:   batchFirst.Triangles,
						Vertices:    batchFirst.Vertices,
					})
					if !hasState {
						hasState = true
						curPipe = batchFirst.PipelineID
						curMat = batchFirst.MaterialID
					} else {
						if batchFirst.PipelineID != curPipe {
							stats.PipelineSwitches++
							curPipe = batchFirst.PipelineID
						}
						if batchFirst.MaterialID != curMat {
							stats.MaterialSwitches++
							curMat = batchFirst.MaterialID
						}
					}
					batchStart = i
					batchFirst = &opaque[i]
				}
			}
			batches = append(batches, InstanceBatch{
				RenderOrder: batchFirst.RenderOrder,
				PipelineID:  batchFirst.PipelineID,
				MaterialID:  batchFirst.MaterialID,
				MeshID:      batchFirst.MeshID,
				Blend:       batchFirst.Blend,
				Transforms:  transforms[batchStart:nOpaque:nOpaque],
				Triangles:   batchFirst.Triangles,
				Vertices:    batchFirst.Vertices,
			})
			if !hasState {
				hasState = true
				curPipe = batchFirst.PipelineID
				curMat = batchFirst.MaterialID
			} else {
				if batchFirst.PipelineID != curPipe {
					stats.PipelineSwitches++
					curPipe = batchFirst.PipelineID
				}
				if batchFirst.MaterialID != curMat {
					stats.MaterialSwitches++
					curMat = batchFirst.MaterialID
				}
			}
		} else {
			materializeDraw(&opaque[0], &items[opaqueMeta[q.opaqueSort[0].idx].itemIdx], &opaqueMeta[q.opaqueSort[0].idx])
			transforms[0] = opaque[0].Transform
			batchStart := 0
			batchFirst := &opaque[0]
			for i := 1; i < nOpaque; i++ {
				m := &opaqueMeta[q.opaqueSort[i].idx]
				d := &opaque[i]
				materializeDraw(d, &items[m.itemIdx], m)
				transforms[i] = d.Transform
				if disableInst || !canInstanceTogetherResolved(batchFirst, d) {
					batches = append(batches, InstanceBatch{
						RenderOrder: batchFirst.RenderOrder,
						PipelineID:  batchFirst.PipelineID,
						MaterialID:  batchFirst.MaterialID,
						MeshID:      batchFirst.MeshID,
						Blend:       batchFirst.Blend,
						Transforms:  transforms[batchStart:i:i],
						Triangles:   batchFirst.Triangles,
						Vertices:    batchFirst.Vertices,
					})
					if !hasState {
						hasState = true
						curPipe = batchFirst.PipelineID
						curMat = batchFirst.MaterialID
					} else {
						if batchFirst.PipelineID != curPipe {
							stats.PipelineSwitches++
							curPipe = batchFirst.PipelineID
						}
						if batchFirst.MaterialID != curMat {
							stats.MaterialSwitches++
							curMat = batchFirst.MaterialID
						}
					}
					batchStart = i
					batchFirst = d
				}
			}
			batches = append(batches, InstanceBatch{
				RenderOrder: batchFirst.RenderOrder,
				PipelineID:  batchFirst.PipelineID,
				MaterialID:  batchFirst.MaterialID,
				MeshID:      batchFirst.MeshID,
				Blend:       batchFirst.Blend,
				Transforms:  transforms[batchStart:nOpaque:nOpaque],
				Triangles:   batchFirst.Triangles,
				Vertices:    batchFirst.Vertices,
			})
			if !hasState {
				hasState = true
				curPipe = batchFirst.PipelineID
				curMat = batchFirst.MaterialID
			} else {
				if batchFirst.PipelineID != curPipe {
					stats.PipelineSwitches++
					curPipe = batchFirst.PipelineID
				}
				if batchFirst.MaterialID != curMat {
					stats.MaterialSwitches++
					curMat = batchFirst.MaterialID
				}
			}
		}
		q.batches = batches
	}

	nTrans := len(q.transparentSort)
	if cap(q.transparent) < nTrans {
		q.transparent = make([]ResolvedDraw, nTrans)
	} else {
		q.transparent = q.transparent[:nTrans]
	}
	transparent := q.transparent
	if customTrans {
		for i, e := range q.transparentSort {
			d := &transparentRaw[e.idx]
			transparent[i] = *d
			if !hasState {
				hasState = true
				curPipe = d.PipelineID
				curMat = d.MaterialID
			} else {
				if d.PipelineID != curPipe {
					stats.PipelineSwitches++
					curPipe = d.PipelineID
				}
				if d.MaterialID != curMat {
					stats.MaterialSwitches++
					curMat = d.MaterialID
				}
			}
		}
	} else {
		for i, e := range q.transparentSort {
			m := &transparentMeta[e.idx]
			d := &transparent[i]
			materializeDraw(d, &items[m.itemIdx], m)
			if !hasState {
				hasState = true
				curPipe = d.PipelineID
				curMat = d.MaterialID
			} else {
				if d.PipelineID != curPipe {
					stats.PipelineSwitches++
					curPipe = d.PipelineID
				}
				if d.MaterialID != curMat {
					stats.MaterialSwitches++
					curMat = d.MaterialID
				}
			}
		}
	}

	// Hysteresis history only serves IDs still submitted; evict the rest so
	// transient IDs do not accumulate (#546). Steady-state frames skip this
	// loop entirely because len(slots) == seenCount.
	if len(q.lodSlots) > lodSeenCount {
		for i := 0; i < len(q.lodSlots); {
			if q.lodSlots[i].gen == lodGen {
				i++
				continue
			}
			delete(q.prevLOD, q.lodSlots[i].id)
			last := len(q.lodSlots) - 1
			if i != last {
				moved := q.lodSlots[last]
				q.lodSlots[i] = moved
				q.prevLOD[moved.id] = i
			}
			q.lodSlots = q.lodSlots[:last]
		}
	}
	if len(q.rangeSlots) > rangeSeenCount {
		for i := 0; i < len(q.rangeSlots); {
			if q.rangeSlots[i].gen == rangeGen {
				i++
				continue
			}
			delete(q.prevRangeVisible, q.rangeSlots[i].id)
			last := len(q.rangeSlots) - 1
			if i != last {
				moved := q.rangeSlots[last]
				q.rangeSlots[i] = moved
				q.prevRangeVisible[moved.id] = i
			}
			q.rangeSlots = q.rangeSlots[:last]
		}
	}

	stats.OpaqueDraws = len(q.opaque)
	stats.TransparentDraws = len(q.transparent)
	stats.InstancedBatches = len(q.batches)
	stats.TotalDrawCalls = stats.InstancedBatches + stats.TransparentDraws

	return RenderPlan{
		Opaque:      q.opaque,
		Batches:     q.batches,
		Transparent: q.transparent,
		Stats:       stats,
	}
}

func materializeDraw(dst *ResolvedDraw, item *DrawItem, m *queuedDrawMeta) {
	layer := EffectiveLayer(item.Layer)
	lightMask := item.LightMask
	if lightMask == 0 {
		lightMask = layer
	}
	shadowMask := item.ShadowMask
	if shadowMask == 0 {
		shadowMask = layer
	}
	*dst = ResolvedDraw{
		ID:              item.ID,
		MeshID:          m.meshID,
		MaterialID:      item.MaterialID,
		PipelineID:      item.PipelineID,
		Blend:           item.Blend,
		Shadow:          item.Shadow,
		NoReceiveShadow: item.NoReceiveShadow,
		Layer:           layer,
		LightMask:       lightMask,
		ShadowMask:      shadowMask,
		RenderOrder:     item.RenderOrder,
		Fade:            m.fade,
		InvertDither:    m.flags&queuedFlagInvertDither != 0,
		LODIndex:        int(m.lodIdx),
		LODSecondary:    m.flags&queuedFlagLODSecondary != 0,
		Transform:       item.Transform,
		DistanceSq:      m.distSq,
		SortDepth:       m.sortDepth,
		Triangles:       m.tris,
		Vertices:        m.verts,
	}
}

func canInstanceTogetherResolved(a, b *ResolvedDraw) bool {
	return a.RenderOrder == b.RenderOrder &&
		a.PipelineID == b.PipelineID &&
		a.MaterialID == b.MaterialID &&
		a.MeshID == b.MeshID &&
		a.Blend == b.Blend &&
		a.Layer == b.Layer &&
		a.LightMask == b.LightMask &&
		a.NoReceiveShadow == b.NoReceiveShadow &&
		a.Fade == b.Fade &&
		a.InvertDither == b.InvertDither
}

// DefaultOpaqueSort compares two opaque/alpha-mask draws using [Queue]'s default
// ordering: ascending RenderOrder, then PipelineID, MaterialID, MeshID, Blend,
// front-to-back SortDepth, and ID. Custom [Queue.OpaqueSort] hooks can call it
// as a fallback tie-breaker.
func DefaultOpaqueSort(a, b ResolvedDraw) int {
	if c := cmp.Compare(a.RenderOrder, b.RenderOrder); c != 0 {
		return c
	}
	if c := cmp.Compare(a.PipelineID, b.PipelineID); c != 0 {
		return c
	}
	if c := cmp.Compare(a.MaterialID, b.MaterialID); c != 0 {
		return c
	}
	if c := cmp.Compare(a.MeshID, b.MeshID); c != 0 {
		return c
	}
	if c := cmp.Compare(a.Blend, b.Blend); c != 0 {
		return c
	}
	if c := cmp.Compare(a.SortDepth, b.SortDepth); c != 0 {
		return c
	}
	return cmp.Compare(a.ID, b.ID)
}

// DefaultTransparentSort compares two alpha-blend draws using [Queue]'s default
// ordering: ascending RenderOrder, then back-to-front SortDepth (larger is
// farther, NaN last), PipelineID, MaterialID, MeshID, and ID. Custom
// [Queue.TransparentSort] hooks can call it as a fallback tie-breaker.
func DefaultTransparentSort(a, b ResolvedDraw) int {
	if c := cmp.Compare(a.RenderOrder, b.RenderOrder); c != 0 {
		return c
	}
	if c := cmp.Compare(float32SortKeyDesc(a.SortDepth), float32SortKeyDesc(b.SortDepth)); c != 0 {
		return c
	}
	if c := cmp.Compare(a.PipelineID, b.PipelineID); c != 0 {
		return c
	}
	if c := cmp.Compare(a.MaterialID, b.MaterialID); c != 0 {
		return c
	}
	if c := cmp.Compare(a.MeshID, b.MeshID); c != 0 {
		return c
	}
	return cmp.Compare(a.ID, b.ID)
}

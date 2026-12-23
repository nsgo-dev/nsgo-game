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
	opaqueSort       []queueSortEntry
	transparent      []ResolvedDraw
	transparentRaw   []ResolvedDraw
	transparentSort  []queueSortEntry
	shadowCasters    []ResolvedDraw
	batches          []InstanceBatch
	transforms       []math3d.Mat4
	prevLOD          map[uint64]int
	lodSeen          map[uint64]struct{}
	prevRangeVisible map[uint64]bool
	rangeSeen        map[uint64]struct{}
	visibleIDs       map[uint64]struct{}
}

type queueSortEntry struct {
	order int
	key   uint64
	sub   uint32
	idx   uint32
}

func float32SortKeyDesc(f float32) uint32 {
	if math.IsNaN(float64(f)) {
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
}

// ResetVisibilityHistory clears cached per-ID visibility-range hysteresis and
// last-frame [Queue.Visible] state.
func (q *Queue) ResetVisibilityHistory() {
	clear(q.prevRangeVisible)
	clear(q.visibleIDs)
}

// Visible reports whether the non-zero DrawItem ID passed culling (layer,
// shadow mode, frustum, occlusion, and visibility range) on the most recent
// [Queue.Build] or [Queue.BuildWithOcclusion] call (#1370).
func (q *Queue) Visible(id uint64) bool {
	if q == nil || id == 0 || q.visibleIDs == nil {
		return false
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
	frustum := math3d.FrustumFromMat4NO(lightViewProj)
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
		bounds := expandedCullBounds(item.WorldBounds, item.ExtraCullMargin)
		if !item.SkipFrustumCull && !frustum.IntersectsAABB(bounds) {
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
	q.opaqueSort = q.opaqueSort[:0]
	q.transparent = q.transparent[:0]
	q.transparentRaw = q.transparentRaw[:0]
	q.transparentSort = q.transparentSort[:0]
	q.batches = q.batches[:0]
	q.transforms = q.transforms[:0]
	if q.lodSeen != nil {
		clear(q.lodSeen)
	}
	if q.rangeSeen != nil {
		clear(q.rangeSeen)
	}
	if q.visibleIDs != nil {
		clear(q.visibleIDs)
	}

	// Always use the [-1, 1] extraction: it is correct for NO projections and
	// conservative for ZO ones, while the [0, 1] extraction silently culls the
	// near half of an NO projection (#546).
	frustum := math3d.FrustumFromMat4NO(viewProj)
	layerMask := EffectiveLightMask(q.LayerMask)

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

		cullBounds := expandedCullBounds(item.WorldBounds, item.ExtraCullMargin)
		if !item.SkipFrustumCull && !frustum.IntersectsAABB(cullBounds) {
			stats.CulledItems++
			continue
		}
		if occluder != nil && !item.SkipFrustumCull && !item.SkipOcclusion && !cullBounds.Empty() && !occluder.TestAABB(cullBounds, viewProj) {
			stats.CulledItems++
			stats.Occluded++
			continue
		}

		var center math3d.Vec3
		if item.WorldBounds.Empty() {
			center = math3d.Vec3{X: item.Transform[12], Y: item.Transform[13], Z: item.Transform[14]}
			if !center.IsFinite() {
				center = math3d.Vec3Zero()
			}
		} else {
			center = item.WorldBounds.Center()
		}
		distSq := center.DistSq(camPos)
		dist := float32(-1)

		fade := float32(1)
		fadeInverted := false
		if item.Visibility.Active() {
			dist = float32(math.Sqrt(float64(distSq)))
			wasVisible := false
			trackHysteresis := item.ID != 0 && item.Visibility.Fade == VisibilityFadeDisabled && (item.Visibility.BeginMargin > 0 || item.Visibility.EndMargin > 0)
			if trackHysteresis && q.prevRangeVisible != nil {
				wasVisible = q.prevRangeVisible[item.ID]
			}
			beginDist, endDist := dist, dist
			if o := &item.VisibilityOrigins; o.Set {
				beginDist = float32(math.Sqrt(float64(o.Begin.DistSq(camPos))))
				endDist = float32(math.Sqrt(float64(o.End.DistSq(camPos))))
			}
			visOK, f, inv := item.Visibility.EvaluateBands(beginDist, endDist, wasVisible)
			if trackHysteresis {
				if q.prevRangeVisible == nil {
					q.prevRangeVisible = make(map[uint64]bool)
				}
				if q.rangeSeen == nil {
					q.rangeSeen = make(map[uint64]struct{})
				}
				q.prevRangeVisible[item.ID] = visOK
				q.rangeSeen[item.ID] = struct{}{}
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
			if !item.WorldBounds.Empty() {
				screenRatio = ProjectScreenRatio(item.WorldBounds, lodViewProj)
			}
			prev := -1
			if q.LODHysteresis > 0 && item.ID != 0 && q.prevLOD != nil {
				if p, ok := q.prevLOD[item.ID]; ok {
					prev = p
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
				if q.LODHysteresis > 0 && item.ID != 0 {
					if q.prevLOD == nil {
						q.prevLOD = make(map[uint64]int)
					}
					if q.lodSeen == nil {
						q.lodSeen = make(map[uint64]struct{})
					}
					q.prevLOD[item.ID] = lodIdx
					q.lodSeen[item.ID] = struct{}{}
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

		clip := viewProj.MulVec4(center.Vec4(1))
		sortDepth := clip.Z
		if abs := float32(math.Abs(float64(clip.W))); abs > 1e-9 {
			sortDepth /= clip.W
		}

		emitDraw := func(dMeshID uint32, dLODIdx int, dFade float32, dInvert, dSecondary bool, dTris, dVerts uint32) {
			draw := ResolvedDraw{
				ID:              item.ID,
				MeshID:          dMeshID,
				MaterialID:      item.MaterialID,
				PipelineID:      item.PipelineID,
				Blend:           item.Blend,
				Shadow:          item.Shadow,
				NoReceiveShadow: item.NoReceiveShadow,
				Layer:           layer,
				LightMask:       item.EffectiveLightLayer(),
				ShadowMask:      item.EffectiveShadowLayer(),
				RenderOrder:     item.RenderOrder,
				Fade:            dFade,
				InvertDither:    dInvert,
				LODSecondary:    dSecondary,
				LODIndex:        dLODIdx,
				Transform:       item.Transform,
				DistanceSq:      distSq,
				SortDepth:       sortDepth,
				Triangles:       dTris,
				Vertices:        dVerts,
			}
			stats.Triangles += uint64(dTris)
			stats.Vertices += uint64(dVerts)

			if item.Blend == BlendAlphaBlend {
				idx := uint32(len(q.transparentRaw))
				q.transparentRaw = append(q.transparentRaw, draw)
				q.transparentSort = append(q.transparentSort, queueSortEntry{
					order: draw.RenderOrder,
					key:   uint64(float32SortKeyDesc(draw.SortDepth))<<32 | uint64(draw.PipelineID),
					sub:   draw.MaterialID,
					idx:   idx,
				})
			} else {
				idx := uint32(len(q.opaqueRaw))
				q.opaqueRaw = append(q.opaqueRaw, draw)
				q.opaqueSort = append(q.opaqueSort, queueSortEntry{
					order: draw.RenderOrder,
					key:   uint64(draw.PipelineID)<<32 | uint64(draw.MaterialID),
					sub:   draw.MeshID,
					idx:   idx,
				})
			}
		}

		if item.ID != 0 {
			if q.visibleIDs == nil {
				q.visibleIDs = make(map[uint64]struct{})
			}
			q.visibleIDs[item.ID] = struct{}{}
		}
		stats.VisibleItems++

		if primaryFade > 0 {
			emitDraw(meshID, lodIdx, primaryFade, fadeInverted, false, tris, verts)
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
			emitDraw(secLv.MeshID, secondaryIdx, secondaryFade, true, true, secTris, secVerts)
		}
	}

	// Sort compact (order, key, sub, idx) entries instead of swapping 128-byte ResolvedDraw structs directly.
	// Final tie-break on submission index preserves stable ordering (#546).
	opaqueRaw := q.opaqueRaw
	if opaqueCmp := q.OpaqueSort; opaqueCmp != nil {
		slices.SortFunc(q.opaqueSort, func(a, b queueSortEntry) int {
			if c := opaqueCmp(opaqueRaw[a.idx], opaqueRaw[b.idx]); c != 0 {
				return c
			}
			return cmp.Compare(a.idx, b.idx)
		})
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
			da, db := &opaqueRaw[a.idx], &opaqueRaw[b.idx]
			if c := cmp.Compare(da.Blend, db.Blend); c != 0 {
				return c
			}
			if c := cmp.Compare(da.SortDepth, db.SortDepth); c != 0 {
				return c
			}
			if c := cmp.Compare(da.ID, db.ID); c != 0 {
				return c
			}
			return cmp.Compare(a.idx, b.idx)
		})
	}

	transparentRaw := q.transparentRaw
	if transCmp := q.TransparentSort; transCmp != nil {
		slices.SortFunc(q.transparentSort, func(a, b queueSortEntry) int {
			if c := transCmp(transparentRaw[a.idx], transparentRaw[b.idx]); c != 0 {
				return c
			}
			return cmp.Compare(a.idx, b.idx)
		})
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
			da, db := &transparentRaw[a.idx], &transparentRaw[b.idx]
			if c := cmp.Compare(da.MeshID, db.MeshID); c != 0 {
				return c
			}
			if c := cmp.Compare(da.ID, db.ID); c != 0 {
				return c
			}
			return cmp.Compare(a.idx, b.idx)
		})
	}

	// Gather sorted opaque draws and contiguous transform buffer in one pass so
	// batch subslices never alias a reallocated backing array.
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
	for i, e := range q.opaqueSort {
		d := opaqueRaw[e.idx]
		q.opaque[i] = d
		q.transforms[i] = d.Transform
	}

	nTrans := len(q.transparentSort)
	if cap(q.transparent) < nTrans {
		q.transparent = make([]ResolvedDraw, nTrans)
	} else {
		q.transparent = q.transparent[:nTrans]
	}
	for i, e := range q.transparentSort {
		q.transparent[i] = transparentRaw[e.idx]
	}

	// Group consecutive identical (RenderOrder, PipelineID, MaterialID, MeshID, Blend)
	// opaque draws into InstanceBatches (#246).
	for i := 0; i < len(q.opaque); {
		first := q.opaque[i]
		end := i + 1
		if !q.DisableInstancing {
			for end < len(q.opaque) && canInstanceTogether(first, q.opaque[end]) {
				end++
			}
		}
		q.batches = append(q.batches, InstanceBatch{
			RenderOrder: first.RenderOrder,
			PipelineID:  first.PipelineID,
			MaterialID:  first.MaterialID,
			MeshID:      first.MeshID,
			Blend:       first.Blend,
			Transforms:  q.transforms[i:end:end],
			Triangles:   first.Triangles,
			Vertices:    first.Vertices,
		})
		i = end
	}

	// Hysteresis history only serves IDs still submitted; evict the rest so
	// transient IDs do not accumulate (#546).
	for id := range q.prevLOD {
		if _, ok := q.lodSeen[id]; !ok {
			delete(q.prevLOD, id)
		}
	}
	for id := range q.prevRangeVisible {
		if _, ok := q.rangeSeen[id]; !ok {
			delete(q.prevRangeVisible, id)
		}
	}

	stats.OpaqueDraws = len(q.opaque)
	stats.TransparentDraws = len(q.transparent)
	stats.InstancedBatches = len(q.batches)
	stats.TotalDrawCalls = stats.InstancedBatches + stats.TransparentDraws

	// Count exact pipeline and material state switches across submission order
	// (instanced opaque pass followed by back-to-front transparent pass).
	var (
		hasState bool
		curPipe  uint32
		curMat   uint32
	)
	recordState := func(pipe, mat uint32) {
		if !hasState {
			hasState = true
			curPipe = pipe
			curMat = mat
			return
		}
		if pipe != curPipe {
			stats.PipelineSwitches++
			curPipe = pipe
		}
		if mat != curMat {
			stats.MaterialSwitches++
			curMat = mat
		}
	}
	for i := range q.batches {
		recordState(q.batches[i].PipelineID, q.batches[i].MaterialID)
	}
	for i := range q.transparent {
		recordState(q.transparent[i].PipelineID, q.transparent[i].MaterialID)
	}

	return RenderPlan{
		Opaque:      q.opaque,
		Batches:     q.batches,
		Transparent: q.transparent,
		Stats:       stats,
	}
}

func canInstanceTogether(a, b ResolvedDraw) bool {
	return a.RenderOrder == b.RenderOrder &&
		a.PipelineID == b.PipelineID &&
		a.MaterialID == b.MaterialID &&
		a.MeshID == b.MeshID &&
		a.Blend == b.Blend &&
		a.Layer == b.Layer &&
		a.EffectiveLightLayer() == b.EffectiveLightLayer() &&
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

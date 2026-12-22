package sceneformat

import (
	"cmp"
	"math"
	"slices"

	"github.com/nsgo-dev/nsgo-game/pkg/sprite"
	"github.com/nsgo-dev/nsgo-game/pkg/tilemap"
	"github.com/nsgo-dev/nsgo/core"
)

type ysortSegment struct {
	z      int
	band   int
	group  int
	hasY   bool
	y      float32
	anchor int
}

type ysortKey struct {
	docOrder int
	subOrder int
	segCount int
	segs     [6]ysortSegment
	extra    []ysortSegment
}

func (k *ysortKey) appendSeg(seg ysortSegment) {
	if k.segCount < len(k.segs) {
		k.segs[k.segCount] = seg
		k.segCount++
		return
	}
	k.extra = append(k.extra, seg)
	k.segCount++
}

func (k *ysortKey) seg(i int) ysortSegment {
	if i < len(k.segs) {
		return k.segs[i]
	}
	return k.extra[i-len(k.segs)]
}

func (k *ysortKey) outerZ() int {
	if k.segCount == 0 {
		return 0
	}
	return k.seg(0).z
}

func float32SortBits(f float32) uint32 {
	if f != f {
		return 0
	}
	if f == 0 {
		f = 0
	}
	b := math.Float32bits(f)
	if int32(b) < 0 {
		return ^b
	}
	return b ^ 0x80000000
}

func compareYSortKey(a, b ysortKey) int {
	n := min(a.segCount, b.segCount)
	for i := range n {
		sa, sb := a.seg(i), b.seg(i)
		if c := cmp.Compare(sa.z, sb.z); c != 0 {
			return c
		}
		if c := cmp.Compare(sa.band, sb.band); c != 0 {
			return c
		}
		if c := cmp.Compare(sa.group, sb.group); c != 0 {
			return c
		}
		if sa.hasY && sb.hasY {
			if c := cmp.Compare(float32SortBits(sa.y), float32SortBits(sb.y)); c != 0 {
				return c
			}
		}
		if c := cmp.Compare(sa.anchor, sb.anchor); c != 0 {
			return c
		}
	}
	if a.segCount != b.segCount {
		return cmp.Compare(a.segCount, b.segCount)
	}
	if c := cmp.Compare(a.docOrder, b.docOrder); c != 0 {
		return c
	}
	return cmp.Compare(a.subOrder, b.subOrder)
}

func (l *BuiltLayer) needsYSort() bool {
	if l == nil {
		return false
	}
	if l.YSort {
		return true
	}
	var visitedBuf [32]*BuiltObject
	visitedLen := 0
	var visitedMap map[*BuiltObject]bool
	markVisited := func(bo *BuiltObject) bool {
		if visitedMap != nil {
			if visitedMap[bo] {
				return false
			}
			visitedMap[bo] = true
			return true
		}
		for i := 0; i < visitedLen; i++ {
			if visitedBuf[i] == bo {
				return false
			}
		}
		if visitedLen < len(visitedBuf) {
			visitedBuf[visitedLen] = bo
			visitedLen++
			return true
		}
		visitedMap = make(map[*BuiltObject]bool, len(visitedBuf)*2)
		for i := 0; i < visitedLen; i++ {
			visitedMap[visitedBuf[i]] = true
		}
		visitedMap[bo] = true
		return true
	}
	var hasObjectYSort func(objs []*BuiltObject) bool
	hasObjectYSort = func(objs []*BuiltObject) bool {
		for _, bo := range objs {
			if bo == nil || bo.isDead() || !markVisited(bo) {
				continue
			}
			if bo.Doc != nil && bo.Doc.YSort {
				return true
			}
			if len(bo.Children) > 0 && hasObjectYSort(bo.Children) {
				return true
			}
		}
		return false
	}
	return hasObjectYSort(l.Objects)
}

func (bo *BuiltObject) subtreeUsesYSort() bool {
	if bo == nil || bo.isDead() {
		return false
	}
	var visitedBuf [32]*BuiltObject
	visitedLen := 0
	var visitedMap map[*BuiltObject]bool
	markVisited := func(cur *BuiltObject) bool {
		if visitedMap != nil {
			if visitedMap[cur] {
				return false
			}
			visitedMap[cur] = true
			return true
		}
		for i := 0; i < visitedLen; i++ {
			if visitedBuf[i] == cur {
				return false
			}
		}
		if visitedLen < len(visitedBuf) {
			visitedBuf[visitedLen] = cur
			visitedLen++
			return true
		}
		visitedMap = make(map[*BuiltObject]bool, len(visitedBuf)*2)
		for i := 0; i < visitedLen; i++ {
			visitedMap[visitedBuf[i]] = true
		}
		visitedMap[cur] = true
		return true
	}
	var walk func(cur *BuiltObject) bool
	walk = func(cur *BuiltObject) bool {
		if cur == nil || cur.isDead() || !markVisited(cur) {
			return false
		}
		if cur.Doc != nil && cur.Doc.YSort {
			return true
		}
		for _, c := range cur.Children {
			if walk(c) {
				return true
			}
		}
		return false
	}
	return walk(bo)
}

func (l *BuiltLayer) indexTreeOrder() map[*BuiltObject]int {
	if l == nil {
		return nil
	}
	order := make(map[*BuiltObject]int, len(l.Objects)*2)
	next := 0
	var walk func(objs []*BuiltObject)
	walk = func(objs []*BuiltObject) {
		for _, bo := range objs {
			if bo == nil || bo.isDead() {
				continue
			}
			if _, seen := order[bo]; seen {
				continue
			}
			order[bo] = next
			next++
			if len(bo.Children) > 0 {
				walk(bo.Children)
			}
		}
	}
	walk(l.Objects)
	return order
}

func indexSubtreeOrder(root *BuiltObject) map[*BuiltObject]int {
	if root == nil {
		return nil
	}
	order := make(map[*BuiltObject]int, 8)
	next := 0
	var walk func(bo *BuiltObject)
	walk = func(bo *BuiltObject) {
		if bo == nil || bo.isDead() {
			return
		}
		if _, seen := order[bo]; seen {
			return
		}
		order[bo] = next
		next++
		for _, c := range bo.Children {
			walk(c)
		}
	}
	walk(root)
	return order
}

func objectYSortBaseline(bo *BuiltObject, layerOrigin float32) float32 {
	var origin float32
	if bo != nil && bo.Doc != nil {
		origin = bo.Doc.YSortOrigin
	}
	if bo == nil {
		return layerOrigin
	}
	return bo.World.Ty + origin + layerOrigin
}

func appendScopeYSortSegments(
	k *ysortKey,
	subChain []*BuiltObject,
	scopeZ int,
	startInYSort bool,
	startGroup int,
	startOrigin float32,
	allowTopLevelDetach bool,
	docOrder int,
	orderByObj map[*BuiltObject]int,
) {
	if len(subChain) == 0 {
		return
	}
	if allowTopLevelDetach {
		topIdx := -1
		for i, c := range subChain {
			if c != nil && c.Doc != nil && c.Doc.TopLevel {
				topIdx = i
			}
		}
		if topIdx > 0 {
			subChain = subChain[topIdx:]
		}
	}
	inYSort := startInYSort
	curGroup := startGroup
	layerOrigin := startOrigin
	lastIdx := len(subChain) - 1
	for i, c := range subChain {
		cOrder, ok := orderByObj[c]
		if !ok {
			cOrder = docOrder
		}
		cYSort := c.Doc != nil && c.Doc.YSort
		if inYSort {
			if i == lastIdx {
				k.appendSeg(ysortSegment{
					z:      scopeZ,
					group:  curGroup,
					hasY:   true,
					y:      objectYSortBaseline(c, layerOrigin),
					anchor: cOrder,
				})
			} else if !cYSort {
				k.appendSeg(ysortSegment{
					z:      scopeZ,
					group:  curGroup,
					hasY:   true,
					y:      objectYSortBaseline(c, layerOrigin),
					anchor: cOrder,
				})
				inYSort = false
				layerOrigin = 0
			}
		} else {
			if cYSort {
				curGroup = cOrder
				inYSort = true
				layerOrigin = 0
				if i == lastIdx {
					k.appendSeg(ysortSegment{
						z:      scopeZ,
						group:  curGroup,
						hasY:   true,
						y:      objectYSortBaseline(c, 0),
						anchor: cOrder,
					})
				}
			} else if i == lastIdx {
				k.appendSeg(ysortSegment{
					z:      scopeZ,
					group:  cOrder,
					hasY:   false,
					anchor: cOrder,
				})
			}
		}
	}
}

func drawableEffectiveZ(dr layerDrawable) int {
	if dr.emitter != nil {
		return dr.emitter.emitterZ
	}
	if dr.effect != nil && dr.effect.Effect != nil {
		return dr.effect.emitterZ + dr.effect.Effect.SlotZ(dr.effectSlot)
	}
	if owner := dr.owner(); owner != nil {
		return owner.WorldZ
	}
	return dr.z
}

func (l *BuiltLayer) objectYSortKey(bo *BuiltObject, docOrder int, orderByObj map[*BuiltObject]int) ysortKey {
	z := 0
	if bo != nil {
		z = bo.WorldZ
	}
	return objectYSortKeyFromRootWithZ(l, nil, false, bo, z, docOrder, 0, orderByObj)
}

func (l *BuiltLayer) drawableYSortKey(dr layerDrawable, effectiveZ int, docOrder int, orderByObj map[*BuiltObject]int) ysortKey {
	subOrder := 0
	if dr.effect != nil {
		subOrder = dr.effectSlot
	}
	return objectYSortKeyFromRootWithZ(l, nil, false, dr.owner(), effectiveZ, docOrder, subOrder, orderByObj)
}

// objectYSortKeyFromRootWithZ builds a deterministic lexicographical sort key for bo
// within either the layer (root == nil) or an isolated CanvasGroup / ClipChildren
// subtree (root != nil). CanvasGroup and ClipChildren objects act as isolation
// boundaries so descendants sort inside their container's outer position/Z, and
// ClipChildren parents always precede their clipped children.
func objectYSortKeyFromRootWithZ(
	l *BuiltLayer,
	root *BuiltObject,
	clipChildRoot bool,
	bo *BuiltObject,
	effectiveZ int,
	docOrder int,
	subOrder int,
	orderByObj map[*BuiltObject]int,
) ysortKey {
	k := ysortKey{docOrder: docOrder, subOrder: subOrder}
	if bo == nil {
		return k
	}
	var chainBuf [64]*BuiltObject
	chain := chainBuf[:0]
	for cur := bo; cur != nil; cur = cur.Parent {
		chain = append(chain, cur)
		if cur == root {
			break
		}
		if len(chain) >= MaxObjectDepth+2 {
			break
		}
	}
	slices.Reverse(chain)

	inYSort := root == nil && l != nil && l.YSort
	curGroup := -1
	var layerOrigin float32
	if inYSort {
		layerOrigin = l.YSortOrigin
	}
	allowTopLevelDetach := root == nil

	idx := 0
	if root != nil && len(chain) > 0 && chain[0] == root {
		if clipChildRoot {
			rOrder, ok := orderByObj[root]
			if !ok {
				rOrder = 0
			}
			inYSort = root.Doc != nil && root.Doc.YSort
			curGroup = rOrder
			layerOrigin = 0
			idx = 1
		}
	}

	for idx < len(chain) {
		// Find the first compositing isolation boundary (CanvasGroup or ClipChildren) in chain[idx:].
		// When root != nil and idx == 0 (CanvasGroup inner scope), root itself is the outer
		// CanvasGroup we are already inside, so only its ClipChildren boundary or stricter
		// descendants start a new isolation boundary.
		boundary := -1
		for i := idx; i < len(chain); i++ {
			c := chain[i]
			if c == nil {
				continue
			}
			isCG := c.CanvasGroup != nil && !(root != nil && !clipChildRoot && i == 0 && c == root)
			isClip := c.clipActiveBuilt && !(root != nil && clipChildRoot && i == 0 && c == root)
			if isCG || isClip {
				boundary = i
				break
			}
		}
		if boundary < 0 {
			appendScopeYSortSegments(&k, chain[idx:], effectiveZ, inYSort, curGroup, layerOrigin, allowTopLevelDetach, docOrder, orderByObj)
			break
		}

		bObj := chain[boundary]
		bOrder, ok := orderByObj[bObj]
		if !ok {
			bOrder = docOrder
		}
		// Outer scope: everything up to and including the boundary object uses the boundary's WorldZ.
		appendScopeYSortSegments(&k, chain[idx:boundary+1], bObj.WorldZ, inYSort, curGroup, layerOrigin, allowTopLevelDetach, docOrder, orderByObj)

		isCG := bObj.CanvasGroup != nil && !(root != nil && !clipChildRoot && boundary == 0 && bObj == root)
		isClip := bObj.clipActiveBuilt

		if isCG && !isClip {
			// Inside a CanvasGroup, the group's own drawables and its descendants share one inner scope.
			if boundary == len(chain)-1 {
				// bObj itself inside its own CanvasGroup.
				appendScopeYSortSegments(&k, chain[boundary:boundary+1], bObj.WorldZ, false, bOrder, 0, false, docOrder, orderByObj)
				break
			}
			// Continue with bObj as the root of the CanvasGroup's inner scope (without re-triggering isCG on bObj).
			inYSort = bObj.Doc != nil && bObj.Doc.YSort
			curGroup = bOrder
			layerOrigin = 0
			allowTopLevelDetach = false
			idx = boundary + 1
			continue
		}

		if isClip {
			// Inside ClipChildren, self drawables (phase 0) always precede clipped child drawables (phase 1).
			if boundary == len(chain)-1 {
				k.appendSeg(ysortSegment{z: 0, group: 0, anchor: bOrder})
				break
			}
			k.appendSeg(ysortSegment{z: 1, group: 1, anchor: bOrder})
			inYSort = bObj.Doc != nil && bObj.Doc.YSort
			curGroup = bOrder
			layerOrigin = 0
			allowTopLevelDetach = false
			idx = boundary + 1
			continue
		}
		break
	}
	return k
}

type layerYSortEntryKind uint8

const (
	ysortEntryDrawable layerYSortEntryKind = iota
	ysortEntryTileLayer
	ysortEntryImageLayer
	ysortEntryTile
)

type layerYSortEntry struct {
	kind       layerYSortEntryKind
	key        ysortKey
	drawable   layerDrawable
	tileLayer  *tilemap.TileLayer
	imageLayer *tilemap.ImageLayer
	tileIdx    int
}

// rebuildZOrder refreshes every drawable's effective Z from its owner's WorldZ (a 2D emitter's from its emitterZ, which falls back to the definition's z when the object has none, as Build places it), stably re-sorts drawables by effective Z and document tree order, and rebuilds the layer's batched draw lists.
func (l *BuiltLayer) rebuildZOrder() {
	if l == nil || len(l.drawables) == 0 {
		return
	}
	orderByObj := l.indexTreeOrder()
	sortDrawables := func(list []layerDrawable) {
		for i := range list {
			list[i].z = drawableEffectiveZ(list[i])
		}
		slices.SortStableFunc(list, func(a, b layerDrawable) int {
			if c := cmp.Compare(a.z, b.z); c != 0 {
				return c
			}
			oa, ob := a.owner(), b.owner()
			if oa == ob {
				if a.effect != nil && a.effect == b.effect {
					return cmp.Compare(a.effectSlot, b.effectSlot)
				}
				return 0
			}
			return cmp.Compare(orderByObj[oa], orderByObj[ob])
		})
	}
	sortDrawables(l.drawables)
	seenNested := make(map[*BuiltObject]bool, len(orderByObj))
	var refreshNested func(objs []*BuiltObject)
	refreshNested = func(objs []*BuiltObject) {
		for _, bo := range objs {
			if bo == nil || bo.isDead() || seenNested[bo] {
				continue
			}
			seenNested[bo] = true
			if bo.clipActiveBuilt {
				sortDrawables(bo.clipSelfDrawables)
				sortDrawables(bo.clipChildDrawables)
				_, _, _, _, _, _, _, bo.clipSelfItems = groupLayerDrawables(bo.clipSelfDrawables)
				_, _, _, _, _, _, _, bo.clipChildItems = groupLayerDrawables(bo.clipChildDrawables)
			}
			if bo.CanvasGroup != nil {
				sortDrawables(bo.cgDrawables)
				_, _, _, _, _, _, _, bo.cgDrawItems = groupLayerDrawables(bo.cgDrawables)
				bo.InvalidateCache()
			}
			if len(bo.Children) > 0 {
				refreshNested(bo.Children)
			}
		}
	}
	refreshNested(l.Objects)
	l.rebuildDrawablesFromSlice()
	l.InvalidateCache()
}

// drawSubtreeDrawables draws an isolated CanvasGroup or ClipChildren drawable slice,
// sorting by inner Y-sort keys whenever bo's subtree enables YSort, and falling back
// to the pre-grouped Z-ordered items slice otherwise.
func (bo *BuiltObject) drawSubtreeDrawables(
	d *core.Drawing,
	drawables []layerDrawable,
	items []layerDrawItem,
	clipChildRoot bool,
	sceneScope *core.Scope,
	cullMask uint32,
	lightFilter objectLightFilter,
	tintRGB core.Color,
	alpha float32,
	tinted bool,
) {
	if len(drawables) == 0 {
		drawBuiltItems(d, items, sceneScope, cullMask, lightFilter, tintRGB, alpha, tinted)
		return
	}
	if !bo.subtreeUsesYSort() {
		drawBuiltItems(d, items, sceneScope, cullMask, lightFilter, tintRGB, alpha, tinted)
		return
	}
	orderByObj := indexSubtreeOrder(bo)
	entries := make([]layerYSortEntry, 0, len(drawables))
	for _, dr := range drawables {
		owner := dr.owner()
		if !owner.Active() {
			continue
		}
		z := drawableEffectiveZ(dr)
		dr.z = z
		docOrd, ok := orderByObj[owner]
		if !ok {
			docOrd = len(orderByObj)
		}
		subOrd := 0
		if dr.effect != nil {
			subOrd = dr.effectSlot
		}
		k := objectYSortKeyFromRootWithZ(nil, bo, clipChildRoot, owner, z, docOrd, subOrd, orderByObj)
		entries = append(entries, layerYSortEntry{
			kind:     ysortEntryDrawable,
			key:      k,
			drawable: dr,
		})
	}
	if len(entries) > 1 {
		slices.SortStableFunc(entries, func(a, b layerYSortEntry) int {
			return compareYSortKey(a.key, b.key)
		})
	}
	modActive := tinted || alpha < 1
	var runAtlas *sprite.Atlas
	var runPrevZ int
	var runSprites []*sprite.Sprite
	flushSprites := func() {
		if len(runSprites) == 0 {
			return
		}
		b := sprite.Batch{Atlas: runAtlas, Sprites: runSprites}
		if !modActive {
			b.Draw(d)
		} else {
			drawBatchWithModulate(&b, d, tintRGB, alpha, tinted)
		}
		clear(runSprites)
		runSprites = runSprites[:0]
		runAtlas = nil
	}
	for i := range entries {
		dr := entries[i].drawable
		if dr.sprite != nil {
			sbo := dr.sprite
			if sbo.Sprite == nil || sbo.Atlas == nil || !sbo.WorldVisible || !visibilityMatches(sbo.VisibilityLayers, cullMask) || !objectMatchesLightFilter(sbo, lightFilter) {
				continue
			}
			if len(runSprites) > 0 && (sbo.Atlas != runAtlas || sbo.Sprite.Z < runPrevZ) {
				flushSprites()
			}
			if len(runSprites) == 0 {
				runAtlas = sbo.Atlas
			}
			runPrevZ = sbo.Sprite.Z
			runSprites = append(runSprites, sbo.Sprite)
			continue
		}
		flushSprites()
		drawSingleDrawable(dr, d, sceneScope, cullMask, lightFilter, tintRGB, alpha, tinted, modActive)
	}
	flushSprites()
}

func (l *BuiltLayer) buildYSortEntries(view *tilemap.Camera, interleaveMap, hasZ bool, targetZ int) []layerYSortEntry {
	entries := l.ysortEntries[:0]
	l.ysortTiles = l.ysortTiles[:0]

	tileOrder := 0
	if interleaveMap {
		hasAltZ := l.Map.HasAltZ()
		// Assign monotonic bands across tilemap layers so:
		//   - non-YSort layers before the first YSort layer use band = -1 (behind objects & YSort),
		//   - the first contiguous run of YSort layers uses band = 0 (interleaving with scene objects),
		//   - any subsequent non-YSort layer after a YSort run advances the band (> 0), keeping
		//     [YSort1, NonYSortMid, YSort2, Post] in strict visual order without jumping behind YSort1.
		curBand := -1
		inYSortRun := false
		l.Map.VisitLayers(func(tl *tilemap.TileLayer, il *tilemap.ImageLayer) {
			if tl != nil {
				if !tl.Visible || tl.Opacity <= 0 {
					return
				}
				if tl.YSort {
					if !inYSortRun {
						curBand++
						inYSortRun = true
					}
					start := len(l.ysortTiles)
					l.ysortTiles = l.Map.AppendYSortTiles(l.ysortTiles, tl, view)
					for i := start; i < len(l.ysortTiles); i++ {
						t := &l.ysortTiles[i]
						if hasZ && t.Z != targetZ {
							continue
						}
						var k ysortKey
						k.docOrder = tileOrder
						tileOrder++
						k.appendSeg(ysortSegment{
							z:      t.Z,
							band:   curBand,
							group:  -1,
							hasY:   true,
							y:      t.SortY,
							anchor: -1,
						})
						entries = append(entries, layerYSortEntry{
							kind:    ysortEntryTile,
							key:     k,
							tileIdx: i,
						})
					}
					return
				}
				if inYSortRun {
					curBand++
					inYSortRun = false
				}
				if hasAltZ {
					start := len(l.ysortTiles)
					l.ysortTiles = l.Map.AppendYSortTiles(l.ysortTiles, tl, view)
					for i := start; i < len(l.ysortTiles); i++ {
						t := &l.ysortTiles[i]
						if hasZ && t.Z != targetZ {
							continue
						}
						var k ysortKey
						k.docOrder = tileOrder
						tileOrder++
						k.appendSeg(ysortSegment{
							z:      t.Z,
							band:   curBand,
							group:  -1,
							hasY:   false,
							anchor: -2,
						})
						entries = append(entries, layerYSortEntry{
							kind:    ysortEntryTile,
							key:     k,
							tileIdx: i,
						})
					}
					return
				}
				if hasZ && targetZ != 0 {
					return
				}
				var k ysortKey
				k.docOrder = tileOrder
				tileOrder++
				k.appendSeg(ysortSegment{
					z:      0,
					band:   curBand,
					group:  -1,
					hasY:   false,
					anchor: -2,
				})
				entries = append(entries, layerYSortEntry{
					kind:      ysortEntryTileLayer,
					key:       k,
					tileLayer: tl,
				})
				return
			}
			if il != nil && il.Visible && il.Opacity > 0 {
				if inYSortRun {
					curBand++
					inYSortRun = false
				}
				if hasZ && targetZ != 0 {
					return
				}
				var k ysortKey
				k.docOrder = tileOrder
				tileOrder++
				k.appendSeg(ysortSegment{
					z:      0,
					band:   curBand,
					group:  -1,
					hasY:   false,
					anchor: -2,
				})
				entries = append(entries, layerYSortEntry{
					kind:       ysortEntryImageLayer,
					key:        k,
					imageLayer: il,
				})
			}
		})
	}

	orderByObj := l.indexTreeOrder()
	for _, dr := range l.drawables {
		owner := dr.owner()
		if !owner.Active() {
			continue
		}
		z := drawableEffectiveZ(dr)
		if hasZ && z != targetZ {
			continue
		}
		dr.z = z
		docOrd, ok := orderByObj[owner]
		if !ok {
			docOrd = len(orderByObj)
		}
		k := l.drawableYSortKey(dr, z, docOrd, orderByObj)
		entries = append(entries, layerYSortEntry{
			kind:     ysortEntryDrawable,
			key:      k,
			drawable: dr,
		})
	}

	if len(entries) > 1 {
		slices.SortStableFunc(entries, func(a, b layerYSortEntry) int {
			return compareYSortKey(a.key, b.key)
		})
	}
	l.ysortEntries = entries
	return entries
}

func (l *BuiltLayer) drawYSortEntrySlice(
	d *core.Drawing,
	view *tilemap.Camera,
	entries []layerYSortEntry,
	sceneScope *core.Scope,
	cullMask uint32,
	lightFilter objectLightFilter,
	tintRGB core.Color,
	alpha float32,
	tinted, modActive bool,
	altZMap bool,
	mapZs []int,
	mapZIdx *int,
) {
	var runAtlas *sprite.Atlas
	var runPrevZ int
	runSprites := l.ysortSprites[:0]
	flushSprites := func() {
		if len(runSprites) == 0 {
			return
		}
		b := sprite.Batch{Atlas: runAtlas, Sprites: runSprites}
		if !modActive {
			b.Draw(d)
		} else {
			drawBatchWithModulate(&b, d, tintRGB, alpha, tinted)
		}
		clear(runSprites)
		runSprites = runSprites[:0]
		runAtlas = nil
	}
	flushMapZsBefore := func(z int) {
		for *mapZIdx < len(mapZs) && mapZs[*mapZIdx] <= z {
			flushSprites()
			l.ysortDrawer.Flush(d)
			mz := mapZs[*mapZIdx]
			if !modActive {
				l.Map.DrawZ(d, view, mz)
			} else {
				drawTilemapZWithModulate(l.Map, d, view, mz, tintRGB, alpha, tinted)
			}
			*mapZIdx++
		}
	}

	for i := range entries {
		e := &entries[i]
		if altZMap {
			flushMapZsBefore(e.key.outerZ())
		}
		switch e.kind {
		case ysortEntryTile:
			flushSprites()
			l.ysortDrawer.Push(d, &l.ysortTiles[e.tileIdx])
		case ysortEntryTileLayer:
			flushSprites()
			l.ysortDrawer.Flush(d)
			l.Map.DrawLayer(d, e.tileLayer, view)
		case ysortEntryImageLayer:
			flushSprites()
			l.ysortDrawer.Flush(d)
			l.Map.DrawImageLayer(d, e.imageLayer, view)
		case ysortEntryDrawable:
			dr := e.drawable
			if dr.sprite != nil {
				bo := dr.sprite
				if bo.Sprite == nil || bo.Atlas == nil || !bo.WorldVisible || !visibilityMatches(bo.VisibilityLayers, cullMask) || !objectMatchesLightFilter(bo, lightFilter) {
					continue
				}
				l.ysortDrawer.Flush(d)
				if len(runSprites) > 0 && (bo.Atlas != runAtlas || bo.Sprite.Z < runPrevZ) {
					flushSprites()
				}
				if len(runSprites) == 0 {
					runAtlas = bo.Atlas
				}
				runPrevZ = bo.Sprite.Z
				runSprites = append(runSprites, bo.Sprite)
				continue
			}
			flushSprites()
			l.ysortDrawer.Flush(d)
			drawSingleDrawable(dr, d, sceneScope, cullMask, lightFilter, tintRGB, alpha, tinted, modActive)
		}
	}
	flushSprites()
	l.ysortDrawer.Flush(d)
	l.ysortSprites = runSprites[:0]
}

func (l *BuiltLayer) drawYSorted(
	d *core.Drawing,
	view *tilemap.Camera,
	sceneScope *core.Scope,
	cullMask uint32,
	lightFilter objectLightFilter,
	tintRGB core.Color,
	alpha float32,
	tinted, modActive, drawTilemaps, hasZ bool,
	targetZ int,
) {
	if l == nil || d == nil {
		return
	}

	if drawTilemaps && l.Tilemap != nil && (!hasZ || targetZ == 0) {
		if !modActive {
			l.Tilemap.Draw(d)
		} else {
			drawBatchWithModulate(l.Tilemap, d, tintRGB, alpha, tinted)
		}
	}

	interleaveMap := drawTilemaps && l.Map != nil && l.YSort && l.Map.HasYSortLayers()
	if drawTilemaps && l.Map != nil && !interleaveMap {
		if hasZ {
			if l.Map.HasAltZ() {
				if slices.Contains(l.Map.DistinctZs(), targetZ) {
					if !modActive {
						l.Map.DrawZ(d, view, targetZ)
					} else {
						drawTilemapZWithModulate(l.Map, d, view, targetZ, tintRGB, alpha, tinted)
					}
				}
			} else if targetZ == 0 {
				if !modActive {
					l.Map.Draw(d, view)
				} else {
					drawTilemapWithModulate(l.Map, d, view, tintRGB, alpha, tinted)
				}
			}
		} else if !l.Map.HasAltZ() {
			if !modActive {
				l.Map.Draw(d, view)
			} else {
				drawTilemapWithModulate(l.Map, d, view, tintRGB, alpha, tinted)
			}
		}
	}

	if interleaveMap && modActive {
		restoreMap := applyTilemapModulateTemp(l.Map, tintRGB, alpha, tinted)
		defer restoreMap()
	}

	entries := l.buildYSortEntries(view, interleaveMap, hasZ, targetZ)
	altZMap := drawTilemaps && l.Map != nil && !interleaveMap && !hasZ && l.Map.HasAltZ()
	var mapZs []int
	if altZMap {
		mapZs = l.Map.DistinctZs()
	}
	mapZIdx := 0
	l.drawYSortEntrySlice(d, view, entries, sceneScope, cullMask, lightFilter, tintRGB, alpha, tinted, modActive, altZMap, mapZs, &mapZIdx)
	if altZMap {
		for mapZIdx < len(mapZs) {
			mz := mapZs[mapZIdx]
			if !modActive {
				l.Map.DrawZ(d, view, mz)
			} else {
				drawTilemapZWithModulate(l.Map, d, view, mz, tintRGB, alpha, tinted)
			}
			mapZIdx++
		}
	}
	clear(entries)
	l.ysortEntries = entries[:0]
}

func (l *BuiltLayer) drawYSortedWithBackBufferCopies(
	curBuf, finalTarget *core.Drawing,
	vw, vh float32,
	sceneScope *core.Scope,
	cullMask uint32,
	lightFilter objectLightFilter,
	tintRGB core.Color,
	alpha float32,
	tinted, modActive, drawTilemaps bool,
	layerView *tilemap.Camera,
	applyLayerXform func(dst *core.Drawing, drawContent func(*core.Drawing, *tilemap.Camera)),
	emitSegment func(dst *core.Drawing, drawFn func(*core.Drawing)),
	bbcUses map[*BuiltObject]int,
	remaining *int,
) *core.Drawing {
	interleaveMap := drawTilemaps && l.Map != nil && l.YSort && l.Map.HasYSortLayers()
	altZMap := drawTilemaps && l.Map != nil && !interleaveMap && l.Map.HasAltZ()

	if drawTilemaps && (l.Tilemap != nil || (l.Map != nil && !interleaveMap && !altZMap)) {
		emitSegment(curBuf, func(dst *core.Drawing) {
			applyLayerXform(dst, func(sub *core.Drawing, tv *tilemap.Camera) {
				if l.Tilemap != nil {
					if !modActive {
						l.Tilemap.Draw(sub)
					} else {
						drawBatchWithModulate(l.Tilemap, sub, tintRGB, alpha, tinted)
					}
				}
				if l.Map != nil && !interleaveMap && !altZMap {
					if !modActive {
						l.Map.Draw(sub, tv)
					} else {
						drawTilemapWithModulate(l.Map, sub, tv, tintRGB, alpha, tinted)
					}
				}
			})
		})
	}

	if interleaveMap && modActive {
		restoreMap := applyTilemapModulateTemp(l.Map, tintRGB, alpha, tinted)
		defer restoreMap()
	}

	entries := l.buildYSortEntries(layerView, interleaveMap, false, 0)
	var mapZs []int
	if altZMap {
		mapZs = l.Map.DistinctZs()
	}
	mapZIdx := 0

	segStart := 0
	flushSegment := func(endIdx int, upToZ int, hasZLimit bool) {
		hasPendingMap := false
		if altZMap {
			for k := mapZIdx; k < len(mapZs); k++ {
				if !hasZLimit || mapZs[k] <= upToZ {
					hasPendingMap = true
					break
				}
			}
		}
		if segStart >= endIdx && !hasPendingMap {
			return
		}
		slice := entries[segStart:endIdx]
		startZi := mapZIdx
		if altZMap {
			for mapZIdx < len(mapZs) && (!hasZLimit || mapZs[mapZIdx] <= upToZ) {
				mapZIdx++
			}
		}
		zSlice := mapZs[startZi:mapZIdx]
		emitSegment(curBuf, func(dst *core.Drawing) {
			applyLayerXform(dst, func(sub *core.Drawing, tv *tilemap.Camera) {
				localZi := 0
				l.drawYSortEntrySlice(sub, tv, slice, sceneScope, cullMask, lightFilter, tintRGB, alpha, tinted, modActive, altZMap && len(zSlice) > 0, zSlice, &localZi)
				for localZi < len(zSlice) {
					mz := zSlice[localZi]
					if !modActive {
						l.Map.DrawZ(sub, tv, mz)
					} else {
						drawTilemapZWithModulate(l.Map, sub, tv, mz, tintRGB, alpha, tinted)
					}
					localZi++
				}
			})
		})
	}

	for i := range entries {
		e := &entries[i]
		if e.kind != ysortEntryDrawable {
			continue
		}
		bo := e.drawable.backBuffer
		if bo == nil || !bo.backBufferActive() || !visibilityMatches(bo.VisibilityLayers, cullMask) {
			continue
		}
		flushSegment(i, bo.WorldZ, true)
		*remaining--
		useIdx := bbcUses[bo]
		bbcUses[bo] = useIdx + 1
		curBuf = bo.finalizeBackBufferSegment(finalTarget, curBuf, vw, vh, useIdx, *remaining > 0)
		segStart = i + 1
	}
	flushSegment(len(entries), 0, false)
	clear(entries)
	l.ysortEntries = entries[:0]
	return curBuf
}

func drawSingleDrawable(dr layerDrawable, d *core.Drawing, sceneScope *core.Scope, cullMask uint32, lightFilter objectLightFilter, tintRGB core.Color, alpha float32, tinted, modActive bool) {
	switch {
	case dr.emitter != nil:
		drawEmitterWithModulate(dr.emitter, d, cullMask, lightFilter, tintRGB, alpha, modActive)
	case dr.effect != nil:
		drawEffectWithModulate(dr.effect, dr.effectSlot, d, cullMask, lightFilter, tintRGB, alpha, modActive)
	case dr.skel != nil:
		drawSkeletonWithModulate(dr.skel, d, cullMask, lightFilter, tintRGB, alpha, tinted, modActive)
	case dr.poly != nil:
		if dr.poly.Polygon != nil && dr.poly.WorldVisible && visibilityMatches(dr.poly.VisibilityLayers, cullMask) && objectMatchesLightFilter(dr.poly, lightFilter) {
			drawMesh2DObject(d, dr.poly, &dr.poly.Polygon.Tint, dr.poly.Polygon.Draw, tintRGB, alpha, tinted)
		}
	case dr.line != nil:
		if dr.line.Line != nil && dr.line.WorldVisible && visibilityMatches(dr.line.VisibilityLayers, cullMask) && objectMatchesLightFilter(dr.line, lightFilter) {
			drawMesh2DObject(d, dr.line, &dr.line.Line.Tint, dr.line.Line.Draw, tintRGB, alpha, tinted)
		}
	case dr.tiling != nil:
		drawTilingSpriteWithModulate(dr.tiling, d, cullMask, lightFilter, tintRGB, alpha, tinted, modActive)
	case dr.nineSlice != nil:
		drawNineSliceWithModulate(dr.nineSlice, d, cullMask, lightFilter, tintRGB, alpha, tinted, modActive)
	case dr.graphics != nil:
		drawGraphicsWithModulate(dr.graphics, d, cullMask, lightFilter, tintRGB, alpha, tinted, modActive)
	case dr.clipChildren != nil:
		dr.clipChildren.drawClipChildren(d, sceneScope, cullMask, lightFilter, tintRGB, alpha, tinted)
	case dr.canvasGroup != nil:
		dr.canvasGroup.drawCanvasGroup(d, sceneScope, cullMask, lightFilter, tintRGB, alpha, tinted)
	case dr.customDraw != nil:
		drawCustomObjectHook(dr.customDraw, d, cullMask, lightFilter, tintRGB, alpha, tinted, modActive)
	}
}

func applyTilemapModulateTemp(m *tilemap.Tilemap, tintRGB core.Color, alpha float32, tinted bool) func() {
	type savedTL struct {
		opacity float32
		tint    core.Color
		tinted  bool
	}
	tlSaved := make([]savedTL, len(m.Layers))
	for i := range m.Layers {
		tl := &m.Layers[i]
		tlSaved[i] = savedTL{opacity: tl.Opacity, tint: tl.TintColor, tinted: tl.Tinted}
		tl.Opacity *= alpha
		if tinted {
			if !tl.Tinted && tl.TintColor == 0 {
				tl.TintColor = tintRGB
			} else {
				tl.TintColor = multiplyColor(tl.TintColor, tintRGB)
			}
			tl.Tinted = true
		}
	}
	ilSaved := make([]savedTL, len(m.ImageLayers))
	for i := range m.ImageLayers {
		il := &m.ImageLayers[i]
		ilSaved[i] = savedTL{opacity: il.Opacity, tint: il.TintColor, tinted: il.Tinted}
		il.Opacity *= alpha
		if tinted {
			if !il.Tinted && il.TintColor == 0 {
				il.TintColor = tintRGB
			} else {
				il.TintColor = multiplyColor(il.TintColor, tintRGB)
			}
			il.Tinted = true
		}
	}
	return func() {
		for i := range m.Layers {
			m.Layers[i].Opacity = tlSaved[i].opacity
			m.Layers[i].TintColor = tlSaved[i].tint
			m.Layers[i].Tinted = tlSaved[i].tinted
		}
		for i := range m.ImageLayers {
			m.ImageLayers[i].Opacity = ilSaved[i].opacity
			m.ImageLayers[i].TintColor = ilSaved[i].tint
			m.ImageLayers[i].Tinted = ilSaved[i].tinted
		}
	}
}

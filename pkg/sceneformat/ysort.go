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
	group  int
	hasY   bool
	y      float32
	anchor int
}

type ysortKey struct {
	z        int
	docOrder int
	segCount int
	segs     [4]ysortSegment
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
	if c := cmp.Compare(a.z, b.z); c != 0 {
		return c
	}
	n := min(a.segCount, b.segCount)
	for i := range n {
		sa, sb := a.seg(i), b.seg(i)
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
	return cmp.Compare(a.docOrder, b.docOrder)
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

func (l *BuiltLayer) objectYSortKey(bo *BuiltObject, docOrder int, orderByObj map[*BuiltObject]int) ysortKey {
	k := ysortKey{
		z:        bo.WorldZ,
		docOrder: docOrder,
	}
	if bo == nil {
		return k
	}
	var chainBuf [64]*BuiltObject
	chain := chainBuf[:0]
	for cur := bo; cur != nil; cur = cur.Parent {
		chain = append(chain, cur)
		if len(chain) >= MaxObjectDepth+2 {
			break
		}
	}
	slices.Reverse(chain)

	inYSort := l != nil && l.YSort
	curGroup := -1
	var layerOrigin float32
	if inYSort {
		layerOrigin = l.YSortOrigin
	}

	lastIdx := len(chain) - 1
	for i, c := range chain {
		cOrder, ok := orderByObj[c]
		if !ok {
			cOrder = docOrder
		}
		cYSort := c.Doc != nil && c.Doc.YSort
		if inYSort {
			if i == lastIdx {
				k.appendSeg(ysortSegment{
					group:  curGroup,
					hasY:   true,
					y:      objectYSortBaseline(c, layerOrigin),
					anchor: cOrder,
				})
			} else if !cYSort {
				k.appendSeg(ysortSegment{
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
						group:  curGroup,
						hasY:   true,
						y:      objectYSortBaseline(c, 0),
						anchor: cOrder,
					})
				}
			} else if i == lastIdx {
				k.appendSeg(ysortSegment{
					group:  cOrder,
					hasY:   false,
					anchor: cOrder,
				})
			}
		}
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

// rebuildZOrder refreshes every drawable's effective Z from its owner's WorldZ,
// stably re-sorts drawables by effective Z and document tree order, and rebuilds
// the layer's batched draw lists.
func (l *BuiltLayer) rebuildZOrder() {
	if l == nil || len(l.drawables) == 0 {
		return
	}
	orderByObj := l.indexTreeOrder()
	sortDrawables := func(list []layerDrawable) {
		for i := range list {
			if owner := list[i].owner(); owner != nil {
				list[i].z = owner.WorldZ
			}
		}
		slices.SortStableFunc(list, func(a, b layerDrawable) int {
			if c := cmp.Compare(a.z, b.z); c != 0 {
				return c
			}
			oa, ob := a.owner(), b.owner()
			if oa == ob {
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

	entries := l.ysortEntries[:0]
	l.ysortTiles = l.ysortTiles[:0]

	var restoreMap func()
	if interleaveMap && modActive {
		restoreMap = applyTilemapModulateTemp(l.Map, tintRGB, alpha, tinted)
		defer restoreMap()
	}

	tileOrder := 0
	if interleaveMap {
		ysortRemaining := 0
		for i := range l.Map.Layers {
			tl := &l.Map.Layers[i]
			if tl.YSort && tl.Visible && tl.Opacity > 0 {
				ysortRemaining++
			}
		}
		seenYSort := false
		l.Map.VisitLayers(func(tl *tilemap.TileLayer, il *tilemap.ImageLayer) {
			if tl != nil {
				if !tl.Visible || tl.Opacity <= 0 {
					return
				}
				if tl.YSort {
					seenYSort = true
					ysortRemaining--
					start := len(l.ysortTiles)
					l.ysortTiles = l.Map.AppendYSortTiles(l.ysortTiles, tl, view)
					for i := start; i < len(l.ysortTiles); i++ {
						t := &l.ysortTiles[i]
						if hasZ && t.Z != targetZ {
							continue
						}
						var k ysortKey
						k.z = t.Z
						k.docOrder = tileOrder
						tileOrder++
						k.appendSeg(ysortSegment{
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
				if hasZ && targetZ != 0 {
					return
				}
				yKey := float32(-math.MaxFloat32)
				anchor := -2
				if seenYSort && ysortRemaining == 0 {
					yKey = math.MaxFloat32
					anchor = math.MaxInt
				}
				var k ysortKey
				k.z = 0
				k.docOrder = tileOrder
				tileOrder++
				k.appendSeg(ysortSegment{
					group:  -1,
					hasY:   true,
					y:      yKey,
					anchor: anchor,
				})
				entries = append(entries, layerYSortEntry{
					kind:      ysortEntryTileLayer,
					key:       k,
					tileLayer: tl,
				})
				return
			}
			if il != nil && il.Visible && il.Opacity > 0 {
				if hasZ && targetZ != 0 {
					return
				}
				yKey := float32(-math.MaxFloat32)
				anchor := -2
				if seenYSort && ysortRemaining == 0 {
					yKey = math.MaxFloat32
					anchor = math.MaxInt
				}
				var k ysortKey
				k.z = 0
				k.docOrder = tileOrder
				tileOrder++
				k.appendSeg(ysortSegment{
					group:  -1,
					hasY:   true,
					y:      yKey,
					anchor: anchor,
				})
				entries = append(entries, layerYSortEntry{
					kind:       ysortEntryImageLayer,
					key:        k,
					imageLayer: il,
				})
			}
		})
	}

	// Non-YSort AltZ tilemap layers still interleave by Z when layer.YSort is enabled.
	altZMap := drawTilemaps && l.Map != nil && !interleaveMap && !hasZ && l.Map.HasAltZ()
	var mapZs []int
	if altZMap {
		mapZs = l.Map.DistinctZs()
	}

	orderByObj := l.indexTreeOrder()
	for _, dr := range l.drawables {
		owner := dr.owner()
		if !owner.Active() {
			continue
		}
		z := owner.WorldZ
		if hasZ && z != targetZ {
			continue
		}
		dr.z = z
		docOrd, ok := orderByObj[owner]
		if !ok {
			docOrd = len(orderByObj)
		}
		k := l.objectYSortKey(owner, docOrd, orderByObj)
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

	mapZIdx := 0
	flushMapZsBefore := func(z int) {
		for mapZIdx < len(mapZs) && mapZs[mapZIdx] <= z {
			flushSprites()
			l.ysortDrawer.Flush(d)
			mz := mapZs[mapZIdx]
			if !modActive {
				l.Map.DrawZ(d, view, mz)
			} else {
				drawTilemapZWithModulate(l.Map, d, view, mz, tintRGB, alpha, tinted)
			}
			mapZIdx++
		}
	}

	for i := range entries {
		e := &entries[i]
		if altZMap {
			flushMapZsBefore(e.key.z)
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
	if altZMap {
		for mapZIdx < len(mapZs) {
			flushSprites()
			l.ysortDrawer.Flush(d)
			mz := mapZs[mapZIdx]
			if !modActive {
				l.Map.DrawZ(d, view, mz)
			} else {
				drawTilemapZWithModulate(l.Map, d, view, mz, tintRGB, alpha, tinted)
			}
			mapZIdx++
		}
	}
	flushSprites()
	l.ysortDrawer.Flush(d)
	l.ysortSprites = runSprites[:0]
	clear(entries)
	l.ysortEntries = entries[:0]
}

func drawSingleDrawable(dr layerDrawable, d *core.Drawing, sceneScope *core.Scope, cullMask uint32, lightFilter objectLightFilter, tintRGB core.Color, alpha float32, tinted, modActive bool) {
	switch {
	case dr.emitter != nil:
		drawEmitterWithModulate(dr.emitter, d, cullMask, lightFilter, tintRGB, alpha, modActive)
	case dr.effect != nil:
		drawEffectWithMaterialBlend(dr.effect, d, cullMask, lightFilter)
	case dr.skel != nil:
		drawSkeletonWithModulate(dr.skel, d, cullMask, lightFilter, tintRGB, alpha, tinted, modActive)
	case dr.poly != nil:
		if dr.poly.Polygon != nil && dr.poly.WorldVisible && visibilityMatches(dr.poly.VisibilityLayers, cullMask) && objectMatchesLightFilter(dr.poly, lightFilter) {
			drawMesh2DObjectWithAlpha(d, dr.poly, alpha, dr.poly.Polygon.Draw)
		}
	case dr.line != nil:
		if dr.line.Line != nil && dr.line.WorldVisible && visibilityMatches(dr.line.VisibilityLayers, cullMask) && objectMatchesLightFilter(dr.line, lightFilter) {
			drawMesh2DObjectWithAlpha(d, dr.line, alpha, dr.line.Line.Draw)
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

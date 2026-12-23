package scene

import (
	"cmp"
	"math"
	"slices"

	"github.com/nsgo-dev/nsgo-game/pkg/sprite"
	"github.com/nsgo-dev/nsgo-game/pkg/tilemap"
	"github.com/nsgo-dev/nsgo/core"
)

// SortMode controls how items and sprites are depth-sorted within a Layer during Draw and HitTest.
type SortMode uint8

const (
	// SortNone preserves Z and slice insertion order (default).
	SortNone SortMode = iota
	// SortY sorts drawables and sprites in painter's order: primary Z, then ascending Y (or SortKey / SpriteSortKey), then insertion order.
	SortY
	// SortCustom sorts items with Layer.SortFunc (or Layer.SortKey / Z) and sprites with Layer.SpriteSortKey (or Z).
	SortCustom
)

type drawEntryKind uint8

const (
	entryTilemap drawEntryKind = iota
	entryTileLayer
	entryImageLayer
	entryYSortTile
	entryBatch
	entryFilteredBatch
	entrySprite
	entryDrawable
	entryCanvasGroup
	entryCachedGroup
	entryBackBufferCopy
)

type drawEntry struct {
	kind        drawEntryKind
	itemZ       int
	subZ        int
	key         float32
	tilemap     *tilemap.Tilemap
	tileLayer   *tilemap.TileLayer
	imageLayer  *tilemap.ImageLayer
	tileIdx     int
	batch       *sprite.Batch
	sprite      *sprite.Sprite
	drawable    *Drawable
	canvasGroup *CanvasGroup
	cachedGroup *CachedGroup
	backBuffer  *BackBufferCopy
}

type drawSortKey struct {
	itemZ   int
	subZ    int
	keyBits uint32
	idx     uint32
}

type drawRadixKey struct {
	keyBits uint32
	idx     uint32
}

// float32SortBits maps any float32 to a uint32 whose unsigned order matches cmp.Compare[float32]:
// NaN < -Inf < negatives < -0.0 == +0.0 < positives < +Inf, with all NaNs comparing equal.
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

func (l *Layer) sortDrawEntriesY(dst []drawEntry) []drawEntry {
	n := len(dst)
	if n <= 1 {
		return dst
	}

	// Single linear pass: detect already-sorted input and whether all entries share (itemZ, subZ).
	sorted := true
	uniformZ := true
	z0, sz0 := dst[0].itemZ, dst[0].subZ
	prevBits := float32SortBits(dst[0].key)
	prevZ, prevSZ := z0, sz0
	for i := 1; i < n; i++ {
		e := &dst[i]
		ez, esz := e.itemZ, e.subZ
		eb := float32SortBits(e.key)
		if ez != z0 || esz != sz0 {
			uniformZ = false
		}
		if sorted {
			if ez < prevZ || (ez == prevZ && (esz < prevSZ || (esz == prevSZ && eb < prevBits))) {
				sorted = false
			}
		}
		prevZ, prevSZ, prevBits = ez, esz, eb
	}
	if sorted {
		return dst
	}

	// Copy entries into scratch so we can scatter back into dst in sorted order without pointer-heavy swap traffic.
	l.sortEntries = append(l.sortEntries[:0], dst...)
	src := l.sortEntries

	if uniformZ && n >= 64 {
		if cap(l.radixA) < n {
			l.radixA = make([]drawRadixKey, n)
		}
		a := l.radixA[:n]
		if cap(l.radixB) < n {
			l.radixB = make([]drawRadixKey, n)
		}
		b := l.radixB[:n]

		var counts0, counts1, counts2, counts3 [256]int
		for i := range n {
			k := float32SortBits(src[i].key)
			a[i] = drawRadixKey{keyBits: k, idx: uint32(i)}
			counts0[k&0xff]++
			counts1[(k>>8)&0xff]++
			counts2[(k>>16)&0xff]++
			counts3[k>>24]++
		}

		cur, nxt := a, b
		pass := func(counts *[256]int, shift uint) {
			// Skip pass if every element shares the same byte value.
			firstByte := (cur[0].keyBits >> shift) & 0xff
			if counts[firstByte] == n {
				return
			}
			sum := 0
			for i := range 256 {
				c := counts[i]
				counts[i] = sum
				sum += c
			}
			for i := range n {
				v := cur[i]
				bucket := (v.keyBits >> shift) & 0xff
				pos := counts[bucket]
				counts[bucket] = pos + 1
				nxt[pos] = v
			}
			cur, nxt = nxt, cur
		}
		pass(&counts0, 0)
		pass(&counts1, 8)
		pass(&counts2, 16)
		pass(&counts3, 24)

		for i := range n {
			dst[i] = src[cur[i].idx]
		}
		clear(src)
		l.sortEntries = src[:0]
		return dst
	}

	if cap(l.sortKeys) < n {
		l.sortKeys = make([]drawSortKey, n)
	}
	keys := l.sortKeys[:n]
	for i := range n {
		e := &src[i]
		keys[i] = drawSortKey{
			itemZ:   e.itemZ,
			subZ:    e.subZ,
			keyBits: float32SortBits(e.key),
			idx:     uint32(i),
		}
	}
	slices.SortStableFunc(keys, func(a, b drawSortKey) int {
		if c := cmp.Compare(a.itemZ, b.itemZ); c != 0 {
			return c
		}
		if c := cmp.Compare(a.subZ, b.subZ); c != 0 {
			return c
		}
		return cmp.Compare(a.keyBits, b.keyBits)
	})
	for i := range n {
		dst[i] = src[keys[i].idx]
	}
	clear(src)
	l.sortEntries = src[:0]
	return dst
}

func spritesSortedByZY(sprites []*sprite.Sprite) bool {
	for i := 1; i < len(sprites); i++ {
		a, b := sprites[i-1], sprites[i]
		if b.Z < a.Z || (b.Z == a.Z && float32SortBits(b.Y) < float32SortBits(a.Y)) {
			return false
		}
	}
	return true
}

func itemsSortedByZ(items []Item) bool {
	for i := 1; i < len(items); i++ {
		if items[i].z() < items[i-1].z() {
			return false
		}
	}
	return true
}

func (l *Layer) hasYSortTilemaps() bool {
	for _, it := range l.Items {
		if it.Tilemap == nil {
			continue
		}
		if it.TileLayer != nil {
			if it.TileLayer.YSort && it.TileLayer.Visible && it.TileLayer.Opacity > 0 {
				return true
			}
			continue
		}
		if it.Tilemap.HasYSortLayers() {
			return true
		}
	}
	return false
}

func batchHasActiveFilters(b *sprite.Batch) bool {
	return b != nil && b.Filters != nil && b.Filters.Active()
}

func (l *Layer) filteredBatchSortKey(it Item) (subZ int, key float32) {
	if l.SortKey != nil {
		key = l.SortKey(it)
		first := true
		for _, sp := range it.Batch.Sprites {
			if sp == nil {
				continue
			}
			if first || sp.Z < subZ {
				subZ = sp.Z
				first = false
			}
		}
		return subZ, key
	}
	first := true
	for _, sp := range it.Batch.Sprites {
		if sp == nil {
			continue
		}
		k := sp.Y
		if l.SpriteSortKey != nil {
			k = l.SpriteSortKey(sp)
		}
		if first || sp.Z < subZ {
			subZ = sp.Z
		}
		if first || float32SortBits(k) > float32SortBits(key) {
			key = k
		}
		first = false
	}
	return subZ, key
}

func (l *Layer) sortBatchSprites(dst []*sprite.Sprite, b *sprite.Batch) []*sprite.Sprite {
	dst = dst[:0]
	for _, sp := range b.Sprites {
		if sp != nil {
			dst = append(dst, sp)
		}
	}
	if len(dst) <= 1 {
		return dst
	}
	switch l.DepthSort {
	case SortY:
		if l.SpriteSortKey != nil {
			slices.SortStableFunc(dst, func(a, b *sprite.Sprite) int {
				if c := cmp.Compare(a.Z, b.Z); c != 0 {
					return c
				}
				return cmp.Compare(l.SpriteSortKey(a), l.SpriteSortKey(b))
			})
		} else if !spritesSortedByZY(dst) {
			slices.SortStableFunc(dst, func(a, b *sprite.Sprite) int {
				if c := cmp.Compare(a.Z, b.Z); c != 0 {
					return c
				}
				return cmp.Compare(a.Y, b.Y)
			})
		}
	case SortCustom:
		if l.SpriteSortKey != nil {
			slices.SortStableFunc(dst, func(a, b *sprite.Sprite) int {
				return cmp.Compare(l.SpriteSortKey(a), l.SpriteSortKey(b))
			})
		} else {
			slices.SortStableFunc(dst, func(a, b *sprite.Sprite) int {
				return cmp.Compare(a.Z, b.Z)
			})
		}
	default:
		slices.SortStableFunc(dst, func(a, b *sprite.Sprite) int {
			return cmp.Compare(a.Z, b.Z)
		})
	}
	return dst
}

func (l *Layer) buildDrawEntries(dst []drawEntry, tmCam *tilemap.Camera, collectTiles bool) []drawEntry {
	dst = dst[:0]
	if collectTiles {
		l.ysortTiles = l.ysortTiles[:0]
	}
	if l == nil || len(l.Items) == 0 {
		return dst
	}

	switch l.DepthSort {
	case SortY:
		hasYSort := collectTiles && l.hasYSortTilemaps()
		if l.SortKey != nil && l.SpriteSortKey == nil && !hasYSort {
			l.itemScratch = append(l.itemScratch[:0], l.Items...)
			items := l.itemScratch
			if len(items) > 1 {
				slices.SortStableFunc(items, func(a, b Item) int {
					if c := cmp.Compare(a.z(), b.z()); c != 0 {
						return c
					}
					return cmp.Compare(l.SortKey(a), l.SortKey(b))
				})
			}
			for _, it := range items {
				if it.Tilemap != nil {
					if it.TileLayer != nil {
						dst = append(dst, drawEntry{kind: entryTileLayer, tilemap: it.Tilemap, tileLayer: it.TileLayer})
					} else {
						dst = append(dst, drawEntry{kind: entryTilemap, tilemap: it.Tilemap})
					}
				}
				if it.Batch != nil && len(it.Batch.Sprites) > 0 {
					if batchHasActiveFilters(it.Batch) {
						dst = append(dst, drawEntry{kind: entryFilteredBatch, batch: it.Batch})
					} else {
						l.spriteScratch = l.spriteScratch[:0]
						for _, sp := range it.Batch.Sprites {
							if sp != nil {
								l.spriteScratch = append(l.spriteScratch, sp)
							}
						}
						if len(l.spriteScratch) > 1 && !spritesSortedByZY(l.spriteScratch) {
							slices.SortStableFunc(l.spriteScratch, func(a, b *sprite.Sprite) int {
								if c := cmp.Compare(a.Z, b.Z); c != 0 {
									return c
								}
								return cmp.Compare(a.Y, b.Y)
							})
						}
						for _, sp := range l.spriteScratch {
							dst = append(dst, drawEntry{kind: entrySprite, batch: it.Batch, sprite: sp})
						}
						clear(l.spriteScratch)
						l.spriteScratch = l.spriteScratch[:0]
					}
				}
				if it.Drawable != nil {
					dst = append(dst, drawEntry{kind: entryDrawable, drawable: it.Drawable})
				}
				if it.CanvasGroup != nil {
					dst = append(dst, drawEntry{kind: entryCanvasGroup, canvasGroup: it.CanvasGroup})
				}
				if it.CachedGroup != nil {
					dst = append(dst, drawEntry{kind: entryCachedGroup, cachedGroup: it.CachedGroup})
				}
				if it.BackBufferCopy != nil {
					dst = append(dst, drawEntry{kind: entryBackBufferCopy, backBuffer: it.BackBufferCopy})
				}
			}
			clear(items)
			l.itemScratch = items[:0]
			return dst
		}

		for _, it := range l.Items {
			iz := it.z()
			if it.Tilemap != nil {
				bgKey := float32(-math.MaxFloat32)
				if l.SortKey != nil {
					bgKey = l.SortKey(it)
				}
				if it.TileLayer != nil {
					if collectTiles && it.TileLayer.YSort {
						start := len(l.ysortTiles)
						l.ysortTiles = it.Tilemap.AppendYSortTiles(l.ysortTiles, it.TileLayer, tmCam)
						for i := start; i < len(l.ysortTiles); i++ {
							dst = append(dst, drawEntry{
								kind:    entryYSortTile,
								itemZ:   iz,
								subZ:    0,
								key:     l.ysortTiles[i].SortY,
								tilemap: it.Tilemap,
								tileIdx: i,
							})
						}
					} else {
						dst = append(dst, drawEntry{
							kind:      entryTileLayer,
							itemZ:     iz,
							subZ:      0,
							key:       bgKey,
							tilemap:   it.Tilemap,
							tileLayer: it.TileLayer,
						})
					}
				} else if collectTiles && it.Tilemap.HasYSortLayers() {
					ysortRemaining := 0
					for i := range it.Tilemap.Layers {
						tl := &it.Tilemap.Layers[i]
						if tl.YSort && tl.Visible && tl.Opacity > 0 {
							ysortRemaining++
						}
					}
					seenYSort := false
					it.Tilemap.VisitLayers(func(tl *tilemap.TileLayer, il *tilemap.ImageLayer) {
						if tl != nil {
							if !tl.Visible || tl.Opacity <= 0 {
								return
							}
							if tl.YSort {
								seenYSort = true
								ysortRemaining--
								start := len(l.ysortTiles)
								l.ysortTiles = it.Tilemap.AppendYSortTiles(l.ysortTiles, tl, tmCam)
								for i := start; i < len(l.ysortTiles); i++ {
									dst = append(dst, drawEntry{
										kind:    entryYSortTile,
										itemZ:   iz,
										subZ:    0,
										key:     l.ysortTiles[i].SortY,
										tilemap: it.Tilemap,
										tileIdx: i,
									})
								}
								return
							}
							key := bgKey
							if seenYSort && ysortRemaining == 0 {
								key = math.MaxFloat32
							}
							dst = append(dst, drawEntry{
								kind:      entryTileLayer,
								itemZ:     iz,
								subZ:      0,
								key:       key,
								tilemap:   it.Tilemap,
								tileLayer: tl,
							})
							return
						}
						if il != nil && il.Visible && il.Opacity > 0 {
							key := bgKey
							if seenYSort && ysortRemaining == 0 {
								key = math.MaxFloat32
							}
							dst = append(dst, drawEntry{
								kind:       entryImageLayer,
								itemZ:      iz,
								subZ:       0,
								key:        key,
								tilemap:    it.Tilemap,
								imageLayer: il,
							})
						}
					})
				} else {
					dst = append(dst, drawEntry{
						kind:    entryTilemap,
						itemZ:   iz,
						subZ:    0,
						key:     bgKey,
						tilemap: it.Tilemap,
					})
				}
			}
			if it.Batch != nil && len(it.Batch.Sprites) > 0 {
				if batchHasActiveFilters(it.Batch) {
					subZ, key := l.filteredBatchSortKey(it)
					dst = append(dst, drawEntry{
						kind:  entryFilteredBatch,
						itemZ: iz,
						subZ:  subZ,
						key:   key,
						batch: it.Batch,
					})
				} else {
					for _, sp := range it.Batch.Sprites {
						if sp == nil {
							continue
						}
						key := sp.Y
						if l.SpriteSortKey != nil {
							key = l.SpriteSortKey(sp)
						}
						dst = append(dst, drawEntry{
							kind:   entrySprite,
							itemZ:  iz,
							subZ:   sp.Z,
							key:    key,
							batch:  it.Batch,
							sprite: sp,
						})
					}
				}
			}
			if it.Drawable != nil {
				key := it.Drawable.Y
				if l.SortKey != nil {
					key = l.SortKey(it)
				}
				dst = append(dst, drawEntry{
					kind:     entryDrawable,
					itemZ:    iz,
					subZ:     0,
					key:      key,
					drawable: it.Drawable,
				})
			}
			if it.CanvasGroup != nil {
				key := it.CanvasGroup.Y
				if l.SortKey != nil {
					key = l.SortKey(it)
				}
				dst = append(dst, drawEntry{
					kind:        entryCanvasGroup,
					itemZ:       iz,
					subZ:        0,
					key:         key,
					canvasGroup: it.CanvasGroup,
				})
			}
			if it.CachedGroup != nil {
				key := it.CachedGroup.Y
				if l.SortKey != nil {
					key = l.SortKey(it)
				}
				dst = append(dst, drawEntry{
					kind:        entryCachedGroup,
					itemZ:       iz,
					subZ:        0,
					key:         key,
					cachedGroup: it.CachedGroup,
				})
			}
			if it.BackBufferCopy != nil {
				key := it.BackBufferCopy.Y
				if l.SortKey != nil {
					key = l.SortKey(it)
				}
				dst = append(dst, drawEntry{
					kind:       entryBackBufferCopy,
					itemZ:      iz,
					subZ:       0,
					key:        key,
					backBuffer: it.BackBufferCopy,
				})
			}
		}
		return l.sortDrawEntriesY(dst)

	case SortCustom:
		var items []Item
		usedScratch := false
		if l.SortFunc == nil && l.SortKey == nil && itemsSortedByZ(l.Items) {
			items = l.Items
		} else {
			l.itemScratch = append(l.itemScratch[:0], l.Items...)
			items = l.itemScratch
			usedScratch = true
			if len(items) > 1 {
				switch {
				case l.SortFunc != nil:
					slices.SortStableFunc(items, l.SortFunc)
				case l.SortKey != nil:
					slices.SortStableFunc(items, func(a, b Item) int {
						return cmp.Compare(l.SortKey(a), l.SortKey(b))
					})
				default:
					slices.SortStableFunc(items, func(a, b Item) int {
						return cmp.Compare(a.z(), b.z())
					})
				}
			}
		}
		for _, it := range items {
			if it.Tilemap != nil {
				if it.TileLayer != nil {
					dst = append(dst, drawEntry{kind: entryTileLayer, tilemap: it.Tilemap, tileLayer: it.TileLayer})
				} else {
					dst = append(dst, drawEntry{kind: entryTilemap, tilemap: it.Tilemap})
				}
			}
			if it.Batch != nil {
				if l.SpriteSortKey != nil {
					if batchHasActiveFilters(it.Batch) {
						dst = append(dst, drawEntry{kind: entryFilteredBatch, batch: it.Batch})
					} else {
						l.spriteScratch = l.spriteScratch[:0]
						for _, sp := range it.Batch.Sprites {
							if sp != nil {
								l.spriteScratch = append(l.spriteScratch, sp)
							}
						}
						if len(l.spriteScratch) > 1 {
							slices.SortStableFunc(l.spriteScratch, func(a, b *sprite.Sprite) int {
								return cmp.Compare(l.SpriteSortKey(a), l.SpriteSortKey(b))
							})
						}
						for _, sp := range l.spriteScratch {
							dst = append(dst, drawEntry{kind: entrySprite, batch: it.Batch, sprite: sp})
						}
						clear(l.spriteScratch)
						l.spriteScratch = l.spriteScratch[:0]
					}
				} else {
					dst = append(dst, drawEntry{kind: entryBatch, batch: it.Batch})
				}
			}
			if it.Drawable != nil {
				dst = append(dst, drawEntry{kind: entryDrawable, drawable: it.Drawable})
			}
			if it.CanvasGroup != nil {
				dst = append(dst, drawEntry{kind: entryCanvasGroup, canvasGroup: it.CanvasGroup})
			}
			if it.CachedGroup != nil {
				dst = append(dst, drawEntry{kind: entryCachedGroup, cachedGroup: it.CachedGroup})
			}
			if it.BackBufferCopy != nil {
				dst = append(dst, drawEntry{kind: entryBackBufferCopy, backBuffer: it.BackBufferCopy})
			}
		}
		if usedScratch {
			clear(items)
			l.itemScratch = items[:0]
		}
		return dst

	default: // SortNone
		var items []Item
		usedScratch := false
		if itemsSortedByZ(l.Items) {
			items = l.Items
		} else {
			l.itemScratch = append(l.itemScratch[:0], l.Items...)
			items = l.itemScratch
			usedScratch = true
			slices.SortStableFunc(items, func(a, b Item) int {
				return cmp.Compare(a.z(), b.z())
			})
		}
		for _, it := range items {
			if it.Tilemap != nil {
				if it.TileLayer != nil {
					dst = append(dst, drawEntry{kind: entryTileLayer, tilemap: it.Tilemap, tileLayer: it.TileLayer})
				} else {
					dst = append(dst, drawEntry{kind: entryTilemap, tilemap: it.Tilemap})
				}
			}
			if it.Batch != nil {
				dst = append(dst, drawEntry{kind: entryBatch, batch: it.Batch})
			}
			if it.Drawable != nil {
				dst = append(dst, drawEntry{kind: entryDrawable, drawable: it.Drawable})
			}
			if it.CanvasGroup != nil {
				dst = append(dst, drawEntry{kind: entryCanvasGroup, canvasGroup: it.CanvasGroup})
			}
			if it.CachedGroup != nil {
				dst = append(dst, drawEntry{kind: entryCachedGroup, cachedGroup: it.CachedGroup})
			}
			if it.BackBufferCopy != nil {
				dst = append(dst, drawEntry{kind: entryBackBufferCopy, backBuffer: it.BackBufferCopy})
			}
		}
		if usedScratch {
			clear(items)
			l.itemScratch = items[:0]
		}
		return dst
	}
}

func (l *Layer) drawEntries(d *core.Drawing, entries []drawEntry, tmCam *tilemap.Camera, stats *sprite.DrawCounter, mod layerModulate) {
	setYSortDrawerStats(&l.ysortDrawer, stats)
	defer setYSortDrawerStats(&l.ysortDrawer, nil)

	var runBatch *sprite.Batch
	var runAtlas *sprite.Atlas
	var runBatchStats *sprite.DrawCounter
	var runEffStats *sprite.DrawCounter
	var runShader core.ShaderPaint
	var runColorMatrix *sprite.ColorMatrix
	var runReduceFlashes func() bool
	var runAlpha float32
	var runPrevZ int
	l.scratchSprites = l.scratchSprites[:0]

	flushSprites := func() {
		if len(l.scratchSprites) == 0 {
			return
		}
		if mod.active {
			l.savedSprites = l.savedSprites[:0]
			for _, sp := range l.scratchSprites {
				origAlpha, origTint := mod.applySprite(sp)
				l.savedSprites = append(l.savedSprites, savedSpriteTint{sp: sp, alpha: origAlpha, tint: origTint})
			}
		}
		l.scratchBatch.Atlas = runAtlas
		l.scratchBatch.Sprites = l.scratchSprites
		l.scratchBatch.Shader = runShader
		l.scratchBatch.ColorMatrix = runColorMatrix
		l.scratchBatch.ReduceFlashes = runReduceFlashes
		l.scratchBatch.Alpha = runAlpha
		drawScratchBatchWithStats(&l.scratchBatch, d, runBatchStats, stats)
		if mod.active {
			for i := len(l.savedSprites) - 1; i >= 0; i-- {
				s := l.savedSprites[i]
				s.sp.Alpha = s.alpha
				s.sp.Tint = s.tint
			}
			clear(l.savedSprites)
			l.savedSprites = l.savedSprites[:0]
		}
		clear(l.scratchSprites)
		l.scratchSprites = l.scratchSprites[:0]
		l.scratchBatch.Sprites = nil
		l.scratchBatch.Atlas = nil
		l.scratchBatch.Shader = core.ShaderPaint{}
		l.scratchBatch.ColorMatrix = nil
		l.scratchBatch.ReduceFlashes = nil
		l.scratchBatch.Alpha = 0
		runBatch = nil
		runAtlas = nil
		runBatchStats = nil
		runEffStats = nil
		runShader = core.ShaderPaint{}
		runColorMatrix = nil
		runReduceFlashes = nil
		runAlpha = 0
	}

	for i := range entries {
		e := &entries[i]
		if e.kind == entryYSortTile {
			if len(l.scratchSprites) > 0 {
				flushSprites()
			}
			pushYSortTileWithStats(&l.ysortDrawer, d, &l.ysortTiles[e.tileIdx], e.tilemap, stats)
			continue
		}
		if e.kind == entrySprite {
			if e.batch.Atlas == nil || e.sprite == nil {
				continue
			}
			l.ysortDrawer.Flush(d)
			effStats := e.batch.Stats
			if effStats == nil {
				effStats = stats
			}
			sameCM := (e.batch.ColorMatrix == nil && runColorMatrix == nil) ||
				(e.batch.ColorMatrix != nil && runColorMatrix != nil && *e.batch.ColorMatrix == *runColorMatrix)
			sameReduceFlashes := (e.batch.ReduceFlashes == nil && runReduceFlashes == nil) || e.batch == runBatch
			if len(l.scratchSprites) > 0 && (e.batch.Atlas != runAtlas || effStats != runEffStats || e.batch.Shader != runShader || !sameCM || !sameReduceFlashes || e.batch.Alpha != runAlpha || e.sprite.Z < runPrevZ || (mod.active && slices.Contains(l.scratchSprites, e.sprite))) {
				flushSprites()
			}
			if len(l.scratchSprites) == 0 {
				runBatch = e.batch
				runAtlas = e.batch.Atlas
				runBatchStats = e.batch.Stats
				runEffStats = effStats
				runShader = e.batch.Shader
				runColorMatrix = e.batch.ColorMatrix
				runReduceFlashes = e.batch.ReduceFlashes
				runAlpha = e.batch.Alpha
			}
			runPrevZ = e.sprite.Z
			l.scratchSprites = append(l.scratchSprites, e.sprite)
			continue
		}
		if len(l.scratchSprites) > 0 {
			flushSprites()
		}
		l.ysortDrawer.Flush(d)
		switch e.kind {
		case entryTilemap:
			drawTilemapWithStats(e.tilemap, d, tmCam, stats)
		case entryTileLayer:
			drawTileLayerWithStats(e.tilemap, d, e.tileLayer, tmCam, stats)
		case entryImageLayer:
			drawImageLayerWithStats(e.tilemap, d, e.imageLayer, tmCam, stats)
		case entryBatch:
			if e.batch.Atlas != nil {
				l.drawBatchModulated(e.batch, d, stats, mod)
			}
		case entryFilteredBatch:
			if e.batch.Atlas != nil {
				l.drawFilteredBatchSorted(e.batch, d, stats, mod)
			}
		case entryDrawable:
			if e.drawable != nil && e.drawable.Visible && e.drawable.Draw != nil {
				if probed := l.lookupProbedDrawable(e.drawable); probed != nil {
					drawDrawableModulated(d, func(dst *core.Drawing) {
						replayDrawing(dst, probed)
					}, mod)
				} else {
					drawDrawableModulated(d, e.drawable.Draw, mod)
				}
			}
		case entryCanvasGroup:
			if e.canvasGroup != nil && e.canvasGroup.Visible {
				e.canvasGroup.renderWithModulate(d, stats, mod)
			}
		case entryCachedGroup:
			if e.cachedGroup != nil && e.cachedGroup.Visible {
				e.cachedGroup.renderWithModulate(d, stats, mod)
			}
		case entryBackBufferCopy:
			// Handled at the Scene.Draw segmentation level.
		}
	}
	if len(l.scratchSprites) > 0 {
		flushSprites()
	}
	l.ysortDrawer.Flush(d)
}

func (l *Layer) drawFilteredBatchSorted(b *sprite.Batch, d *core.Drawing, stats *sprite.DrawCounter, mod layerModulate) {
	l.scratchSprites = l.sortBatchSprites(l.scratchSprites, b)
	if len(l.scratchSprites) == 0 {
		return
	}
	defer func() {
		clear(l.scratchSprites)
		l.scratchSprites = l.scratchSprites[:0]
		l.scratchBatch.Sprites = nil
		l.scratchBatch.Atlas = nil
		l.scratchBatch.Shader = core.ShaderPaint{}
		l.scratchBatch.ColorMatrix = nil
		l.scratchBatch.ReduceFlashes = nil
		l.scratchBatch.Filters = nil
		l.scratchBatch.Mask = nil
		l.scratchBatch.Alpha = 0
	}()
	if mod.active {
		l.savedSprites = l.savedSprites[:0]
		for _, sp := range l.scratchSprites {
			origAlpha, origTint := mod.applySprite(sp)
			l.savedSprites = append(l.savedSprites, savedSpriteTint{sp: sp, alpha: origAlpha, tint: origTint})
		}
		defer func() {
			for i := len(l.savedSprites) - 1; i >= 0; i-- {
				s := l.savedSprites[i]
				s.sp.Alpha = s.alpha
				s.sp.Tint = s.tint
			}
			clear(l.savedSprites)
			l.savedSprites = l.savedSprites[:0]
		}()
	}

	bounds := b.ContentBounds()
	if bounds.Empty() {
		return
	}
	drawInner := func(off *core.Drawing) {
		l.scratchBatch.Atlas = b.Atlas
		l.scratchBatch.Shader = b.Shader
		l.scratchBatch.ColorMatrix = b.ColorMatrix
		l.scratchBatch.ReduceFlashes = b.ReduceFlashes
		l.scratchBatch.Alpha = b.Alpha
		l.scratchBatch.Filters = nil
		l.scratchBatch.Mask = nil
		// Emit maximal non-decreasing Z runs so Batch.Draw never re-orders a
		// custom SpriteSortKey sequence that intentionally reverses Sprite.Z.
		start := 0
		for i := 1; i < len(l.scratchSprites); i++ {
			if l.scratchSprites[i].Z < l.scratchSprites[i-1].Z {
				l.scratchBatch.Sprites = l.scratchSprites[start:i]
				drawScratchBatchWithStats(&l.scratchBatch, off, b.Stats, stats)
				start = i
			}
		}
		l.scratchBatch.Sprites = l.scratchSprites[start:]
		drawScratchBatchWithStats(&l.scratchBatch, off, b.Stats, stats)
	}
	drawFiltered := func(dst *core.Drawing) {
		b.Filters.Draw(dst, bounds, drawInner)
	}
	if b.Mask != nil {
		sprite.DrawMasked(d, *b.Mask, drawFiltered)
		return
	}
	drawFiltered(d)
}

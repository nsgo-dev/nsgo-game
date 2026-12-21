package voxel

import (
	"bytes"
	"slices"
	"sync"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
)

type lightEditSnap struct {
	cc         ChunkCoord
	ch         *Chunk
	allDefault bool
	orig       []uint8
	origRGB    []uint16
}

var (
	lightSnapPool = sync.Pool{}
	rgbLightPool  = sync.Pool{}
)

func acquireLightSnap(n int) []uint8 {
	if v := lightSnapPool.Get(); v != nil {
		if b := *v.(*[]uint8); cap(b) >= n {
			return b[:n]
		}
	}
	return make([]uint8, n)
}

func releaseLightSnap(b []uint8) {
	if b != nil {
		lightSnapPool.Put(&b)
	}
}

func acquireRGBSlice(n int) []uint16 {
	if v := rgbLightPool.Get(); v != nil {
		if b := *v.(*[]uint16); cap(b) >= n {
			res := b[:n]
			clear(res)
			return res
		}
	}
	return make([]uint16, n)
}

func releaseRGBSlice(b []uint16) {
	if b != nil {
		rgbLightPool.Put(&b)
	}
}

func (w *World) resetEditSnaps() {
	for i := range w.editSnaps {
		releaseLightSnap(w.editSnaps[i].orig)
		releaseRGBSlice(w.editSnaps[i].origRGB)
		w.editSnaps[i] = lightEditSnap{}
	}
	w.editSnaps = w.editSnaps[:0]
	if len(w.editSnapIdx) > 0 {
		clear(w.editSnapIdx)
	}
}

func (w *World) invalidateLightCache() {
	w.lightCacheOK = false
	w.lightCacheCh = nil
	w.lightCacheAl = nil
}

func (w *World) lookupLightChunk(cc ChunkCoord) (*Chunk, *airLightChunk) {
	if w.lightCacheOK && w.lightCacheCC == cc {
		return w.lightCacheCh, w.lightCacheAl
	}
	ch := w.chunks[cc]
	var al *airLightChunk
	if ch == nil {
		al = w.airLight[cc]
	}
	w.lightCacheOK = true
	w.lightCacheCC = cc
	w.lightCacheCh = ch
	w.lightCacheAl = al
	return ch, al
}

func (w *World) recordChunkSnap(cc ChunkCoord, ch *Chunk, al *airLightChunk) {
	// Fast check against the most recently touched chunk (almost always a hit during BFS).
	snaps := w.editSnaps
	if n := len(snaps); n > 0 {
		if snaps[n-1].cc == cc {
			return
		}
		if n <= 8 {
			for i := 0; i < n-1; i++ {
				if snaps[i].cc == cc {
					return
				}
			}
		} else {
			if _, ok := w.editSnapIdx[cc]; ok {
				return
			}
		}
	}
	var snap lightEditSnap
	snap.cc = cc
	snap.ch = ch
	var src []uint8
	var srcRGB []uint16
	if ch != nil {
		src = ch.light
		srcRGB = ch.rgbLight
	} else if al != nil {
		src = al.light
		srcRGB = al.rgbLight
	}
	if src == nil {
		snap.allDefault = true
	} else {
		buf := acquireLightSnap(len(src))
		copy(buf, src)
		snap.orig = buf
	}
	if srcRGB != nil {
		rbuf := acquireRGBSlice(len(srcRGB))
		copy(rbuf, srcRGB)
		snap.origRGB = rbuf
	}
	idx := len(w.editSnaps)
	w.editSnaps = append(w.editSnaps, snap)
	if len(w.editSnaps) > 8 {
		if w.editSnapIdx == nil {
			w.editSnapIdx = make(map[ChunkCoord]int, 16)
		}
		if len(w.editSnapIdx) == 0 {
			for i, s := range w.editSnaps {
				w.editSnapIdx[s.cc] = i
			}
		} else {
			w.editSnapIdx[cc] = idx
		}
	}
}

const (
	// defaultLightByte encodes unobstructed sky light (15) and zero block light (0).
	defaultLightByte uint8 = MaxLightLevel << 4
)

type lightRemNode struct {
	pos BlockCoord
	val uint8
}

type airLightChunk struct {
	light      []uint8
	rgbLight   []uint16
	nonDefault int
}

type chunkColumn struct {
	x, z int
}

func newLightSlice(n int) []uint8 {
	s := acquireLightSnap(n * n * n)
	for i := range s {
		s[i] = defaultLightByte
	}
	return s
}

func countNonDefaultLightAll(s []uint8, rgb []uint16) int {
	n := 0
	if rgb == nil {
		for _, b := range s {
			if b != defaultLightByte {
				n++
			}
		}
		return n
	}
	for i, b := range s {
		if b != defaultLightByte || rgb[i] != 0 {
			n++
		}
	}
	return n
}

func packLight(sky, block uint8) uint8 {
	return (sky << 4) | (block & 0x0F)
}

func unpackSky(b uint8) uint8   { return b >> 4 }
func unpackBlock(b uint8) uint8 { return b & 0x0F }

func packRGB(r, g, b uint8) uint16 {
	return (uint16(r&0x0F) << 8) | (uint16(g&0x0F) << 4) | uint16(b&0x0F)
}

func unpackRGB(v uint16) [3]uint8 {
	return [3]uint8{
		uint8((v >> 8) & 0x0F),
		uint8((v >> 4) & 0x0F),
		uint8(v & 0x0F),
	}
}

func rgbChannel(v uint16, ch int) uint8 {
	return uint8((v >> uint(8-ch*4)) & 0x0F)
}

func setRGBChannel(v uint16, ch int, val uint8) uint16 {
	sh := uint(8 - ch*4)
	return (v &^ (0x0F << sh)) | (uint16(val&0x0F) << sh)
}

func maxRGBPacked(v uint16) uint8 {
	if v == 0 {
		return 0
	}
	return max(uint8((v>>8)&0x0F), uint8((v>>4)&0x0F), uint8(v&0x0F))
}

func maxRGBPackedPair(a, b uint16) uint16 {
	if a == 0 {
		return b
	}
	if b == 0 {
		return a
	}
	r := max(uint8((a>>8)&0x0F), uint8((b>>8)&0x0F))
	g := max(uint8((a>>4)&0x0F), uint8((b>>4)&0x0F))
	bl := max(uint8(a&0x0F), uint8(b&0x0F))
	return packRGB(r, g, bl)
}

func hasAnyNonZeroRGB(s []uint16) bool {
	for _, v := range s {
		if v != 0 {
			return true
		}
	}
	return false
}

// LightFactor converts a discrete sky or block light level (0..15) into a
// linear-space brightness multiplier in [0, 1]. Using a quadratic curve in
// linear space produces a perceptually even gradient after sRGB encoding in
// render3d.
func LightFactor(level uint8) float32 {
	if level == 0 {
		return 0
	}
	if level >= MaxLightLevel {
		return 1
	}
	t := float32(level) / float32(MaxLightLevel)
	return t * t
}

// LightStyle controls how per-vertex sky light, block light, and ambient
// occlusion combine into linear RGB vertex colors in [ChunkMesh.Colors].
type LightStyle struct {
	// SkyColor is the linear RGB tint at maximum sky light (level 15).
	// When both SkyColor and BlockColor are zero, [DefaultLightStyle] is used.
	SkyColor math3d.Vec3
	// BlockColor is the linear RGB tint at maximum block light (level 15).
	BlockColor math3d.Vec3
	// Ambient is the minimum linear brightness floor when both sky and block
	// light are 0 (for example 0.03 so unlit caves remain faintly visible).
	Ambient float32
}

// DefaultLightStyle returns a neutral linear lighting style with white daylight
// (1, 1, 1), white block light (1, 1, 1), and zero ambient floor.
func DefaultLightStyle() LightStyle {
	return LightStyle{
		SkyColor:   math3d.Vec3{X: 1, Y: 1, Z: 1},
		BlockColor: math3d.Vec3{X: 1, Y: 1, Z: 1},
	}
}

func resolveLightStyle(s LightStyle) LightStyle {
	if s.SkyColor == (math3d.Vec3{}) && s.BlockColor == (math3d.Vec3{}) {
		def := DefaultLightStyle()
		def.Ambient = s.Ambient
		return def
	}
	return s
}

// CombineLightColor evaluates the linear RGBA vertex color for a vertex with
// sky light (0..15), scalar block light (0..15), and optional ambient occlusion
// scale (pass 1 when AO is disabled, or [AOFactor](ao) when enabled).
func CombineLightColor(sky, block uint8, aoScale float32, style LightStyle) math3d.Vec4 {
	return CombineLightColorRGB(sky, block, [3]uint8{}, aoScale, style)
}

// CombineLightColorRGB evaluates the linear RGBA vertex color combining sky
// light (0..15), scalar block light (0..15, tinted by [LightStyle.BlockColor]),
// per-channel colored RGB block light (each channel 0..15), and ambient
// occlusion scale. When blockRGB is zero, the output is identical to
// [CombineLightColor].
func CombineLightColorRGB(sky, block uint8, blockRGB [3]uint8, aoScale float32, style LightStyle) math3d.Vec4 {
	style = resolveLightStyle(style)
	sf := LightFactor(sky)
	bf := LightFactor(block)
	amb := style.Ambient
	if amb < 0 {
		amb = 0
	}
	r := max(sf*style.SkyColor.X, bf*style.BlockColor.X, LightFactor(blockRGB[0]), amb) * aoScale
	g := max(sf*style.SkyColor.Y, bf*style.BlockColor.Y, LightFactor(blockRGB[1]), amb) * aoScale
	b := max(sf*style.SkyColor.Z, bf*style.BlockColor.Z, LightFactor(blockRGB[2]), amb) * aoScale
	return math3d.Vec4{X: r, Y: g, Z: b, W: 1}
}

// SkyLight returns the sky light level (0..15) at world voxel coordinate pos.
// Voxels above the world return [MaxLightLevel] (15). Voxels below the lowest
// non-empty chunk return the sky light at the bottom of that column.
func (w *World) SkyLight(pos BlockCoord) uint8 {
	if w == nil || !w.hasMinChunkY {
		return MaxLightLevel
	}
	minY := w.minChunkY << w.shift
	if pos.Y < minY {
		pos.Y = minY
	}
	return unpackSky(w.lightByteRaw(pos))
}

// BlockLight returns the effective block light level (0..15) at world voxel
// coordinate pos (the maximum of scalar block light and any colored RGB channel).
func (w *World) BlockLight(pos BlockCoord) uint8 {
	if w == nil {
		return 0
	}
	blk := unpackBlock(w.lightByteRaw(pos))
	if w.rgbChunkCount > 0 {
		if m := maxRGBPacked(w.rgbLightRaw(pos)); m > blk {
			blk = m
		}
	}
	return blk
}

// BlockLightRGB returns the stored 12-bit colored RGB block light (each channel
// 0..15) at world voxel coordinate pos.
func (w *World) BlockLightRGB(pos BlockCoord) [3]uint8 {
	if w == nil || w.rgbChunkCount == 0 {
		return [3]uint8{}
	}
	return unpackRGB(w.rgbLightRaw(pos))
}

// Light returns both the sky light and effective block light levels (0..15 each) at pos.
func (w *World) Light(pos BlockCoord) (sky, block uint8) {
	if w == nil {
		return MaxLightLevel, 0
	}
	if !w.hasMinChunkY {
		blk := unpackBlock(w.lightByteRaw(pos))
		if w.rgbChunkCount > 0 {
			if m := maxRGBPacked(w.rgbLightRaw(pos)); m > blk {
				blk = m
			}
		}
		return MaxLightLevel, blk
	}
	minY := w.minChunkY << w.shift
	raw := w.lightByteRaw(pos)
	block = unpackBlock(raw)
	if w.rgbChunkCount > 0 {
		if m := maxRGBPacked(w.rgbLightRaw(pos)); m > block {
			block = m
		}
	}
	if pos.Y < minY {
		sky = unpackSky(w.lightByteRaw(BlockCoord{X: pos.X, Y: minY, Z: pos.Z}))
	} else {
		sky = unpackSky(raw)
	}
	return sky, block
}

func (w *World) lightByteAt(pos BlockCoord) uint8 {
	if w == nil {
		return defaultLightByte
	}
	raw := w.lightByteRaw(pos)
	blk := unpackBlock(raw)
	if !w.hasMinChunkY {
		return packLight(MaxLightLevel, blk)
	}
	minY := w.minChunkY << w.shift
	sky := unpackSky(raw)
	if pos.Y < minY {
		sky = unpackSky(w.lightByteRaw(BlockCoord{X: pos.X, Y: minY, Z: pos.Z}))
	}
	return packLight(sky, blk)
}

// lightByteRaw reads the stored packed light byte at pos without minY clamping.
func (w *World) lightByteRaw(pos BlockCoord) uint8 {
	cc, lx, ly, lz := w.BlockToChunk(pos)
	idx := (ly*w.chunkSize+lz)*w.chunkSize + lx
	ch, al := w.lookupLightChunk(cc)
	if ch != nil {
		return ch.light[idx]
	}
	if al != nil {
		return al.light[idx]
	}
	return defaultLightByte
}

func (w *World) skyLightRaw(pos BlockCoord) uint8 {
	return unpackSky(w.lightByteRaw(pos))
}

func (w *World) blockLightRaw(pos BlockCoord) uint8 {
	return unpackBlock(w.lightByteRaw(pos))
}

func (w *World) rgbLightRaw(pos BlockCoord) uint16 {
	cc, lx, ly, lz := w.BlockToChunk(pos)
	idx := (ly*w.chunkSize+lz)*w.chunkSize + lx
	ch, al := w.lookupLightChunk(cc)
	if ch != nil {
		if ch.rgbLight == nil {
			return 0
		}
		return ch.rgbLight[idx]
	}
	if al != nil && al.rgbLight != nil {
		return al.rgbLight[idx]
	}
	return 0
}

func (w *World) rgbChannelRaw(pos BlockCoord, chIdx int) uint8 {
	return rgbChannel(w.rgbLightRaw(pos), chIdx)
}

func (w *World) setRGBChannelTracked(pos BlockCoord, chIdx int, val uint8) {
	cc, lx, ly, lz := w.BlockToChunk(pos)
	idx := (ly*w.chunkSize+lz)*w.chunkSize + lx
	ch, al := w.lookupLightChunk(cc)
	var old uint16
	if ch != nil {
		if ch.rgbLight != nil {
			old = ch.rgbLight[idx]
		}
	} else if al != nil && al.rgbLight != nil {
		old = al.rgbLight[idx]
	}
	nw := setRGBChannel(old, chIdx, val)
	if old == nw {
		return
	}
	w.recordChunkSnap(cc, ch, al)
	w.setRGBAtChunk(cc, ch, al, idx, nw)
}

func (w *World) setRGBAtChunk(cc ChunkCoord, ch *Chunk, al *airLightChunk, idx int, nw uint16) {
	if ch != nil {
		if ch.rgbLight == nil {
			if nw == 0 {
				return
			}
			ch.rgbLight = acquireRGBSlice(w.chunkSize * w.chunkSize * w.chunkSize)
			w.rgbChunkCount++
		}
		ch.rgbLight[idx] = nw
		return
	}
	if al == nil {
		if nw == 0 {
			return
		}
		al = &airLightChunk{
			light:    newLightSlice(w.chunkSize),
			rgbLight: acquireRGBSlice(w.chunkSize * w.chunkSize * w.chunkSize),
		}
		w.rgbChunkCount++
		w.airLight[cc] = al
		if w.lightCacheOK && w.lightCacheCC == cc {
			w.lightCacheAl = al
		}
	} else if al.rgbLight == nil {
		if nw == 0 {
			return
		}
		al.rgbLight = acquireRGBSlice(w.chunkSize * w.chunkSize * w.chunkSize)
		w.rgbChunkCount++
	}
	oldRGB := al.rgbLight[idx]
	if oldRGB == nw {
		return
	}
	wasDef := al.light[idx] == defaultLightByte && oldRGB == 0
	nowDef := al.light[idx] == defaultLightByte && nw == 0
	if wasDef && !nowDef {
		al.nonDefault++
	} else if !wasDef && nowDef {
		al.nonDefault--
	}
	al.rgbLight[idx] = nw
	if al.nonDefault == 0 {
		w.deleteAirLightChunk(cc, al)
	}
}

func (w *World) deleteAirLightChunk(cc ChunkCoord, al *airLightChunk) {
	delete(w.airLight, cc)
	if al.light != nil {
		releaseLightSnap(al.light)
		al.light = nil
	}
	if al.rgbLight != nil {
		releaseRGBSlice(al.rgbLight)
		al.rgbLight = nil
		w.rgbChunkCount--
	}
	if w.lightCacheOK && w.lightCacheCC == cc {
		w.lightCacheAl = nil
	}
}

func (w *World) setLightByteRaw(pos BlockCoord, val uint8) {
	cc, lx, ly, lz := w.BlockToChunk(pos)
	idx := (ly*w.chunkSize+lz)*w.chunkSize + lx
	ch, al := w.lookupLightChunk(cc)
	if ch != nil {
		ch.light[idx] = val
		return
	}
	w.setAirLightByteAt(cc, al, idx, val)
}

func (w *World) setSkyTracked(pos BlockCoord, sky uint8) {
	cc, lx, ly, lz := w.BlockToChunk(pos)
	idx := (ly*w.chunkSize+lz)*w.chunkSize + lx
	ch, al := w.lookupLightChunk(cc)
	var old uint8
	if ch != nil {
		old = ch.light[idx]
	} else if al != nil {
		old = al.light[idx]
	} else {
		old = defaultLightByte
	}
	nw := (sky << 4) | (old & 0x0F)
	if old == nw {
		return
	}
	w.recordChunkSnap(cc, ch, al)
	if ch != nil {
		ch.light[idx] = nw
		return
	}
	w.setLightByteRaw(pos, nw)
}

func (w *World) setBlockLightTracked(pos BlockCoord, blk uint8) {
	cc, lx, ly, lz := w.BlockToChunk(pos)
	idx := (ly*w.chunkSize+lz)*w.chunkSize + lx
	ch, al := w.lookupLightChunk(cc)
	var old uint8
	if ch != nil {
		old = ch.light[idx]
	} else if al != nil {
		old = al.light[idx]
	} else {
		old = defaultLightByte
	}
	nw := (old & 0xF0) | (blk & 0x0F)
	if old == nw {
		return
	}
	w.recordChunkSnap(cc, ch, al)
	if ch != nil {
		ch.light[idx] = nw
		return
	}
	w.setLightByteRaw(pos, nw)
}

func (w *World) blockOpacityAt(pos BlockCoord) uint8 {
	cc, lx, ly, lz := w.BlockToChunk(pos)
	ch, _ := w.lookupLightChunk(cc)
	if ch == nil {
		return 0
	}
	return w.registry.LightOpacity(ch.blocks.get((ly*w.chunkSize+lz)*w.chunkSize + lx))
}

func (w *World) blockEmissiveAt(pos BlockCoord) uint8 {
	cc, lx, ly, lz := w.BlockToChunk(pos)
	ch, _ := w.lookupLightChunk(cc)
	if ch == nil {
		return 0
	}
	return w.registry.scalarEmissive(ch.blocks.get((ly*w.chunkSize+lz)*w.chunkSize + lx))
}

func (w *World) blockEmissiveRGBChannelAt(pos BlockCoord, chIdx int) uint8 {
	cc, lx, ly, lz := w.BlockToChunk(pos)
	ch, _ := w.lookupLightChunk(cc)
	if ch == nil {
		return 0
	}
	return rgbChannel(w.registry.emissiveRGBPacked(ch.blocks.get((ly*w.chunkSize+lz)*w.chunkSize+lx)), chIdx)
}

func (w *World) recomputeRGBChunkCount() {
	count := 0
	for _, ch := range w.chunks {
		if ch.rgbLight != nil {
			count++
		}
	}
	for _, al := range w.airLight {
		if al.rgbLight != nil {
			count++
		}
	}
	w.rgbChunkCount = count
}

// RecomputeLight recomputes sky light and block light (scalar and colored RGB)
// across the entire world from scratch and marks any existing non-empty chunks
// whose light (or border neighbor light) changed as dirty.
func (w *World) RecomputeLight() {
	if w == nil {
		return
	}
	w.recomputeLightInternal(true)
}

func (w *World) recomputeLightInternal(markDirty bool) {
	// Snapshot existing light bytes if we need to mark only changed chunks dirty.
	var prevChunkLight map[ChunkCoord][]uint8
	var prevAirLight map[ChunkCoord][]uint8
	var prevChunkRGB map[ChunkCoord][]uint16
	var prevAirRGB map[ChunkCoord][]uint16
	if markDirty {
		prevChunkLight = make(map[ChunkCoord][]uint8, len(w.chunks))
		for cc, ch := range w.chunks {
			snap := make([]uint8, len(ch.light))
			copy(snap, ch.light)
			prevChunkLight[cc] = snap
			if ch.rgbLight != nil {
				if prevChunkRGB == nil {
					prevChunkRGB = make(map[ChunkCoord][]uint16)
				}
				rsnap := make([]uint16, len(ch.rgbLight))
				copy(rsnap, ch.rgbLight)
				prevChunkRGB[cc] = rsnap
			}
		}
		prevAirLight = make(map[ChunkCoord][]uint8, len(w.airLight))
		for cc, al := range w.airLight {
			snap := make([]uint8, len(al.light))
			copy(snap, al.light)
			prevAirLight[cc] = snap
			if al.rgbLight != nil {
				if prevAirRGB == nil {
					prevAirRGB = make(map[ChunkCoord][]uint16)
				}
				rsnap := make([]uint16, len(al.rgbLight))
				copy(rsnap, al.rgbLight)
				prevAirRGB[cc] = rsnap
			}
		}
	}

	w.recomputeMinChunkY()
	w.recomputeSkyLightCore()
	w.recomputeBlockLightCore()
	w.recomputeRGBLightCore()

	if markDirty {
		w.markChunksChangedFromSnapshot(prevChunkLight, prevAirLight, prevChunkRGB, prevAirRGB, true)
	}
}

func (w *World) recomputeMinChunkY() {
	w.hasMinChunkY = false
	w.minChunkY = 0
	for cc, ch := range w.chunks {
		if ch.nonAir == 0 {
			continue
		}
		if !w.hasMinChunkY || cc.Y < w.minChunkY {
			w.hasMinChunkY = true
			w.minChunkY = cc.Y
		}
	}
}

func (w *World) recomputeSkyLightCore() {
	// Reset sky nibble to 15 everywhere (preserving block nibbles).
	for _, ch := range w.chunks {
		for i, b := range ch.light {
			ch.light[i] = (MaxLightLevel << 4) | (b & 0x0F)
		}
	}
	for cc, al := range w.airLight {
		nonDef := 0
		for i, b := range al.light {
			nb := (MaxLightLevel << 4) | (b & 0x0F)
			al.light[i] = nb
			if nb != defaultLightByte || (al.rgbLight != nil && al.rgbLight[i] != 0) {
				nonDef++
			}
		}
		al.nonDefault = nonDef
		if nonDef == 0 {
			w.deleteAirLightChunk(cc, al)
		}
	}

	if !w.hasMinChunkY {
		return
	}

	// Find the highest non-empty chunk Y per (cx, cz) column.
	colMaxY := make(map[chunkColumn]int)
	for cc, ch := range w.chunks {
		if ch.nonAir == 0 {
			continue
		}
		col := chunkColumn{x: cc.X, z: cc.Z}
		if cur, ok := colMaxY[col]; !ok || cc.Y > cur {
			colMaxY[col] = cc.Y
		}
	}

	n := w.chunkSize
	minY := w.minChunkY << w.shift
	w.lightAddQ = w.lightAddQ[:0]

	// Pass 1: trace direct sunlight straight down each active column; mark every
	// voxel at or below the first light-attenuating block as sky=0.
	type shadowedSpan struct {
		x, z      int
		topBlockY int
	}
	var shadowed []shadowedSpan

	for col, maxCY := range colMaxY {
		baseX := col.x << w.shift
		baseZ := col.z << w.shift
		topY := ((maxCY + 1) << w.shift) - 1
		for lz := range n {
			wz := baseZ + lz
			for lx := range n {
				wx := baseX + lx
				blocked := false
				topBlockY := 0
				for y := topY; y >= minY; y-- {
					pos := BlockCoord{X: wx, Y: y, Z: wz}
					if !blocked {
						if w.blockOpacityAt(pos) > 0 {
							blocked = true
							topBlockY = y
							old := w.lightByteRaw(pos)
							w.setLightByteRaw(pos, old&0x0F)
						}
					} else {
						old := w.lightByteRaw(pos)
						w.setLightByteRaw(pos, old&0x0F)
					}
				}
				if blocked {
					shadowed = append(shadowed, shadowedSpan{x: wx, z: wz, topBlockY: topBlockY})
				}
			}
		}
	}

	// Pass 2: seed BFS with every shadowed voxel that is permeable (op < 15) and
	// touches any neighbor (with y >= minY) that has direct sky light 15.
	for _, span := range shadowed {
		for y := span.topBlockY; y >= minY; y-- {
			pos := BlockCoord{X: span.x, Y: y, Z: span.z}
			op := w.blockOpacityAt(pos)
			if op >= MaxLightLevel {
				continue
			}
			c := op
			if c < 1 {
				c = 1
			}
			if MaxLightLevel <= c {
				continue
			}
			hasDirect := false
			for _, step := range faceSteps {
				nb := pos.Add(step)
				if nb.Y < minY {
					continue
				}
				if w.skyLightRaw(nb) == MaxLightLevel {
					hasDirect = true
					break
				}
			}
			if hasDirect {
				cand := MaxLightLevel - c
				old := w.lightByteRaw(pos)
				w.setLightByteRaw(pos, packLight(cand, unpackBlock(old)))
				w.lightAddQ = append(w.lightAddQ, pos)
			}
		}
	}

	// Pass 3: flood fill sky light across all shadowed regions.
	w.runSkyAddBFS(minY, false)
}

func (w *World) recomputeBlockLightCore() {
	// Reset block nibble to 0 everywhere (preserving sky nibbles).
	for _, ch := range w.chunks {
		for i, b := range ch.light {
			ch.light[i] = b & 0xF0
		}
	}
	for cc, al := range w.airLight {
		nonDef := 0
		for i, b := range al.light {
			nb := b & 0xF0
			al.light[i] = nb
			if nb != defaultLightByte || (al.rgbLight != nil && al.rgbLight[i] != 0) {
				nonDef++
			}
		}
		al.nonDefault = nonDef
		if nonDef == 0 {
			w.deleteAirLightChunk(cc, al)
		}
	}

	n := w.chunkSize
	w.lightAddQ = w.lightAddQ[:0]

	for cc, ch := range w.chunks {
		if ch.nonAir == 0 {
			continue
		}
		origin := w.ChunkOrigin(cc)
		for ly := range n {
			for lz := range n {
				rowOff := (ly*n + lz) * n
				for lx := range n {
					id := ch.blocks.get(rowOff + lx)
					if id == Air {
						continue
					}
					em := w.registry.scalarEmissive(id)
					if em == 0 {
						continue
					}
					idx := rowOff + lx
					ch.light[idx] = (ch.light[idx] & 0xF0) | em
					w.lightAddQ = append(w.lightAddQ, BlockCoord{
						X: origin.X + lx,
						Y: origin.Y + ly,
						Z: origin.Z + lz,
					})
				}
			}
		}
	}

	w.runBlockAddBFS(false)
}

func (w *World) recomputeRGBLightCore() {
	// Release all existing RGB light slices first.
	for _, ch := range w.chunks {
		if ch.rgbLight != nil {
			releaseRGBSlice(ch.rgbLight)
			ch.rgbLight = nil
		}
	}
	for cc, al := range w.airLight {
		if al.rgbLight != nil {
			releaseRGBSlice(al.rgbLight)
			al.rgbLight = nil
			nonDef := countNonDefaultLightAll(al.light, nil)
			al.nonDefault = nonDef
			if nonDef == 0 {
				w.deleteAirLightChunk(cc, al)
			}
		}
	}
	w.rgbChunkCount = 0

	n := w.chunkSize
	vol := n * n * n
	var seeds [3][]BlockCoord

	for cc, ch := range w.chunks {
		if ch.nonAir == 0 {
			continue
		}
		origin := w.ChunkOrigin(cc)
		for ly := range n {
			for lz := range n {
				rowOff := (ly*n + lz) * n
				for lx := range n {
					id := ch.blocks.get(rowOff + lx)
					if id == Air {
						continue
					}
					rgb := w.registry.emissiveRGBPacked(id)
					if rgb == 0 {
						continue
					}
					if ch.rgbLight == nil {
						ch.rgbLight = acquireRGBSlice(vol)
						w.rgbChunkCount++
					}
					idx := rowOff + lx
					ch.rgbLight[idx] = rgb
					pos := BlockCoord{X: origin.X + lx, Y: origin.Y + ly, Z: origin.Z + lz}
					for c := range 3 {
						if rgbChannel(rgb, c) > 0 {
							seeds[c] = append(seeds[c], pos)
						}
					}
				}
			}
		}
	}

	for c := range 3 {
		if len(seeds[c]) == 0 {
			continue
		}
		w.lightAddQ = append(w.lightAddQ[:0], seeds[c]...)
		w.runRGBAddBFS(c, false)
	}
}

func (w *World) markChunksChangedFromSnapshot(
	prevChunkLight, prevAirLight map[ChunkCoord][]uint8,
	prevChunkRGB, prevAirRGB map[ChunkCoord][]uint16,
	diffRGB bool,
) {
	n := w.chunkSize
	checkChunk := func(cc ChunkCoord, cur, prev []uint8, curRGB, prevRGB []uint16) {
		origin := w.ChunkOrigin(cc)
		for ly := range n {
			for lz := range n {
				rowOff := (ly*n + lz) * n
				for lx := range n {
					idx := rowOff + lx
					var a, b uint8 = defaultLightByte, defaultLightByte
					if cur != nil {
						a = cur[idx]
					}
					if prev != nil {
						b = prev[idx]
					}
					rgbChanged := false
					if diffRGB {
						var ra, rb uint16
						if curRGB != nil {
							ra = curRGB[idx]
						}
						if prevRGB != nil {
							rb = prevRGB[idx]
						}
						rgbChanged = ra != rb
					}
					if a != b || rgbChanged {
						w.markLightAffectedChunks(BlockCoord{
							X: origin.X + lx,
							Y: origin.Y + ly,
							Z: origin.Z + lz,
						})
					}
				}
			}
		}
	}

	visited := make(map[ChunkCoord]struct{}, len(w.chunks)+len(w.airLight)+len(prevChunkLight)+len(prevAirLight))
	for cc, ch := range w.chunks {
		visited[cc] = struct{}{}
		prev := prevChunkLight[cc]
		if prev == nil {
			prev = prevAirLight[cc]
		}
		prevR := prevChunkRGB[cc]
		if prevR == nil {
			prevR = prevAirRGB[cc]
		}
		checkChunk(cc, ch.light, prev, ch.rgbLight, prevR)
	}
	for cc, al := range w.airLight {
		if _, done := visited[cc]; done {
			continue
		}
		visited[cc] = struct{}{}
		prev := prevAirLight[cc]
		if prev == nil {
			prev = prevChunkLight[cc]
		}
		prevR := prevAirRGB[cc]
		if prevR == nil {
			prevR = prevChunkRGB[cc]
		}
		checkChunk(cc, al.light, prev, al.rgbLight, prevR)
	}
	for cc, prev := range prevChunkLight {
		if _, done := visited[cc]; done {
			continue
		}
		visited[cc] = struct{}{}
		checkChunk(cc, nil, prev, nil, prevChunkRGB[cc])
	}
	for cc, prev := range prevAirLight {
		if _, done := visited[cc]; done {
			continue
		}
		checkChunk(cc, nil, prev, nil, prevAirRGB[cc])
	}
}

// updateLightOnEdit incrementally updates sky and block light (scalar and RGB)
// after pos changed from oldID to newID, marking only chunks whose mesh
// lighting changed dirty.
func (w *World) updateLightOnEdit(pos BlockCoord, oldID, newID BlockID, skyMinChanged bool) {
	oldOp := w.registry.LightOpacity(oldID)
	newOp := w.registry.LightOpacity(newID)
	oldEm := w.registry.scalarEmissive(oldID)
	newEm := w.registry.scalarEmissive(newID)
	oldRGB := w.registry.emissiveRGBPacked(oldID)
	newRGB := w.registry.emissiveRGBPacked(newID)

	if !skyMinChanged && oldOp == newOp && oldEm == newEm && oldRGB == newRGB {
		return
	}

	w.invalidateLightCache()
	w.resetEditSnaps()

	// 1. Incremental scalar block light update.
	if oldOp != newOp || oldEm != newEm {
		w.updateBlockLightOnEdit(pos, oldOp, newOp, oldEm, newEm)
	}

	// 2. Incremental colored 12-bit RGB block light update.
	if oldRGB != newRGB || (oldOp != newOp && w.rgbChunkCount > 0) {
		w.updateRGBLightOnEdit(pos, oldOp, newOp, oldRGB, newRGB)
	}

	// 3. Sky light update (full sky recompute only if the world's global minChunkY shifted).
	if skyMinChanged {
		// Flush tracked block light dirties first, then recompute sky light with diffing.
		w.flushTrackedLightDirty()

		prevChunkLight := make(map[ChunkCoord][]uint8, len(w.chunks))
		for cc, ch := range w.chunks {
			snap := make([]uint8, len(ch.light))
			copy(snap, ch.light)
			prevChunkLight[cc] = snap
		}
		prevAirLight := make(map[ChunkCoord][]uint8, len(w.airLight))
		for cc, al := range w.airLight {
			snap := make([]uint8, len(al.light))
			copy(snap, al.light)
			prevAirLight[cc] = snap
		}
		w.recomputeSkyLightCore()
		w.markChunksChangedFromSnapshot(prevChunkLight, prevAirLight, nil, nil, false)
		return
	}

	if oldOp != newOp && w.hasMinChunkY {
		w.updateSkyLightOnEdit(pos, oldOp, newOp)
	}

	w.flushTrackedLightDirty()
}

func (w *World) flushTrackedLightDirty() {
	if len(w.editSnaps) == 0 {
		return
	}
	n := w.chunkSize
	n2 := n * n
	for i := range w.editSnaps {
		snap := &w.editSnaps[i]
		var cur []uint8
		var curRGB []uint16
		if snap.ch != nil {
			cur = snap.ch.light
			curRGB = snap.ch.rgbLight
		} else if al := w.airLight[snap.cc]; al != nil {
			cur = al.light
			curRGB = al.rgbLight
		}

		changed := false
		if snap.allDefault {
			for _, v := range cur {
				if v != defaultLightByte {
					changed = true
					break
				}
			}
		} else if cur == nil {
			for _, v := range snap.orig {
				if v != defaultLightByte {
					changed = true
					break
				}
			}
		} else {
			changed = !bytes.Equal(snap.orig, cur)
		}
		if !changed {
			if snap.origRGB == nil && curRGB != nil {
				changed = hasAnyNonZeroRGB(curRGB)
			} else if snap.origRGB != nil && curRGB == nil {
				changed = hasAnyNonZeroRGB(snap.origRGB)
			} else if snap.origRGB != nil && curRGB != nil {
				changed = !slices.Equal(snap.origRGB, curRGB)
			}
		}
		if !changed {
			continue
		}

		if snap.ch != nil && snap.ch.nonAir > 0 {
			w.markDirtyChunk(snap.ch)
		}

		// Collect the 26 possible neighbor chunk offsets affected by changed border voxels.
		var nbMask uint32
		checkVoxel := func(lx, ly, lz int) {
			idx := ly*n2 + lz*n + lx
			var origVal, curVal uint8
			if snap.allDefault {
				origVal = defaultLightByte
			} else {
				origVal = snap.orig[idx]
			}
			if cur == nil {
				curVal = defaultLightByte
			} else {
				curVal = cur[idx]
			}
			var origR, curR uint16
			if snap.origRGB != nil {
				origR = snap.origRGB[idx]
			}
			if curRGB != nil {
				curR = curRGB[idx]
			}
			if origVal == curVal && origR == curR {
				return
			}
			var dx, dy, dz int
			if lx == 0 {
				dx = -1
			} else if lx == n-1 {
				dx = 1
			}
			if ly == 0 {
				dy = -1
			} else if ly == n-1 {
				dy = 1
			}
			if lz == 0 {
				dz = -1
			} else if lz == n-1 {
				dz = 1
			}
			oxs := [2]int{0, dx}
			oys := [2]int{0, dy}
			ozs := [2]int{0, dz}
			nx, ny, nz := 1, 1, 1
			if dx != 0 {
				nx = 2
			}
			if dy != 0 {
				ny = 2
			}
			if dz != 0 {
				nz = 2
			}
			for ix := range nx {
				for iy := range ny {
					for iz := range nz {
						if ix == 0 && iy == 0 && iz == 0 {
							continue
						}
						bit := (oxs[ix]+1)*9 + (oys[iy]+1)*3 + (ozs[iz] + 1)
						nbMask |= 1 << uint(bit)
					}
				}
			}
		}

		// Scan only the 6 boundary faces (instead of all n^3 voxels).
		for a := range n {
			for b := range n {
				checkVoxel(0, a, b)
				checkVoxel(n-1, a, b)
			}
		}
		for a := 1; a < n-1; a++ {
			for b := range n {
				checkVoxel(a, 0, b)
				checkVoxel(a, n-1, b)
			}
		}
		for a := 1; a < n-1; a++ {
			for b := 1; b < n-1; b++ {
				checkVoxel(a, b, 0)
				checkVoxel(a, b, n-1)
			}
		}

		if nbMask != 0 {
			for dx := -1; dx <= 1; dx++ {
				for dy := -1; dy <= 1; dy++ {
					for dz := -1; dz <= 1; dz++ {
						if dx == 0 && dy == 0 && dz == 0 {
							continue
						}
						bit := (dx+1)*9 + (dy+1)*3 + (dz + 1)
						if nbMask&(1<<uint(bit)) != 0 {
							ncc := ChunkCoord{X: snap.cc.X + dx, Y: snap.cc.Y + dy, Z: snap.cc.Z + dz}
							if nch := w.chunks[ncc]; nch != nil && nch.nonAir > 0 {
								w.markDirtyChunk(nch)
							}
						}
					}
				}
			}
		}
	}
	w.resetEditSnaps()
}

func (w *World) updateBlockLightOnEdit(pos BlockCoord, oldOp, newOp, oldEm, newEm uint8) {
	w.lightAddQ = w.lightAddQ[:0]
	w.lightRemQ = w.lightRemQ[:0]
	w.lightSeed = w.lightSeed[:0]

	oldBlk := w.blockLightRaw(pos)

	if newOp > oldOp || newEm < oldEm {
		// Light may decrease: remove dependent light first, then re-seed and flood.
		if oldBlk > 0 {
			w.setBlockLightTracked(pos, 0)
			w.lightRemQ = append(w.lightRemQ, lightRemNode{pos: pos, val: oldBlk})
			w.runBlockRemBFS()
		}
		if newEm > 0 {
			w.lightSeed = append(w.lightSeed, pos)
		}
		if newOp < MaxLightLevel {
			for _, step := range faceSteps {
				nb := pos.Add(step)
				if w.blockLightRaw(nb) > 1 {
					w.lightAddQ = append(w.lightAddQ, nb)
				}
			}
		}
		for _, s := range w.lightSeed {
			em := w.blockEmissiveAt(s)
			if em > w.blockLightRaw(s) {
				w.setBlockLightTracked(s, em)
				w.lightAddQ = append(w.lightAddQ, s)
			}
		}
		if len(w.lightAddQ) > 0 {
			w.runBlockAddBFS(true)
		}
		return
	}

	// Monotonic increase case (newOp <= oldOp && newEm >= oldEm).
	if newEm > oldBlk {
		w.setBlockLightTracked(pos, newEm)
		w.lightAddQ = append(w.lightAddQ, pos)
	}
	if newOp < oldOp && newOp < MaxLightLevel {
		for _, step := range faceSteps {
			nb := pos.Add(step)
			if w.blockLightRaw(nb) > 1 {
				w.lightAddQ = append(w.lightAddQ, nb)
			}
		}
	}
	if len(w.lightAddQ) > 0 {
		w.runBlockAddBFS(true)
	}
}

func (w *World) runBlockRemBFS() {
	for head := 0; head < len(w.lightRemQ); head++ {
		node := w.lightRemQ[head]
		uCanReceive := w.blockOpacityAt(node.pos) < MaxLightLevel
		for _, step := range faceSteps {
			nb := node.pos.Add(step)
			nbVal := w.blockLightRaw(nb)
			if nbVal == 0 {
				continue
			}
			if nbVal < node.val {
				w.setBlockLightTracked(nb, 0)
				w.lightRemQ = append(w.lightRemQ, lightRemNode{pos: nb, val: nbVal})
				if w.blockEmissiveAt(nb) > 0 {
					w.lightSeed = append(w.lightSeed, nb)
				}
			} else if uCanReceive {
				w.lightAddQ = append(w.lightAddQ, nb)
			}
		}
	}
	w.lightRemQ = w.lightRemQ[:0]
}

func (w *World) setAirLightByteAt(cc ChunkCoord, al *airLightChunk, idx int, val uint8) {
	if al == nil {
		if val == defaultLightByte {
			return
		}
		al = &airLightChunk{
			light: newLightSlice(w.chunkSize),
		}
		w.airLight[cc] = al
		if w.lightCacheOK && w.lightCacheCC == cc {
			w.lightCacheAl = al
		}
	}
	old := al.light[idx]
	if old == val {
		return
	}
	var rgb uint16
	if al.rgbLight != nil {
		rgb = al.rgbLight[idx]
	}
	wasDef := old == defaultLightByte && rgb == 0
	nowDef := val == defaultLightByte && rgb == 0
	if wasDef && !nowDef {
		al.nonDefault++
	} else if !wasDef && nowDef {
		al.nonDefault--
	}
	al.light[idx] = val
	if al.nonDefault == 0 {
		w.deleteAirLightChunk(cc, al)
	}
}

func (w *World) runBlockAddBFS(tracked bool) {
	n := w.chunkSize
	shift := w.shift
	mask := w.mask
	reg := w.registry

	for head := 0; head < len(w.lightAddQ); head++ {
		u := w.lightAddQ[head]
		ucc := ChunkCoord{X: u.X >> shift, Y: u.Y >> shift, Z: u.Z >> shift}
		uch, ual := w.lookupLightChunk(ucc)
		var lu uint8
		uidx := ((u.Y&mask)*n+(u.Z&mask))*n + (u.X & mask)
		if uch != nil {
			lu = uch.light[uidx] & 0x0F
		} else if ual != nil {
			lu = ual.light[uidx] & 0x0F
		}
		if lu <= 1 {
			continue
		}
		for _, step := range faceSteps {
			v := u.Add(step)
			vcc := ChunkCoord{X: v.X >> shift, Y: v.Y >> shift, Z: v.Z >> shift}
			vch, val := w.lookupLightChunk(vcc)
			vidx := ((v.Y&mask)*n+(v.Z&mask))*n + (v.X & mask)
			var op uint8
			var oldByte uint8 = defaultLightByte
			if vch != nil {
				id := vch.blocks.get(vidx)
				if id != Air {
					op = reg.LightOpacity(id)
					if op >= MaxLightLevel {
						continue
					}
				}
				oldByte = vch.light[vidx]
			} else if val != nil {
				oldByte = val.light[vidx]
			}
			c := op
			if c < 1 {
				c = 1
			}
			if lu <= c {
				continue
			}
			cand := lu - c
			if cand > oldByte&0x0F {
				nw := (oldByte & 0xF0) | cand
				if tracked {
					w.recordChunkSnap(vcc, vch, val)
				}
				if vch != nil {
					vch.light[vidx] = nw
				} else {
					w.setAirLightByteAt(vcc, val, vidx, nw)
				}
				w.lightAddQ = append(w.lightAddQ, v)
			}
		}
	}
	w.lightAddQ = w.lightAddQ[:0]
}

func (w *World) updateRGBLightOnEdit(pos BlockCoord, oldOp, newOp uint8, oldRGB, newRGB uint16) {
	for chIdx := range 3 {
		oldEm := rgbChannel(oldRGB, chIdx)
		newEm := rgbChannel(newRGB, chIdx)
		if oldOp == newOp && oldEm == newEm {
			continue
		}
		w.updateRGBChannelOnEdit(pos, chIdx, oldOp, newOp, oldEm, newEm)
	}
}

func (w *World) updateRGBChannelOnEdit(pos BlockCoord, chIdx int, oldOp, newOp, oldEm, newEm uint8) {
	w.lightAddQ = w.lightAddQ[:0]
	w.lightRemQ = w.lightRemQ[:0]
	w.lightSeed = w.lightSeed[:0]

	oldVal := w.rgbChannelRaw(pos, chIdx)

	if newOp > oldOp || newEm < oldEm {
		if oldVal > 0 {
			w.setRGBChannelTracked(pos, chIdx, 0)
			w.lightRemQ = append(w.lightRemQ, lightRemNode{pos: pos, val: oldVal})
			w.runRGBRemBFS(chIdx)
		}
		if newEm > 0 {
			w.lightSeed = append(w.lightSeed, pos)
		}
		if newOp < MaxLightLevel {
			for _, step := range faceSteps {
				nb := pos.Add(step)
				if w.rgbChannelRaw(nb, chIdx) > 1 {
					w.lightAddQ = append(w.lightAddQ, nb)
				}
			}
		}
		for _, s := range w.lightSeed {
			em := w.blockEmissiveRGBChannelAt(s, chIdx)
			if em > w.rgbChannelRaw(s, chIdx) {
				w.setRGBChannelTracked(s, chIdx, em)
				w.lightAddQ = append(w.lightAddQ, s)
			}
		}
		if len(w.lightAddQ) > 0 {
			w.runRGBAddBFS(chIdx, true)
		}
		return
	}

	if newEm > oldVal {
		w.setRGBChannelTracked(pos, chIdx, newEm)
		w.lightAddQ = append(w.lightAddQ, pos)
	}
	if newOp < oldOp && newOp < MaxLightLevel {
		for _, step := range faceSteps {
			nb := pos.Add(step)
			if w.rgbChannelRaw(nb, chIdx) > 1 {
				w.lightAddQ = append(w.lightAddQ, nb)
			}
		}
	}
	if len(w.lightAddQ) > 0 {
		w.runRGBAddBFS(chIdx, true)
	}
}

func (w *World) runRGBRemBFS(chIdx int) {
	for head := 0; head < len(w.lightRemQ); head++ {
		node := w.lightRemQ[head]
		uCanReceive := w.blockOpacityAt(node.pos) < MaxLightLevel
		for _, step := range faceSteps {
			nb := node.pos.Add(step)
			nbVal := w.rgbChannelRaw(nb, chIdx)
			if nbVal == 0 {
				continue
			}
			if nbVal < node.val {
				w.setRGBChannelTracked(nb, chIdx, 0)
				w.lightRemQ = append(w.lightRemQ, lightRemNode{pos: nb, val: nbVal})
				if w.blockEmissiveRGBChannelAt(nb, chIdx) > 0 {
					w.lightSeed = append(w.lightSeed, nb)
				}
			} else if uCanReceive {
				w.lightAddQ = append(w.lightAddQ, nb)
			}
		}
	}
	w.lightRemQ = w.lightRemQ[:0]
}

func (w *World) runRGBAddBFS(chIdx int, tracked bool) {
	n := w.chunkSize
	shift := w.shift
	mask := w.mask
	reg := w.registry

	for head := 0; head < len(w.lightAddQ); head++ {
		u := w.lightAddQ[head]
		ucc := ChunkCoord{X: u.X >> shift, Y: u.Y >> shift, Z: u.Z >> shift}
		uch, ual := w.lookupLightChunk(ucc)
		uidx := ((u.Y&mask)*n+(u.Z&mask))*n + (u.X & mask)
		var lu uint8
		if uch != nil && uch.rgbLight != nil {
			lu = rgbChannel(uch.rgbLight[uidx], chIdx)
		} else if ual != nil && ual.rgbLight != nil {
			lu = rgbChannel(ual.rgbLight[uidx], chIdx)
		}
		if lu <= 1 {
			continue
		}
		for _, step := range faceSteps {
			v := u.Add(step)
			vcc := ChunkCoord{X: v.X >> shift, Y: v.Y >> shift, Z: v.Z >> shift}
			vch, val := w.lookupLightChunk(vcc)
			vidx := ((v.Y&mask)*n+(v.Z&mask))*n + (v.X & mask)
			var op uint8
			var oldRGB uint16
			if vch != nil {
				id := vch.blocks.get(vidx)
				if id != Air {
					op = reg.LightOpacity(id)
					if op >= MaxLightLevel {
						continue
					}
				}
				if vch.rgbLight != nil {
					oldRGB = vch.rgbLight[vidx]
				}
			} else if val != nil && val.rgbLight != nil {
				oldRGB = val.rgbLight[vidx]
			}
			c := op
			if c < 1 {
				c = 1
			}
			if lu <= c {
				continue
			}
			cand := lu - c
			if cand > rgbChannel(oldRGB, chIdx) {
				nw := setRGBChannel(oldRGB, chIdx, cand)
				if tracked {
					w.recordChunkSnap(vcc, vch, val)
				}
				w.setRGBAtChunk(vcc, vch, val, vidx, nw)
				w.lightAddQ = append(w.lightAddQ, v)
			}
		}
	}
	w.lightAddQ = w.lightAddQ[:0]
}

func (w *World) updateSkyLightOnEdit(pos BlockCoord, oldOp, newOp uint8) {
	minY := w.minChunkY << w.shift
	if pos.Y < minY {
		return
	}

	w.lightAddQ = w.lightAddQ[:0]
	w.lightRemQ = w.lightRemQ[:0]

	if newOp > oldOp {
		oldSky := w.skyLightRaw(pos)
		if oldSky > 0 {
			w.setSkyTracked(pos, 0)
			w.lightRemQ = append(w.lightRemQ, lightRemNode{pos: pos, val: oldSky})
			w.runSkyRemBFS(minY)
		}
		if newOp < MaxLightLevel {
			for _, step := range faceSteps {
				nb := pos.Add(step)
				if nb.Y < minY {
					continue
				}
				if w.skyLightRaw(nb) > 0 {
					w.lightAddQ = append(w.lightAddQ, nb)
				}
			}
		}
		if len(w.lightAddQ) > 0 {
			w.runSkyAddBFS(minY, true)
		}
		return
	}

	// newOp < oldOp: sky light can only increase.
	for _, step := range faceSteps {
		nb := pos.Add(step)
		if nb.Y < minY {
			continue
		}
		if w.skyLightRaw(nb) > 0 {
			w.lightAddQ = append(w.lightAddQ, nb)
		}
	}
	if len(w.lightAddQ) > 0 {
		w.runSkyAddBFS(minY, true)
	}
}

func (w *World) runSkyRemBFS(minY int) {
	for head := 0; head < len(w.lightRemQ); head++ {
		node := w.lightRemQ[head]
		uCanReceive := w.blockOpacityAt(node.pos) < MaxLightLevel
		for dir, step := range faceSteps {
			nb := node.pos.Add(step)
			if nb.Y < minY {
				continue
			}
			nbSky := w.skyLightRaw(nb)
			if nbSky == 0 {
				continue
			}
			if Face(dir) == FaceNegY && node.val == MaxLightLevel && nbSky == MaxLightLevel {
				// Direct sunlight column going straight down loses sky=15.
				w.setSkyTracked(nb, 0)
				w.lightRemQ = append(w.lightRemQ, lightRemNode{pos: nb, val: MaxLightLevel})
			} else if nbSky < node.val {
				w.setSkyTracked(nb, 0)
				w.lightRemQ = append(w.lightRemQ, lightRemNode{pos: nb, val: nbSky})
			} else if uCanReceive {
				w.lightAddQ = append(w.lightAddQ, nb)
			}
		}
	}
	w.lightRemQ = w.lightRemQ[:0]
}

func (w *World) runSkyAddBFS(minY int, tracked bool) {
	n := w.chunkSize
	shift := w.shift
	mask := w.mask
	reg := w.registry

	for head := 0; head < len(w.lightAddQ); head++ {
		u := w.lightAddQ[head]
		ucc := ChunkCoord{X: u.X >> shift, Y: u.Y >> shift, Z: u.Z >> shift}
		uch, ual := w.lookupLightChunk(ucc)
		uidx := ((u.Y&mask)*n+(u.Z&mask))*n + (u.X & mask)
		var lu uint8 = MaxLightLevel
		if uch != nil {
			lu = uch.light[uidx] >> 4
		} else if ual != nil {
			lu = ual.light[uidx] >> 4
		}
		if lu <= 1 {
			continue
		}
		for dir, step := range faceSteps {
			v := u.Add(step)
			if v.Y < minY {
				continue
			}
			vcc := ChunkCoord{X: v.X >> shift, Y: v.Y >> shift, Z: v.Z >> shift}
			vch, val := w.lookupLightChunk(vcc)
			vidx := ((v.Y&mask)*n+(v.Z&mask))*n + (v.X & mask)
			var op uint8
			var oldByte uint8 = defaultLightByte
			if vch != nil {
				id := vch.blocks.get(vidx)
				if id != Air {
					op = reg.LightOpacity(id)
					if op >= MaxLightLevel {
						continue
					}
				}
				oldByte = vch.light[vidx]
			} else if val != nil {
				oldByte = val.light[vidx]
			}
			var cand uint8
			if Face(dir) == FaceNegY && lu == MaxLightLevel && op == 0 {
				cand = MaxLightLevel
			} else {
				c := op
				if c < 1 {
					c = 1
				}
				if lu <= c {
					continue
				}
				cand = lu - c
			}
			if cand > oldByte>>4 {
				nw := (cand << 4) | (oldByte & 0x0F)
				if tracked {
					w.recordChunkSnap(vcc, vch, val)
				}
				if vch != nil {
					vch.light[vidx] = nw
				} else {
					w.setAirLightByteAt(vcc, val, vidx, nw)
				}
				w.lightAddQ = append(w.lightAddQ, v)
			}
		}
	}
	w.lightAddQ = w.lightAddQ[:0]
}

// markLightAffectedChunks marks any existing non-empty chunk whose mesh vertex
// lighting (flat or smooth) can sample pos.
func (w *World) markLightAffectedChunks(pos BlockCoord) {
	cc, lx, ly, lz := w.BlockToChunk(pos)
	if ch := w.chunks[cc]; ch != nil && ch.nonAir > 0 {
		w.markDirtyChunk(ch)
	}

	n := w.chunkSize
	var dx, dy, dz int
	if lx == 0 {
		dx = -1
	} else if lx == n-1 {
		dx = 1
	}
	if ly == 0 {
		dy = -1
	} else if ly == n-1 {
		dy = 1
	}
	if lz == 0 {
		dz = -1
	} else if lz == n-1 {
		dz = 1
	}
	if dx == 0 && dy == 0 && dz == 0 {
		return
	}

	// Mark face-, edge-, and corner-adjacent existing non-empty chunks so both
	// flat and smooth cross-chunk vertex lighting rebuild cleanly.
	oxs := [2]int{0, dx}
	oys := [2]int{0, dy}
	ozs := [2]int{0, dz}
	nx := 1
	if dx != 0 {
		nx = 2
	}
	ny := 1
	if dy != 0 {
		ny = 2
	}
	nz := 1
	if dz != 0 {
		nz = 2
	}
	for ix := range nx {
		for iy := range ny {
			for iz := range nz {
				if ix == 0 && iy == 0 && iz == 0 {
					continue
				}
				ncc := ChunkCoord{X: cc.X + oxs[ix], Y: cc.Y + oys[iy], Z: cc.Z + ozs[iz]}
				if nch := w.chunks[ncc]; nch != nil && nch.nonAir > 0 {
					w.markDirtyChunk(nch)
				}
			}
		}
	}
}

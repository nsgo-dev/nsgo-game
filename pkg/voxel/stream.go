package voxel

import (
	"cmp"
	"fmt"
	"slices"
)

// ChunkData describes a generated chunk ready to insert into a [World] or
// pre-light off-world with [PrepareChunks].
//
// Blocks holds ChunkSize^3 [BlockID] values in (y, z, x) order
// (index = (y*ChunkSize + z)*ChunkSize + x). A nil or empty Blocks slice
// represents an all-[Air] chunk.
//
// States optionally holds ChunkSize^3 [BlockState] values in the same order
// (nil or empty leaves all voxel states at 0).
type ChunkData struct {
	Coord  ChunkCoord
	Blocks []BlockID
	States []BlockState
}

type preparedChunk struct {
	coord                ChunkCoord
	blocks               palettedBlocks
	states               []BlockState
	nonZeroStates        int
	light                []uint8
	rgbLight             []uint16
	nonAir               int
	hasEmissive          bool
	hasRGBEmissive       bool
	hasShadowedPermeable bool
}

// PreparedChunks holds one or more chunks whose internal sky and block light
// have been computed off-world by [PrepareChunks].
//
// Insert it once into a matching [World] with [World.InsertPreparedChunks] to
// stitch lighting and dirty state across boundaries with existing chunks.
type PreparedChunks struct {
	chunkSize int
	chunks    []preparedChunk
	consumed  bool
}

// ChunkSize returns the cubic chunk edge length the batch was prepared for.
func (p *PreparedChunks) ChunkSize() int {
	if p == nil {
		return 0
	}
	return p.chunkSize
}

// Len returns the number of chunk entries in the batch (including any all-Air entries).
func (p *PreparedChunks) Len() int {
	if p == nil {
		return 0
	}
	return len(p.chunks)
}

// PrepareChunks copies chunks and computes their internal sky and block light
// off-world using reg. It is safe to call from worker goroutines concurrently
// as long as reg is not modified concurrently.
//
// Pass a full vertical column of chunks in one call so vertical sky-light
// tracing runs once across the whole column. Insert the returned batch into a
// [World] with matching ChunkSize and Registry via [World.InsertPreparedChunks].
func PrepareChunks(chunkSize int, reg *Registry, chunks ...ChunkData) (*PreparedChunks, error) {
	if !ValidChunkSize(chunkSize) {
		return nil, fmt.Errorf("voxel: chunk size %d must be a power of two between %d and %d", chunkSize, MinChunkSize, MaxChunkSize)
	}
	if reg == nil {
		reg = NewRegistry()
	}

	vol := chunkSize * chunkSize * chunkSize
	seen := make(map[ChunkCoord]struct{}, len(chunks))
	for i, cd := range chunks {
		if _, dup := seen[cd.Coord]; dup {
			return nil, fmt.Errorf("voxel: duplicate chunk coordinate %+v at index %d", cd.Coord, i)
		}
		seen[cd.Coord] = struct{}{}
		if len(cd.Blocks) != 0 && len(cd.Blocks) != vol {
			return nil, fmt.Errorf("voxel: chunk %+v has %d blocks, want 0 or %d", cd.Coord, len(cd.Blocks), vol)
		}
		if len(cd.States) != 0 && len(cd.States) != vol {
			return nil, fmt.Errorf("voxel: chunk %+v has %d states, want 0 or %d", cd.Coord, len(cd.States), vol)
		}
	}

	p := &PreparedChunks{
		chunkSize: chunkSize,
		chunks:    make([]preparedChunk, len(chunks)),
	}
	if len(chunks) == 0 {
		return p, nil
	}

	byCoord := make(map[ChunkCoord]*preparedChunk, len(chunks))
	hasAnyNonAir := false
	hasAnyEmissive := false
	hasAnyRGBEmissive := false

	for i, cd := range chunks {
		pc := &p.chunks[i]
		pc.coord = cd.Coord
		if len(cd.Blocks) == 0 {
			continue
		}
		nonAir := 0
		hasEm := false
		hasRGB := false
		for _, id := range cd.Blocks {
			if id != Air {
				nonAir++
				if !hasEm && reg.scalarEmissive(id) > 0 {
					hasEm = true
				}
				if !hasRGB && reg.emissiveRGBPacked(id) != 0 {
					hasRGB = true
				}
			}
		}
		if nonAir == 0 {
			continue
		}
		pc.blocks = newPalettedBlocksFromSlice(cd.Blocks)
		if len(cd.States) > 0 {
			nz := 0
			for idx, st := range cd.States {
				if st != 0 && cd.Blocks[idx] != Air {
					nz++
				}
			}
			if nz > 0 {
				stSlice := make([]BlockState, vol)
				for idx, st := range cd.States {
					if st != 0 && cd.Blocks[idx] != Air {
						stSlice[idx] = st
					}
				}
				pc.states = stSlice
				pc.nonZeroStates = nz
			}
		}
		pc.light = newLightSlice(chunkSize)
		pc.nonAir = nonAir
		pc.hasEmissive = hasEm
		pc.hasRGBEmissive = hasRGB
		byCoord[cd.Coord] = pc
		hasAnyNonAir = true
		if hasEm {
			hasAnyEmissive = true
		}
		if hasRGB {
			hasAnyRGBEmissive = true
		}
	}

	if !hasAnyNonAir {
		return p, nil
	}

	prepareSkyLight(chunkSize, reg, p.chunks, byCoord)
	if hasAnyEmissive {
		prepareBlockLight(chunkSize, reg, p.chunks, byCoord)
	}
	if hasAnyRGBEmissive {
		prepareRGBLight(chunkSize, reg, p.chunks, byCoord)
	}

	return p, nil
}

func prepareSkyLight(n int, reg *Registry, chunks []preparedChunk, byCoord map[ChunkCoord]*preparedChunk) {
	// Group non-empty chunks by (cx, cz) column and sort each column top-down.
	cols := make(map[chunkColumn][]*preparedChunk, len(byCoord))
	for i := range chunks {
		pc := &chunks[i]
		if pc.nonAir == 0 {
			continue
		}
		col := chunkColumn{x: pc.coord.X, z: pc.coord.Z}
		cols[col] = append(cols[col], pc)
	}

	var blockedBuf [MaxChunkSize * MaxChunkSize]bool
	blocked := blockedBuf[:n*n]

	// Pass 1: trace direct sunlight straight down each column inside the batch.
	// Voxels above the highest attenuating block keep sky=15; voxels at or below
	// it are cleared to sky=0.
	hasAnyShadowedPermeable := false
	for _, list := range cols {
		if len(list) > 1 {
			slices.SortFunc(list, func(a, b *preparedChunk) int {
				return cmp.Compare(b.coord.Y, a.coord.Y)
			})
		}
		clear(blocked)
		for _, pc := range list {
			blocks := &pc.blocks
			light := pc.light
			hasPerm := false
			for ly := n - 1; ly >= 0; ly-- {
				yOff := ly * n * n
				for lz := range n {
					rowOff := yOff + lz*n
					bOff := lz * n
					for lx := range n {
						colIdx := bOff + lx
						idx := rowOff + lx
						if !blocked[colIdx] {
							id := blocks.get(idx)
							if id != Air {
								op := reg.LightOpacity(id)
								if op > 0 {
									blocked[colIdx] = true
									light[idx] = 0
									if op < MaxLightLevel {
										hasPerm = true
									}
								}
							}
						} else {
							light[idx] = 0
							if !hasPerm {
								id := blocks.get(idx)
								if id == Air || reg.LightOpacity(id) < MaxLightLevel {
									hasPerm = true
								}
							}
						}
					}
				}
			}
			pc.hasShadowedPermeable = hasPerm
			if hasPerm {
				hasAnyShadowedPermeable = true
			}
		}
	}

	if !hasAnyShadowedPermeable {
		return
	}

	// Shift/mask for fast world <-> chunk conversion.
	shift := uint(0)
	for (1 << shift) < n {
		shift++
	}
	mask := n - 1

	var lastCC ChunkCoord
	var lastPC *preparedChunk
	lookup := func(cc ChunkCoord) *preparedChunk {
		if lastPC != nil && lastCC == cc {
			return lastPC
		}
		pc := byCoord[cc]
		lastCC = cc
		lastPC = pc
		return pc
	}

	var addQ []BlockCoord

	// Pass 2: seed BFS only from direct sky=15 voxels INSIDE the batch so
	// pre-lighting never overestimates sky light when inserted beside solid
	// neighbors.
	for i := range chunks {
		pc := &chunks[i]
		if !pc.hasShadowedPermeable {
			continue
		}
		baseX := pc.coord.X << shift
		baseY := pc.coord.Y << shift
		baseZ := pc.coord.Z << shift
		blocks := &pc.blocks
		light := pc.light
		for ly := range n {
			wy := baseY + ly
			yOff := ly * n * n
			for lz := range n {
				wz := baseZ + lz
				rowOff := yOff + lz*n
				for lx := range n {
					idx := rowOff + lx
					if unpackSky(light[idx]) != 0 {
						continue
					}
					op := reg.LightOpacity(blocks.get(idx))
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
					wx := baseX + lx
					hasDirect := false
					// Check in-chunk neighbors directly first, falling back to byCoord at chunk borders.
					if lx > 0 {
						if unpackSky(light[idx-1]) == MaxLightLevel {
							hasDirect = true
						}
					} else if nb := lookup(ChunkCoord{X: pc.coord.X - 1, Y: pc.coord.Y, Z: pc.coord.Z}); nb != nil {
						if unpackSky(nb.light[rowOff+(n-1)]) == MaxLightLevel {
							hasDirect = true
						}
					}
					if !hasDirect {
						if lx < n-1 {
							if unpackSky(light[idx+1]) == MaxLightLevel {
								hasDirect = true
							}
						} else if nb := lookup(ChunkCoord{X: pc.coord.X + 1, Y: pc.coord.Y, Z: pc.coord.Z}); nb != nil {
							if unpackSky(nb.light[rowOff]) == MaxLightLevel {
								hasDirect = true
							}
						}
					}
					if !hasDirect {
						if ly > 0 {
							if unpackSky(light[idx-n*n]) == MaxLightLevel {
								hasDirect = true
							}
						} else if nb := lookup(ChunkCoord{X: pc.coord.X, Y: pc.coord.Y - 1, Z: pc.coord.Z}); nb != nil {
							if unpackSky(nb.light[((n-1)*n+lz)*n+lx]) == MaxLightLevel {
								hasDirect = true
							}
						}
					}
					if !hasDirect {
						if ly < n-1 {
							if unpackSky(light[idx+n*n]) == MaxLightLevel {
								hasDirect = true
							}
						} else if nb := lookup(ChunkCoord{X: pc.coord.X, Y: pc.coord.Y + 1, Z: pc.coord.Z}); nb != nil {
							if unpackSky(nb.light[lz*n+lx]) == MaxLightLevel {
								hasDirect = true
							}
						}
					}
					if !hasDirect {
						if lz > 0 {
							if unpackSky(light[idx-n]) == MaxLightLevel {
								hasDirect = true
							}
						} else if nb := lookup(ChunkCoord{X: pc.coord.X, Y: pc.coord.Y, Z: pc.coord.Z - 1}); nb != nil {
							if unpackSky(nb.light[yOff+(n-1)*n+lx]) == MaxLightLevel {
								hasDirect = true
							}
						}
					}
					if !hasDirect {
						if lz < n-1 {
							if unpackSky(light[idx+n]) == MaxLightLevel {
								hasDirect = true
							}
						} else if nb := lookup(ChunkCoord{X: pc.coord.X, Y: pc.coord.Y, Z: pc.coord.Z + 1}); nb != nil {
							if unpackSky(nb.light[yOff+lx]) == MaxLightLevel {
								hasDirect = true
							}
						}
					}
					if hasDirect {
						light[idx] = (MaxLightLevel - c) << 4
						addQ = append(addQ, BlockCoord{X: wx, Y: wy, Z: wz})
					}
				}
			}
		}
	}

	// Pass 3: flood fill sky light strictly within byCoord.
	for head := 0; head < len(addQ); head++ {
		u := addQ[head]
		ucc := ChunkCoord{X: u.X >> shift, Y: u.Y >> shift, Z: u.Z >> shift}
		upc := lookup(ucc)
		if upc == nil {
			continue
		}
		lu := unpackSky(upc.light[((u.Y&mask)*n+(u.Z&mask))*n+(u.X&mask)])
		if lu <= 1 {
			continue
		}
		for _, step := range faceSteps {
			v := u.Add(step)
			vcc := ChunkCoord{X: v.X >> shift, Y: v.Y >> shift, Z: v.Z >> shift}
			vpc := lookup(vcc)
			if vpc == nil {
				continue
			}
			vidx := ((v.Y&mask)*n+(v.Z&mask))*n + (v.X & mask)
			op := reg.LightOpacity(vpc.blocks.get(vidx))
			if op >= MaxLightLevel {
				continue
			}
			c := op
			if c < 1 {
				c = 1
			}
			if lu <= c {
				continue
			}
			cand := lu - c
			if cand > unpackSky(vpc.light[vidx]) {
				vpc.light[vidx] = (cand << 4) | (vpc.light[vidx] & 0x0F)
				addQ = append(addQ, v)
			}
		}
	}
}

func prepareBlockLight(n int, reg *Registry, chunks []preparedChunk, byCoord map[ChunkCoord]*preparedChunk) {
	shift := uint(0)
	for (1 << shift) < n {
		shift++
	}
	mask := n - 1

	var addQ []BlockCoord
	for i := range chunks {
		pc := &chunks[i]
		if !pc.hasEmissive {
			continue
		}
		baseX := pc.coord.X << shift
		baseY := pc.coord.Y << shift
		baseZ := pc.coord.Z << shift
		blocks := &pc.blocks
		light := pc.light
		for ly := range n {
			wy := baseY + ly
			yOff := ly * n * n
			for lz := range n {
				wz := baseZ + lz
				rowOff := yOff + lz*n
				for lx := range n {
					idx := rowOff + lx
					id := blocks.get(idx)
					if id == Air {
						continue
					}
					em := reg.scalarEmissive(id)
					if em == 0 {
						continue
					}
					light[idx] = (light[idx] & 0xF0) | em
					addQ = append(addQ, BlockCoord{X: baseX + lx, Y: wy, Z: wz})
				}
			}
		}
	}

	var lastCC ChunkCoord
	var lastPC *preparedChunk
	lookup := func(cc ChunkCoord) *preparedChunk {
		if lastPC != nil && lastCC == cc {
			return lastPC
		}
		pc := byCoord[cc]
		lastCC = cc
		lastPC = pc
		return pc
	}

	for head := 0; head < len(addQ); head++ {
		u := addQ[head]
		ucc := ChunkCoord{X: u.X >> shift, Y: u.Y >> shift, Z: u.Z >> shift}
		upc := lookup(ucc)
		if upc == nil {
			continue
		}
		lu := unpackBlock(upc.light[((u.Y&mask)*n+(u.Z&mask))*n+(u.X&mask)])
		if lu <= 1 {
			continue
		}
		for _, step := range faceSteps {
			v := u.Add(step)
			vcc := ChunkCoord{X: v.X >> shift, Y: v.Y >> shift, Z: v.Z >> shift}
			vpc := lookup(vcc)
			if vpc == nil {
				continue
			}
			vidx := ((v.Y&mask)*n+(v.Z&mask))*n + (v.X & mask)
			op := reg.LightOpacity(vpc.blocks.get(vidx))
			if op >= MaxLightLevel {
				continue
			}
			c := op
			if c < 1 {
				c = 1
			}
			if lu <= c {
				continue
			}
			cand := lu - c
			if cand > unpackBlock(vpc.light[vidx]) {
				vpc.light[vidx] = (vpc.light[vidx] & 0xF0) | cand
				addQ = append(addQ, v)
			}
		}
	}
}

func prepareRGBLight(n int, reg *Registry, chunks []preparedChunk, byCoord map[ChunkCoord]*preparedChunk) {
	shift := uint(0)
	for (1 << shift) < n {
		shift++
	}
	mask := n - 1
	vol := n * n * n

	var seeds [3][]BlockCoord
	for i := range chunks {
		pc := &chunks[i]
		if !pc.hasRGBEmissive {
			continue
		}
		baseX := pc.coord.X << shift
		baseY := pc.coord.Y << shift
		baseZ := pc.coord.Z << shift
		blocks := &pc.blocks
		for ly := range n {
			wy := baseY + ly
			yOff := ly * n * n
			for lz := range n {
				wz := baseZ + lz
				rowOff := yOff + lz*n
				for lx := range n {
					idx := rowOff + lx
					id := blocks.get(idx)
					if id == Air {
						continue
					}
					rgb := reg.emissiveRGBPacked(id)
					if rgb == 0 {
						continue
					}
					if pc.rgbLight == nil {
						pc.rgbLight = acquireRGBSlice(vol)
					}
					pc.rgbLight[idx] = rgb
					pos := BlockCoord{X: baseX + lx, Y: wy, Z: wz}
					for c := range 3 {
						if rgbChannel(rgb, c) > 0 {
							seeds[c] = append(seeds[c], pos)
						}
					}
				}
			}
		}
	}

	var lastCC ChunkCoord
	var lastPC *preparedChunk
	lookup := func(cc ChunkCoord) *preparedChunk {
		if lastPC != nil && lastCC == cc {
			return lastPC
		}
		pc := byCoord[cc]
		lastCC = cc
		lastPC = pc
		return pc
	}

	for chIdx := range 3 {
		addQ := seeds[chIdx]
		for head := 0; head < len(addQ); head++ {
			u := addQ[head]
			ucc := ChunkCoord{X: u.X >> shift, Y: u.Y >> shift, Z: u.Z >> shift}
			upc := lookup(ucc)
			if upc == nil || upc.rgbLight == nil {
				continue
			}
			lu := rgbChannel(upc.rgbLight[((u.Y&mask)*n+(u.Z&mask))*n+(u.X&mask)], chIdx)
			if lu <= 1 {
				continue
			}
			for _, step := range faceSteps {
				v := u.Add(step)
				vcc := ChunkCoord{X: v.X >> shift, Y: v.Y >> shift, Z: v.Z >> shift}
				vpc := lookup(vcc)
				if vpc == nil {
					continue
				}
				vidx := ((v.Y&mask)*n+(v.Z&mask))*n + (v.X & mask)
				op := reg.LightOpacity(vpc.blocks.get(vidx))
				if op >= MaxLightLevel {
					continue
				}
				c := op
				if c < 1 {
					c = 1
				}
				if lu <= c {
					continue
				}
				cand := lu - c
				var oldRGB uint16
				if vpc.rgbLight != nil {
					oldRGB = vpc.rgbLight[vidx]
				}
				if cand > rgbChannel(oldRGB, chIdx) {
					if vpc.rgbLight == nil {
						vpc.rgbLight = acquireRGBSlice(vol)
					}
					vpc.rgbLight[vidx] = setRGBChannel(oldRGB, chIdx, cand)
					addQ = append(addQ, v)
				}
			}
		}
	}
}

// SetChunk inserts or replaces the chunk at cc with blocks in (y, z, x) order
// (length ChunkSize^3, or nil/empty for all [Air]), updating sky and block light
// incrementally and marking affected neighbors dirty.
func (w *World) SetChunk(cc ChunkCoord, blocks []BlockID) error {
	return w.SetChunks(ChunkData{Coord: cc, Blocks: blocks})
}

// SetChunks inserts or replaces one or more chunks, lighting sky and block
// light incrementally for the new chunks and their boundaries only, and marking
// affected neighbors dirty.
//
// Passing a full vertical column of chunks in one call avoids redundant
// vertical sky-light relighting compared to inserting chunks one at a time.
// An all-[Air] entry removes any existing chunk at that coordinate without
// allocating an empty chunk; that coordinate stays dirty, so the next
// [Mesher.RemeshDirty] reports it as an Empty() mesh.
//
// A *[Chunk] previously returned by [World.Chunk] for a replaced or removed
// coordinate is detached from the world: its Size is 0, it reports Empty, and
// its accessors return [Air] and zero light. Call [World.Chunk] again to get
// the replacement.
func (w *World) SetChunks(chunks ...ChunkData) error {
	if w == nil {
		return fmt.Errorf("voxel: cannot insert chunks into nil world")
	}
	if len(chunks) == 0 {
		return nil
	}
	p, err := PrepareChunks(w.chunkSize, w.registry, chunks...)
	if err != nil {
		return err
	}
	return w.InsertPreparedChunks(p)
}

type batchEntry struct {
	oldCh    *Chunk
	oldLight []uint8
	oldRGB   []uint16
	newCh    *Chunk
}

// InsertPreparedChunks inserts a batch prepared by [PrepareChunks], taking
// ownership of its chunk buffers and stitching sky and block light only across
// boundaries with existing chunks.
//
// Returns an error if w or p is nil, p was already inserted, or p.ChunkSize()
// does not match w.ChunkSize().
func (w *World) InsertPreparedChunks(p *PreparedChunks) error {
	if w == nil {
		return fmt.Errorf("voxel: cannot insert prepared chunks into nil world")
	}
	if p == nil {
		return fmt.Errorf("voxel: cannot insert nil prepared chunks")
	}
	if p.consumed {
		return fmt.Errorf("voxel: prepared chunks have already been inserted")
	}
	if p.chunkSize != w.chunkSize {
		return fmt.Errorf("voxel: prepared chunk size %d does not match world chunk size %d", p.chunkSize, w.chunkSize)
	}
	p.consumed = true
	if len(p.chunks) == 0 {
		return nil
	}

	batch := make(map[ChunkCoord]*batchEntry, len(p.chunks))
	for i := range p.chunks {
		pc := &p.chunks[i]
		cc := pc.coord
		oldCh := w.chunks[cc]
		if pc.nonAir == 0 && oldCh == nil {
			continue
		}
		var oldLight []uint8
		var oldRGB []uint16
		if oldCh != nil {
			oldLight = oldCh.light
			oldRGB = oldCh.rgbLight
		} else if al := w.airLight[cc]; al != nil {
			oldLight = al.light
			oldRGB = al.rgbLight
		}
		var newCh *Chunk
		if pc.nonAir > 0 {
			rev := uint64(1)
			if oldCh != nil {
				rev = oldCh.revision + 1
			}
			newCh = &Chunk{
				coord:         cc,
				size:          w.chunkSize,
				blocks:        pc.blocks,
				states:        pc.states,
				nonZeroStates: pc.nonZeroStates,
				light:         pc.light,
				rgbLight:      pc.rgbLight,
				nonAir:        pc.nonAir,
				revision:      rev,
			}
			// Ownership transferred to the chunk.
			pc.blocks.release()
			pc.states = nil
			pc.nonZeroStates = 0
			pc.light = nil
			pc.rgbLight = nil
		}
		batch[cc] = &batchEntry{
			oldCh:    oldCh,
			oldLight: oldLight,
			oldRGB:   oldRGB,
			newCh:    newCh,
		}
	}

	if len(batch) == 0 {
		return nil
	}

	w.applyChunkBatch(batch)
	return nil
}

// RemoveChunk removes the chunk at cc, releasing its block and light data
// (including cached air light), updating lighting on neighboring chunks, and
// marking affected neighbors dirty so border faces remesh. The removed
// coordinate stays dirty so the next [Mesher.RemeshDirty] reports it as an
// Empty() mesh. It returns whether an allocated chunk was removed.
func (w *World) RemoveChunk(cc ChunkCoord) bool {
	return w.RemoveChunks(cc) > 0
}

// RemoveChunks removes the chunks at coords, releasing their block and light
// data (including cached air light), updating lighting on neighboring chunks,
// and marking affected neighbors dirty. Each removed coordinate stays dirty so
// the next [Mesher.RemeshDirty] reports it as an Empty() mesh, and any
// *[Chunk] previously returned by [World.Chunk] for it is detached (Size 0,
// Empty, Air and zero light). Duplicate or absent coordinates are ignored. It
// returns the number of allocated chunks removed.
func (w *World) RemoveChunks(coords ...ChunkCoord) int {
	if w == nil || len(coords) == 0 {
		return 0
	}
	batch := make(map[ChunkCoord]*batchEntry, len(coords))
	for _, cc := range coords {
		if _, dup := batch[cc]; dup {
			continue
		}
		ch := w.chunks[cc]
		if ch == nil {
			continue
		}
		batch[cc] = &batchEntry{
			oldCh:    ch,
			oldLight: ch.light,
			oldRGB:   ch.rgbLight,
			newCh:    nil,
		}
	}
	if len(batch) == 0 {
		return 0
	}
	w.applyChunkBatch(batch)
	return len(batch)
}

func (w *World) applyChunkBatch(batch map[ChunkCoord]*batchEntry) {
	hadMinChunkY := w.hasMinChunkY
	oldMinChunkY := w.minChunkY

	// Track whether minChunkY may need recomputation.
	removedAtMin := false
	minNewY := 0
	hasNewNonAir := false

	// 1. Install new chunks / remove deleted chunks and clear old airLight entries.
	for cc, entry := range batch {
		delete(w.airLight, cc)
		if entry.newCh != nil {
			w.chunks[cc] = entry.newCh
			w.markDirtyChunk(entry.newCh)
			if !hasNewNonAir || cc.Y < minNewY {
				hasNewNonAir = true
				minNewY = cc.Y
			}
		} else {
			delete(w.chunks, cc)
			// Keep the removed coordinate dirty so the next RemeshDirty reports it
			// as an Empty() mesh and mesh caches built from RemeshDirty drop it.
			w.dirty[cc] = struct{}{}
			if entry.oldCh != nil && entry.oldCh.nonAir > 0 && hadMinChunkY && cc.Y == oldMinChunkY {
				removedAtMin = true
			}
		}
	}
	w.invalidateLightCache()
	w.recomputeRGBChunkCount()

	// 2. Mark geometry/AO-affected external neighbors dirty.
	for cc, entry := range batch {
		w.markBatchGeometryNeighborsDirty(cc, entry.oldCh, entry.newCh, batch)
	}

	// 3. Update global minChunkY and detect whether the world's bottom shifted.
	skyMinChanged := false
	if !hadMinChunkY {
		if hasNewNonAir {
			w.hasMinChunkY = true
			w.minChunkY = minNewY
		}
	} else {
		if hasNewNonAir && minNewY < w.minChunkY {
			w.minChunkY = minNewY
			skyMinChanged = true
		}
		if removedAtMin {
			w.recomputeMinChunkY()
			if !w.hasMinChunkY || w.minChunkY != oldMinChunkY {
				skyMinChanged = true
			}
		}
	}

	// 4. Incremental block light (scalar + colored RGB) stitching across the batch boundary.
	w.resetEditSnaps()
	w.stitchBlockLightForBatch(batch)
	w.stitchRGBLightForBatch(batch)

	// 5. Sky light update.
	if !w.hasMinChunkY {
		// World is now completely empty of non-air blocks: release all air light
		// caches (and reset any remaining empty chunks' sky light to 15).
		w.flushTrackedLightDirty()
		for cc, al := range w.airLight {
			w.deleteAirLightChunk(cc, al)
		}
		for _, ch := range w.chunks {
			for i := range ch.light {
				ch.light[i] = defaultLightByte
			}
			if ch.rgbLight != nil {
				releaseRGBSlice(ch.rgbLight)
				ch.rgbLight = nil
			}
		}
		w.rgbChunkCount = 0
		w.invalidateLightCache()
	} else if skyMinChanged && hadMinChunkY {
		// Global minChunkY shifted on a non-empty world: flush block-light dirty
		// tracking, then recompute sky light with diffing so every affected chunk
		// (including newly exposed/shadowed columns below oldMinChunkY) matches
		// FromDoc identically.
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
	} else {
		w.stitchSkyLightForBatch(batch, hadMinChunkY)
		w.flushTrackedLightDirty()
	}

	// 6. Diff batch border light against pre-batch light so adjacent existing
	// chunks whose mesh vertices sample our border voxels remesh cleanly.
	for cc, entry := range batch {
		cur := w.chunkLightSlice(cc)
		curRGB := w.chunkRGBSlice(cc)
		w.markNeighborsDirtyForLightBorderDiff(cc, entry.oldLight, cur, entry.oldRGB, curRGB, batch)
	}

	// 7. Release replaced/removed chunk buffers immediately. A caller may still
	// hold the old *Chunk from World.Chunk, so leave it in a defined detached
	// state (size 0, no blocks) whose accessors report Air, zero light and
	// Empty() instead of indexing the released slices.
	for _, entry := range batch {
		if entry.oldLight != nil {
			releaseLightSnap(entry.oldLight)
			entry.oldLight = nil
		}
		if entry.oldRGB != nil {
			releaseRGBSlice(entry.oldRGB)
			entry.oldRGB = nil
		}
		if entry.oldCh != nil {
			entry.oldCh.blocks.release()
			entry.oldCh.states = nil
			entry.oldCh.nonZeroStates = 0
			entry.oldCh.light = nil
			entry.oldCh.rgbLight = nil
			entry.oldCh.size = 0
			entry.oldCh.nonAir = 0
			entry.oldCh.dirty = false
			entry.oldCh = nil
		}
	}
	w.recomputeRGBChunkCount()

	// 8. Notify physics voxel colliders so sleeping dynamic bodies wake.
	if len(w.solidWatchers) > 0 {
		for _, sw := range w.solidWatchers {
			if sw.onReset != nil {
				sw.onReset()
			}
		}
	}
}

func (w *World) stitchBlockLightForBatch(batch map[ChunkCoord]*batchEntry) {
	n := w.chunkSize
	w.lightAddQ = w.lightAddQ[:0]
	w.lightRemQ = w.lightRemQ[:0]
	w.lightSeed = w.lightSeed[:0]

	// Phase 1: remove external block light that depended on old blocks/light in batch.
	for cc, entry := range batch {
		if entry.oldLight == nil {
			continue
		}
		oldLight := entry.oldLight
		origin := w.ChunkOrigin(cc)
		for dir, step := range faceSteps {
			ncc := cc.Add(ChunkCoord(step))
			if nEntry, inBatch := batch[ncc]; inBatch && nEntry.newCh != nil {
				continue
			}
			if w.chunkLightSlice(ncc) == nil {
				// Neighbor has default light (block=0), so nothing to remove there.
				continue
			}
			forEachFaceLocal(n, Face(dir), func(lx, ly, lz int) {
				oldBlk := unpackBlock(oldLight[(ly*n+lz)*n+lx])
				if oldBlk == 0 {
					return
				}
				v := BlockCoord{X: origin.X + lx + step.X, Y: origin.Y + ly + step.Y, Z: origin.Z + lz + step.Z}
				nbBlk := w.blockLightRaw(v)
				if nbBlk > 0 && nbBlk < oldBlk {
					w.setBlockLightTracked(v, 0)
					w.lightRemQ = append(w.lightRemQ, lightRemNode{pos: v, val: nbBlk})
					if w.blockEmissiveAt(v) > 0 {
						w.lightSeed = append(w.lightSeed, v)
					}
				}
			})
		}
	}

	if len(w.lightRemQ) > 0 {
		w.runBlockRemBFSExcludingInserted(batch)
	}

	for _, s := range w.lightSeed {
		em := w.blockEmissiveAt(s)
		if em > w.blockLightRaw(s) {
			w.setBlockLightTracked(s, em)
			w.lightAddQ = append(w.lightAddQ, s)
		}
	}
	w.lightSeed = w.lightSeed[:0]

	// Phase 2: stitch block light in both directions across the batch boundary.
	for cc, entry := range batch {
		origin := w.ChunkOrigin(cc)
		newCh := entry.newCh
		for dir, step := range faceSteps {
			ncc := cc.Add(ChunkCoord(step))
			if nEntry, inBatch := batch[ncc]; inBatch && nEntry.newCh != nil {
				continue
			}
			nbLight := w.chunkLightSlice(ncc)
			if newCh == nil && nbLight == nil {
				continue
			}
			forEachFaceLocal(n, Face(dir), func(lx, ly, lz int) {
				idx := (ly*n+lz)*n + lx
				var bu uint8
				if newCh != nil {
					bu = unpackBlock(newCh.light[idx])
				}
				u := BlockCoord{X: origin.X + lx, Y: origin.Y + ly, Z: origin.Z + lz}
				v := u.Add(step)
				bv := w.blockLightRaw(v)
				if bu > 1 && bv < bu-1 && w.blockOpacityAt(v) < MaxLightLevel {
					w.lightAddQ = append(w.lightAddQ, u)
				}
				if bv > 1 && bu < bv-1 {
					if newCh == nil || w.registry.LightOpacity(newCh.blocks.get(idx)) < MaxLightLevel {
						w.lightAddQ = append(w.lightAddQ, v)
					}
				}
			})
		}
	}

	if len(w.lightAddQ) > 0 {
		w.runBlockAddBFS(true)
	}
}

func (w *World) runBlockRemBFSExcludingInserted(batch map[ChunkCoord]*batchEntry) {
	for head := 0; head < len(w.lightRemQ); head++ {
		node := w.lightRemQ[head]
		uCanReceive := w.blockOpacityAt(node.pos) < MaxLightLevel
		for _, step := range faceSteps {
			nb := node.pos.Add(step)
			ncc := ChunkCoord{X: nb.X >> w.shift, Y: nb.Y >> w.shift, Z: nb.Z >> w.shift}
			if entry, ok := batch[ncc]; ok && entry.newCh != nil {
				continue
			}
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

func (w *World) stitchRGBLightForBatch(batch map[ChunkCoord]*batchEntry) {
	// Skip entirely when neither the world nor the batch carries any RGB light.
	hasRGB := w.rgbChunkCount > 0
	if !hasRGB {
		for _, entry := range batch {
			if entry.oldRGB != nil || (entry.newCh != nil && entry.newCh.rgbLight != nil) {
				hasRGB = true
				break
			}
		}
	}
	if !hasRGB {
		return
	}

	n := w.chunkSize
	for chIdx := range 3 {
		w.lightAddQ = w.lightAddQ[:0]
		w.lightRemQ = w.lightRemQ[:0]
		w.lightSeed = w.lightSeed[:0]

		// Phase 1: remove external RGB light that depended on old blocks/light in batch.
		for cc, entry := range batch {
			if entry.oldRGB == nil {
				continue
			}
			oldRGB := entry.oldRGB
			origin := w.ChunkOrigin(cc)
			for dir, step := range faceSteps {
				ncc := cc.Add(ChunkCoord(step))
				if nEntry, inBatch := batch[ncc]; inBatch && nEntry.newCh != nil {
					continue
				}
				if w.chunkRGBSlice(ncc) == nil {
					continue
				}
				forEachFaceLocal(n, Face(dir), func(lx, ly, lz int) {
					oldVal := rgbChannel(oldRGB[(ly*n+lz)*n+lx], chIdx)
					if oldVal == 0 {
						return
					}
					v := BlockCoord{X: origin.X + lx + step.X, Y: origin.Y + ly + step.Y, Z: origin.Z + lz + step.Z}
					nbVal := w.rgbChannelRaw(v, chIdx)
					if nbVal > 0 && nbVal < oldVal {
						w.setRGBChannelTracked(v, chIdx, 0)
						w.lightRemQ = append(w.lightRemQ, lightRemNode{pos: v, val: nbVal})
						if w.blockEmissiveRGBChannelAt(v, chIdx) > 0 {
							w.lightSeed = append(w.lightSeed, v)
						}
					}
				})
			}
		}

		if len(w.lightRemQ) > 0 {
			w.runRGBRemBFSExcludingInserted(batch, chIdx)
		}

		for _, s := range w.lightSeed {
			em := w.blockEmissiveRGBChannelAt(s, chIdx)
			if em > w.rgbChannelRaw(s, chIdx) {
				w.setRGBChannelTracked(s, chIdx, em)
				w.lightAddQ = append(w.lightAddQ, s)
			}
		}
		w.lightSeed = w.lightSeed[:0]

		// Phase 2: stitch RGB light in both directions across the batch boundary.
		for cc, entry := range batch {
			origin := w.ChunkOrigin(cc)
			newCh := entry.newCh
			for dir, step := range faceSteps {
				ncc := cc.Add(ChunkCoord(step))
				if nEntry, inBatch := batch[ncc]; inBatch && nEntry.newCh != nil {
					continue
				}
				nbRGB := w.chunkRGBSlice(ncc)
				if (newCh == nil || newCh.rgbLight == nil) && nbRGB == nil {
					continue
				}
				forEachFaceLocal(n, Face(dir), func(lx, ly, lz int) {
					idx := (ly*n+lz)*n + lx
					var bu uint8
					if newCh != nil && newCh.rgbLight != nil {
						bu = rgbChannel(newCh.rgbLight[idx], chIdx)
					}
					u := BlockCoord{X: origin.X + lx, Y: origin.Y + ly, Z: origin.Z + lz}
					v := u.Add(step)
					bv := w.rgbChannelRaw(v, chIdx)
					if bu > 1 && bv < bu-1 && w.blockOpacityAt(v) < MaxLightLevel {
						w.lightAddQ = append(w.lightAddQ, u)
					}
					if bv > 1 && bu < bv-1 {
						if newCh == nil || w.registry.LightOpacity(newCh.blocks.get(idx)) < MaxLightLevel {
							w.lightAddQ = append(w.lightAddQ, v)
						}
					}
				})
			}
		}

		if len(w.lightAddQ) > 0 {
			w.runRGBAddBFS(chIdx, true)
		}
	}
}

func (w *World) runRGBRemBFSExcludingInserted(batch map[ChunkCoord]*batchEntry, chIdx int) {
	for head := 0; head < len(w.lightRemQ); head++ {
		node := w.lightRemQ[head]
		uCanReceive := w.blockOpacityAt(node.pos) < MaxLightLevel
		for _, step := range faceSteps {
			nb := node.pos.Add(step)
			ncc := ChunkCoord{X: nb.X >> w.shift, Y: nb.Y >> w.shift, Z: nb.Z >> w.shift}
			if entry, ok := batch[ncc]; ok && entry.newCh != nil {
				continue
			}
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

func (w *World) stitchSkyLightForBatch(batch map[ChunkCoord]*batchEntry, hadExistingWorld bool) {
	n := w.chunkSize
	minY := w.minChunkY << w.shift
	w.lightAddQ = w.lightAddQ[:0]
	w.lightRemQ = w.lightRemQ[:0]

	// Phase 1: fix columns inside the batch that sit underneath occluding chunks
	// (either pre-existing chunks or newly inserted chunks in this batch).
	w.adjustBatchSkyForOverheadOcclusion(batch, minY, hadExistingWorld)

	// Phase 2: remove external sky light that depended on old higher sky light
	// inside batch slots (e.g., caves that previously received side sky=15 from
	// an unloaded slot, or columns below a newly inserted overhang). A removed
	// slot loses sky light only where the overhead pass shadowed it under an
	// occluder; that shadow must continue into the existing chunks around it.
	for cc, entry := range batch {
		origin := w.ChunkOrigin(cc)
		oldLight := entry.oldLight
		var newLight []uint8
		if entry.newCh != nil {
			newLight = entry.newCh.light
		} else if newLight = w.chunkLightSlice(cc); newLight == nil {
			// The removed slot is all default sky=15, so no voxel lost light.
			continue
		}
		for dir, step := range faceSteps {
			ncc := cc.Add(ChunkCoord(step))
			if nEntry, inBatch := batch[ncc]; inBatch && nEntry.newCh != nil {
				continue
			}
			face := Face(dir)
			// Skip below-minY bottom boundary.
			if face == FaceNegY && origin.Y <= minY {
				continue
			}
			// If neighbor has default light (all sky=15) and is NOT below us,
			// nbSky == 15 can never be < oldS, so nothing can be removed there.
			if face != FaceNegY && w.chunkLightSlice(ncc) == nil {
				continue
			}
			forEachFaceLocal(n, face, func(lx, ly, lz int) {
				idx := (ly*n+lz)*n + lx
				oldS := MaxLightLevel
				if oldLight != nil {
					oldS = unpackSky(oldLight[idx])
				}
				newS := unpackSky(newLight[idx])
				if newS >= oldS {
					return
				}
				v := BlockCoord{X: origin.X + lx + step.X, Y: origin.Y + ly + step.Y, Z: origin.Z + lz + step.Z}
				if v.Y < minY {
					return
				}
				nbSky := w.skyLightRaw(v)
				if nbSky == 0 {
					return
				}
				if (face == FaceNegY && oldS == MaxLightLevel && nbSky == MaxLightLevel) || nbSky < oldS {
					w.setSkyTracked(v, 0)
					w.lightRemQ = append(w.lightRemQ, lightRemNode{pos: v, val: nbSky})
				}
			})
		}
	}

	if len(w.lightRemQ) > 0 {
		w.runSkyRemBFSExcludingInserted(batch, minY)
	}

	// Phase 3: stitch sky light in both directions across the batch boundary.
	for cc, entry := range batch {
		origin := w.ChunkOrigin(cc)
		newCh := entry.newCh
		for dir, step := range faceSteps {
			ncc := cc.Add(ChunkCoord(step))
			if nEntry, inBatch := batch[ncc]; inBatch && nEntry.newCh != nil {
				continue
			}
			face := Face(dir)
			if face == FaceNegY && origin.Y <= minY {
				continue
			}
			// Fast skip: if a removed chunk has default sky=15 and neighbor is
			// also default sky=15 (unallocated), nothing changes across this face.
			if newCh == nil && w.chunkLightSlice(cc) == nil && w.chunkLightSlice(ncc) == nil {
				continue
			}
			forEachFaceLocal(n, face, func(lx, ly, lz int) {
				u := BlockCoord{X: origin.X + lx, Y: origin.Y + ly, Z: origin.Z + lz}
				v := u.Add(step)
				if u.Y < minY || v.Y < minY {
					return
				}
				idx := (ly*n+lz)*n + lx
				var su uint8
				var uOp uint8
				if newCh != nil {
					su = unpackSky(newCh.light[idx])
					uOp = w.registry.LightOpacity(newCh.blocks.get(idx))
				} else {
					su = w.skyLightRaw(u)
				}
				sv := w.skyLightRaw(v)
				if su > 1 && (sv < su-1 || (face == FaceNegY && su == MaxLightLevel && sv < MaxLightLevel)) {
					if w.blockOpacityAt(v) < MaxLightLevel {
						w.lightAddQ = append(w.lightAddQ, u)
					}
				}
				if sv > 1 && (su < sv-1 || (face == FacePosY && sv == MaxLightLevel && su < MaxLightLevel)) {
					if uOp < MaxLightLevel {
						w.lightAddQ = append(w.lightAddQ, v)
					}
				}
			})
		}
	}

	if len(w.lightAddQ) > 0 {
		w.runSkyAddBFS(minY, true)
	}
}

// adjustBatchSkyForOverheadOcclusion fixes columns in batch that sit underneath
// occluding chunks. Every batch column is processed top-down across both
// inserted and removed entries, so each entry reads the already-adjusted light
// of the slot directly above it, whether that slot is a pre-existing chunk, a
// chunk inserted in this batch, or a slot removed in this batch:
//   - Inserted chunks under an occluder outside the inserted set: clears false
//     pre-lit sky=15 columns (and their in-batch diffused light) down until the
//     first non-15 voxel.
//   - Removed chunks under any occluder: clears implicit default sky=15 to sky=0
//     so Phase 3 fills them with accurate diffused sky light instead of direct
//     sunlight.
func (w *World) adjustBatchSkyForOverheadOcclusion(batch map[ChunkCoord]*batchEntry, minY int, hadExistingWorld bool) {
	cols := make(map[chunkColumn][]ChunkCoord)
	for cc := range batch {
		col := chunkColumn{x: cc.X, z: cc.Z}
		cols[col] = append(cols[col], cc)
	}
	for _, coords := range cols {
		if len(coords) > 1 {
			slices.SortFunc(coords, func(a, b ChunkCoord) int {
				return cmp.Compare(b.Y, a.Y)
			})
		}
		for _, cc := range coords {
			entry := batch[cc]
			if entry.newCh != nil {
				// Without pre-existing chunks every occluder is in the batch, and
				// PrepareChunks already traced the column through it.
				if hadExistingWorld {
					w.clearInsertedSkyUnderOccluder(batch, cc, minY)
				}
			} else {
				w.clearRemovedSkyUnderOccluder(cc, minY)
			}
		}
	}
	if len(w.lightRemQ) > 0 {
		w.runSkyRemBFSInInserted(batch, minY)
	}
}

// clearInsertedSkyUnderOccluder handles an inserted chunk whose upper neighbor
// is not itself inserted in this batch: wherever the slot above does not pass
// direct sunlight down, it clears the pre-lit sky=15 run down through cc and
// any contiguous inserted chunks below, queueing removal nodes for
// runSkyRemBFSInInserted.
func (w *World) clearInsertedSkyUnderOccluder(batch map[ChunkCoord]*batchEntry, cc ChunkCoord, minY int) {
	n := w.chunkSize
	origin := w.ChunkOrigin(cc)
	if origin.Y+n-1 < minY {
		return
	}
	upCC := ChunkCoord{X: cc.X, Y: cc.Y + 1, Z: cc.Z}
	if upEntry, ok := batch[upCC]; ok && upEntry.newCh != nil {
		return
	}
	// A removed slot above has already been adjusted (columns are processed
	// top-down), so its air light reflects any occluder further up.
	upLight := w.chunkLightSlice(upCC)
	if upLight == nil {
		return
	}
	for lz := range n {
		for lx := range n {
			if unpackSky(upLight[lz*n+lx]) == MaxLightLevel {
				continue
			}
			wx := origin.X + lx
			wz := origin.Z + lz
			for curCY := cc.Y; ; curCY-- {
				curEntry, ok := batch[ChunkCoord{X: cc.X, Y: curCY, Z: cc.Z}]
				if !ok || curEntry.newCh == nil {
					break
				}
				curBaseY := curCY << w.shift
				stopped := false
				for ly := n - 1; ly >= 0; ly-- {
					wy := curBaseY + ly
					if wy < minY {
						stopped = true
						break
					}
					idx := (ly*n+lz)*n + lx
					if unpackSky(curEntry.newCh.light[idx]) != MaxLightLevel {
						stopped = true
						break
					}
					curEntry.newCh.light[idx] &= 0x0F
					w.lightRemQ = append(w.lightRemQ, lightRemNode{
						pos: BlockCoord{X: wx, Y: wy, Z: wz},
						val: MaxLightLevel,
					})
				}
				if stopped {
					break
				}
			}
		}
	}
}

// clearRemovedSkyUnderOccluder zeroes the sky light of every column in the
// removed slot cc whose slot above does not pass direct sunlight down, and
// seeds in-slot horizontal transitions from the still-lit columns. Phase 2 of
// stitchSkyLightForBatch carries the new shadow on into existing chunks.
func (w *World) clearRemovedSkyUnderOccluder(cc ChunkCoord, minY int) {
	n := w.chunkSize
	origin := w.ChunkOrigin(cc)
	if origin.Y+n-1 < minY {
		return
	}
	upCC := ChunkCoord{X: cc.X, Y: cc.Y + 1, Z: cc.Z}
	upLight := w.chunkLightSlice(upCC)
	if upLight == nil {
		return
	}
	var colShadowed [MaxChunkSize * MaxChunkSize]bool
	shadowed := colShadowed[:n*n]
	anyShadowed := false
	anyLit := false
	for lz := range n {
		wz := origin.Z + lz
		for lx := range n {
			if unpackSky(upLight[lz*n+lx]) == MaxLightLevel {
				anyLit = true
				continue
			}
			shadowed[lz*n+lx] = true
			anyShadowed = true
			wx := origin.X + lx
			for ly := n - 1; ly >= 0; ly-- {
				wy := origin.Y + ly
				if wy < minY {
					break
				}
				pos := BlockCoord{X: wx, Y: wy, Z: wz}
				old := w.lightByteRaw(pos)
				w.setLightByteRaw(pos, old&0x0F)
			}
		}
	}
	// Seed in-chunk horizontal transitions from unoccluded (sky=15) columns
	// into newly zeroed shadowed columns of the same removed chunk.
	if !anyShadowed || !anyLit {
		return
	}
	for lz := range n {
		wz := origin.Z + lz
		for lx := range n {
			if shadowed[lz*n+lx] {
				continue
			}
			touchesShadow := (lx > 0 && shadowed[lz*n+lx-1]) ||
				(lx < n-1 && shadowed[lz*n+lx+1]) ||
				(lz > 0 && shadowed[(lz-1)*n+lx]) ||
				(lz < n-1 && shadowed[(lz+1)*n+lx])
			if !touchesShadow {
				continue
			}
			wx := origin.X + lx
			for ly := n - 1; ly >= 0; ly-- {
				wy := origin.Y + ly
				if wy < minY {
					break
				}
				w.lightAddQ = append(w.lightAddQ, BlockCoord{X: wx, Y: wy, Z: wz})
			}
		}
	}
}

func (w *World) runSkyRemBFSInInserted(batch map[ChunkCoord]*batchEntry, minY int) {
	for head := 0; head < len(w.lightRemQ); head++ {
		node := w.lightRemQ[head]
		uCanReceive := w.blockOpacityAt(node.pos) < MaxLightLevel
		for dir, step := range faceSteps {
			nb := node.pos.Add(step)
			if nb.Y < minY {
				continue
			}
			ncc := ChunkCoord{X: nb.X >> w.shift, Y: nb.Y >> w.shift, Z: nb.Z >> w.shift}
			entry, ok := batch[ncc]
			if !ok || entry.newCh == nil {
				continue
			}
			idx := ((nb.Y&w.mask)*w.chunkSize+(nb.Z&w.mask))*w.chunkSize + (nb.X & w.mask)
			nbSky := unpackSky(entry.newCh.light[idx])
			if nbSky == 0 {
				continue
			}
			if Face(dir) == FaceNegY && node.val == MaxLightLevel && nbSky == MaxLightLevel {
				entry.newCh.light[idx] &= 0x0F
				w.lightRemQ = append(w.lightRemQ, lightRemNode{pos: nb, val: MaxLightLevel})
			} else if nbSky < node.val {
				entry.newCh.light[idx] &= 0x0F
				w.lightRemQ = append(w.lightRemQ, lightRemNode{pos: nb, val: nbSky})
			} else if uCanReceive {
				w.lightAddQ = append(w.lightAddQ, nb)
			}
		}
	}
	w.lightRemQ = w.lightRemQ[:0]
}

func (w *World) runSkyRemBFSExcludingInserted(batch map[ChunkCoord]*batchEntry, minY int) {
	for head := 0; head < len(w.lightRemQ); head++ {
		node := w.lightRemQ[head]
		uCanReceive := w.blockOpacityAt(node.pos) < MaxLightLevel
		for dir, step := range faceSteps {
			nb := node.pos.Add(step)
			if nb.Y < minY {
				continue
			}
			ncc := ChunkCoord{X: nb.X >> w.shift, Y: nb.Y >> w.shift, Z: nb.Z >> w.shift}
			if entry, ok := batch[ncc]; ok && entry.newCh != nil {
				continue
			}
			nbSky := w.skyLightRaw(nb)
			if nbSky == 0 {
				continue
			}
			if Face(dir) == FaceNegY && node.val == MaxLightLevel && nbSky == MaxLightLevel {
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

// markBatchGeometryNeighborsDirty marks existing external non-empty neighbor
// chunks (face, edge, and corner adjacent) dirty when boundary blocks changed
// in a way that can affect neighbor face culling or ambient occlusion.
func (w *World) markBatchGeometryNeighborsDirty(cc ChunkCoord, oldCh, newCh *Chunk, batch map[ChunkCoord]*batchEntry) {
	n := w.chunkSize

	getBlock := func(ch *Chunk, lx, ly, lz int) BlockID {
		if ch == nil {
			return Air
		}
		return ch.getUnchecked(lx, ly, lz)
	}

	// 6 face-adjacent external neighbors: dirty if any boundary voxel changed
	// opacity or transparency state.
	for dir, step := range faceSteps {
		ncc := cc.Add(ChunkCoord(step))
		if _, inBatch := batch[ncc]; inBatch {
			continue
		}
		nch := w.chunks[ncc]
		if nch == nil || nch.nonAir == 0 || nch.dirty {
			continue
		}
		changed := false
		forEachFaceLocalStop(n, Face(dir), func(lx, ly, lz int) bool {
			o := getBlock(oldCh, lx, ly, lz)
			nw := getBlock(newCh, lx, ly, lz)
			if o == nw {
				if o != Air && !w.registry.IsOpaque(o) && oldCh.GetState(lx, ly, lz) != newCh.GetState(lx, ly, lz) {
					changed = true
					return false
				}
				return true
			}
			oldOp := w.registry.IsOpaque(o)
			newOp := w.registry.IsOpaque(nw)
			if oldOp != newOp || (o != Air && !oldOp) || (nw != Air && !newOp) {
				changed = true
				return false
			}
			return true
		})
		if changed {
			w.markDirtyChunk(nch)
		}
	}

	// 12 edge-adjacent external neighbors: dirty if any edge voxel changed opacity.
	for _, dx := range [2]int{-1, 1} {
		elx := 0
		if dx > 0 {
			elx = n - 1
		}
		for _, dy := range [2]int{-1, 1} {
			ely := 0
			if dy > 0 {
				ely = n - 1
			}
			ncc := cc.Add(ChunkCoord{X: dx, Y: dy})
			if _, inBatch := batch[ncc]; !inBatch {
				if nch := w.chunks[ncc]; nch != nil && nch.nonAir > 0 && !nch.dirty {
					for lz := range n {
						if w.registry.IsOpaque(getBlock(oldCh, elx, ely, lz)) != w.registry.IsOpaque(getBlock(newCh, elx, ely, lz)) {
							w.markDirtyChunk(nch)
							break
						}
					}
				}
			}
		}
		for _, dz := range [2]int{-1, 1} {
			elz := 0
			if dz > 0 {
				elz = n - 1
			}
			ncc := cc.Add(ChunkCoord{X: dx, Z: dz})
			if _, inBatch := batch[ncc]; !inBatch {
				if nch := w.chunks[ncc]; nch != nil && nch.nonAir > 0 && !nch.dirty {
					for ly := range n {
						if w.registry.IsOpaque(getBlock(oldCh, elx, ly, elz)) != w.registry.IsOpaque(getBlock(newCh, elx, ly, elz)) {
							w.markDirtyChunk(nch)
							break
						}
					}
				}
			}
		}
	}
	for _, dy := range [2]int{-1, 1} {
		ely := 0
		if dy > 0 {
			ely = n - 1
		}
		for _, dz := range [2]int{-1, 1} {
			elz := 0
			if dz > 0 {
				elz = n - 1
			}
			ncc := cc.Add(ChunkCoord{Y: dy, Z: dz})
			if _, inBatch := batch[ncc]; !inBatch {
				if nch := w.chunks[ncc]; nch != nil && nch.nonAir > 0 && !nch.dirty {
					for lx := range n {
						if w.registry.IsOpaque(getBlock(oldCh, lx, ely, elz)) != w.registry.IsOpaque(getBlock(newCh, lx, ely, elz)) {
							w.markDirtyChunk(nch)
							break
						}
					}
				}
			}
		}
	}

	// 8 corner-adjacent external neighbors: dirty if the corner voxel changed opacity.
	for _, dx := range [2]int{-1, 1} {
		elx := 0
		if dx > 0 {
			elx = n - 1
		}
		for _, dy := range [2]int{-1, 1} {
			ely := 0
			if dy > 0 {
				ely = n - 1
			}
			for _, dz := range [2]int{-1, 1} {
				elz := 0
				if dz > 0 {
					elz = n - 1
				}
				ncc := cc.Add(ChunkCoord{X: dx, Y: dy, Z: dz})
				if _, inBatch := batch[ncc]; !inBatch {
					if nch := w.chunks[ncc]; nch != nil && nch.nonAir > 0 && !nch.dirty {
						if w.registry.IsOpaque(getBlock(oldCh, elx, ely, elz)) != w.registry.IsOpaque(getBlock(newCh, elx, ely, elz)) {
							w.markDirtyChunk(nch)
						}
					}
				}
			}
		}
	}
}

// markNeighborsDirtyForLightBorderDiff scans the 6 boundary faces of cc and
// marks any external non-empty neighbor chunk dirty whose mesh lighting can
// sample a changed border voxel.
func (w *World) markNeighborsDirtyForLightBorderDiff(cc ChunkCoord, orig, cur []uint8, origRGB, curRGB []uint16, batch map[ChunkCoord]*batchEntry) {
	if orig == nil && cur == nil && origRGB == nil && curRGB == nil {
		return
	}
	n := w.chunkSize
	n2 := n * n
	var nbMask uint32
	checkVoxel := func(lx, ly, lz int) {
		idx := ly*n2 + lz*n + lx
		origVal := defaultLightByte
		if orig != nil {
			origVal = orig[idx]
		}
		curVal := defaultLightByte
		if cur != nil {
			curVal = cur[idx]
		}
		var oR, cR uint16
		if origRGB != nil {
			oR = origRGB[idx]
		}
		if curRGB != nil {
			cR = curRGB[idx]
		}
		if origVal == curVal && oR == cR {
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

	if nbMask == 0 {
		return
	}
	for dx := -1; dx <= 1; dx++ {
		for dy := -1; dy <= 1; dy++ {
			for dz := -1; dz <= 1; dz++ {
				if dx == 0 && dy == 0 && dz == 0 {
					continue
				}
				bit := (dx+1)*9 + (dy+1)*3 + (dz + 1)
				if nbMask&(1<<uint(bit)) == 0 {
					continue
				}
				ncc := ChunkCoord{X: cc.X + dx, Y: cc.Y + dy, Z: cc.Z + dz}
				if _, inBatch := batch[ncc]; inBatch {
					continue
				}
				if nch := w.chunks[ncc]; nch != nil && nch.nonAir > 0 {
					w.markDirtyChunk(nch)
				}
			}
		}
	}
}

func forEachFaceLocal(n int, face Face, fn func(lx, ly, lz int)) {
	switch face {
	case FacePosX:
		for ly := range n {
			for lz := range n {
				fn(n-1, ly, lz)
			}
		}
	case FaceNegX:
		for ly := range n {
			for lz := range n {
				fn(0, ly, lz)
			}
		}
	case FacePosY:
		for lz := range n {
			for lx := range n {
				fn(lx, n-1, lz)
			}
		}
	case FaceNegY:
		for lz := range n {
			for lx := range n {
				fn(lx, 0, lz)
			}
		}
	case FacePosZ:
		for ly := range n {
			for lx := range n {
				fn(lx, ly, n-1)
			}
		}
	case FaceNegZ:
		for ly := range n {
			for lx := range n {
				fn(lx, ly, 0)
			}
		}
	}
}

func forEachFaceLocalStop(n int, face Face, fn func(lx, ly, lz int) bool) {
	switch face {
	case FacePosX:
		for ly := range n {
			for lz := range n {
				if !fn(n-1, ly, lz) {
					return
				}
			}
		}
	case FaceNegX:
		for ly := range n {
			for lz := range n {
				if !fn(0, ly, lz) {
					return
				}
			}
		}
	case FacePosY:
		for lz := range n {
			for lx := range n {
				if !fn(lx, n-1, lz) {
					return
				}
			}
		}
	case FaceNegY:
		for lz := range n {
			for lx := range n {
				if !fn(lx, 0, lz) {
					return
				}
			}
		}
	case FacePosZ:
		for ly := range n {
			for lx := range n {
				if !fn(lx, ly, n-1) {
					return
				}
			}
		}
	case FaceNegZ:
		for ly := range n {
			for lx := range n {
				if !fn(lx, ly, 0) {
					return
				}
			}
		}
	}
}

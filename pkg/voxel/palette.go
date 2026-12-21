package voxel

// palettedBlocks stores a chunk's BlockID grid using a dynamic palette and
// bit-packed uint64 words. Valid bit widths are 0 (uniform single-block chunk,
// zero data words), 1, 2, 4, 8 (palette-indexed), and 16 (direct BlockID
// packing without a palette).
//
// Because all bit widths divide 64 evenly (64, 32, 16, 8, or 4 entries per
// uint64), entries never straddle word boundaries.
type palettedBlocks struct {
	volume  int
	bits    uint8
	palette []BlockID
	counts  []uint32
	data    []uint64
}

func newPalettedBlocks(volume int) palettedBlocks {
	if volume <= 0 {
		return palettedBlocks{}
	}
	return palettedBlocks{
		volume:  volume,
		bits:    0,
		palette: []BlockID{Air},
		counts:  []uint32{uint32(volume)},
	}
}

func newPalettedBlocksFromSlice(blocks []BlockID) palettedBlocks {
	vol := len(blocks)
	if vol == 0 {
		return palettedBlocks{}
	}

	// Collect up to 257 unique block IDs in deterministic first-seen order.
	var pal [256]BlockID
	var counts [256]uint32
	palLen := 0
	// Fast direct lookup for small BlockIDs (< 512) avoids linear scans on
	// typical worlds; fall back to linear scan for larger IDs.
	var smallIdx [512]uint16 // stores paletteIndex+1, 0 means absent
	overflow := false

	for _, id := range blocks {
		if int(id) < len(smallIdx) {
			if pi := smallIdx[id]; pi != 0 {
				counts[pi-1]++
				continue
			}
			if palLen == 256 {
				overflow = true
				break
			}
			pal[palLen] = id
			counts[palLen] = 1
			smallIdx[id] = uint16(palLen + 1)
			palLen++
			continue
		}
		found := -1
		for i := range palLen {
			if pal[i] == id {
				found = i
				break
			}
		}
		if found >= 0 {
			counts[found]++
			continue
		}
		if palLen == 256 {
			overflow = true
			break
		}
		pal[palLen] = id
		counts[palLen] = 1
		palLen++
	}

	if overflow {
		data := make([]uint64, (vol+3)>>2)
		for i, id := range blocks {
			data[i>>2] |= uint64(id) << (uint(i&3) << 4)
		}
		return palettedBlocks{
			volume: vol,
			bits:   16,
			data:   data,
		}
	}

	if palLen == 1 {
		return palettedBlocks{
			volume:  vol,
			bits:    0,
			palette: []BlockID{pal[0]},
			counts:  []uint32{uint32(vol)},
		}
	}

	bits := bitsForPaletteLen(palLen)
	pSlice := make([]BlockID, palLen)
	copy(pSlice, pal[:palLen])
	cSlice := make([]uint32, palLen)
	copy(cSlice, counts[:palLen])

	p := palettedBlocks{
		volume:  vol,
		bits:    bits,
		palette: pSlice,
		counts:  cSlice,
		data:    make([]uint64, wordsForBits(vol, bits)),
	}

	lookup := func(id BlockID) uint64 {
		if int(id) < len(smallIdx) {
			return uint64(smallIdx[id] - 1)
		}
		for i := range palLen {
			if pal[i] == id {
				return uint64(i)
			}
		}
		return 0
	}

	switch bits {
	case 1:
		for i, id := range blocks {
			if idx := lookup(id); idx != 0 {
				p.data[i>>6] |= 1 << uint(i&63)
			}
		}
	case 2:
		for i, id := range blocks {
			if idx := lookup(id); idx != 0 {
				p.data[i>>5] |= idx << (uint(i&31) << 1)
			}
		}
	case 4:
		for i, id := range blocks {
			if idx := lookup(id); idx != 0 {
				p.data[i>>4] |= idx << (uint(i&15) << 2)
			}
		}
	case 8:
		for i, id := range blocks {
			if idx := lookup(id); idx != 0 {
				p.data[i>>3] |= idx << (uint(i&7) << 3)
			}
		}
	}
	return p
}

func bitsForPaletteLen(n int) uint8 {
	switch {
	case n <= 1:
		return 0
	case n <= 2:
		return 1
	case n <= 4:
		return 2
	case n <= 16:
		return 4
	case n <= 256:
		return 8
	default:
		return 16
	}
}

func wordsForBits(vol int, bits uint8) int {
	switch bits {
	case 0:
		return 0
	case 1:
		return (vol + 63) >> 6
	case 2:
		return (vol + 31) >> 5
	case 4:
		return (vol + 15) >> 4
	case 8:
		return (vol + 7) >> 3
	default:
		return (vol + 3) >> 2
	}
}

func (p *palettedBlocks) released() bool {
	return p.volume == 0 && p.data == nil && p.palette == nil && p.counts == nil
}

func (p *palettedBlocks) release() {
	*p = palettedBlocks{}
}

func (p *palettedBlocks) get(idx int) BlockID {
	switch p.bits {
	case 0:
		if len(p.palette) == 0 {
			return Air
		}
		return p.palette[0]
	case 1:
		return p.palette[(p.data[idx>>6]>>uint(idx&63))&1]
	case 2:
		return p.palette[(p.data[idx>>5]>>(uint(idx&31)<<1))&3]
	case 4:
		return p.palette[(p.data[idx>>4]>>(uint(idx&15)<<2))&0xF]
	case 8:
		return p.palette[(p.data[idx>>3]>>(uint(idx&7)<<3))&0xFF]
	default:
		return BlockID((p.data[idx>>2] >> (uint(idx&3) << 4)) & 0xFFFF)
	}
}

func (p *palettedBlocks) getRaw(idx int) int {
	switch p.bits {
	case 1:
		return int((p.data[idx>>6] >> uint(idx&63)) & 1)
	case 2:
		return int((p.data[idx>>5] >> (uint(idx&31) << 1)) & 3)
	case 4:
		return int((p.data[idx>>4] >> (uint(idx&15) << 2)) & 0xF)
	case 8:
		return int((p.data[idx>>3] >> (uint(idx&7) << 3)) & 0xFF)
	default:
		return int((p.data[idx>>2] >> (uint(idx&3) << 4)) & 0xFFFF)
	}
}

func (p *palettedBlocks) setRaw(idx int, val uint64) {
	switch p.bits {
	case 1:
		wi := idx >> 6
		sh := uint(idx & 63)
		p.data[wi] = (p.data[wi] &^ (uint64(1) << sh)) | ((val & 1) << sh)
	case 2:
		wi := idx >> 5
		sh := uint(idx&31) << 1
		p.data[wi] = (p.data[wi] &^ (uint64(3) << sh)) | ((val & 3) << sh)
	case 4:
		wi := idx >> 4
		sh := uint(idx&15) << 2
		p.data[wi] = (p.data[wi] &^ (uint64(0xF) << sh)) | ((val & 0xF) << sh)
	case 8:
		wi := idx >> 3
		sh := uint(idx&7) << 3
		p.data[wi] = (p.data[wi] &^ (uint64(0xFF) << sh)) | ((val & 0xFF) << sh)
	default:
		wi := idx >> 2
		sh := uint(idx&3) << 4
		p.data[wi] = (p.data[wi] &^ (uint64(0xFFFF) << sh)) | ((val & 0xFFFF) << sh)
	}
}

func (p *palettedBlocks) set(idx int, id BlockID) (oldID BlockID, changed bool) {
	if p.volume == 0 {
		return Air, false
	}
	if p.bits == 0 {
		oldID = p.palette[0]
		if oldID == id {
			return oldID, false
		}
		if p.volume == 1 {
			p.palette[0] = id
			return oldID, true
		}
		p.bits = 1
		p.palette = []BlockID{oldID, id}
		p.counts = []uint32{uint32(p.volume - 1), 1}
		p.data = make([]uint64, wordsForBits(p.volume, 1))
		p.data[idx>>6] |= uint64(1) << uint(idx&63)
		return oldID, true
	}

	if p.bits == 16 {
		wi := idx >> 2
		sh := uint(idx&3) << 4
		oldID = BlockID((p.data[wi] >> sh) & 0xFFFF)
		if oldID == id {
			return oldID, false
		}
		p.data[wi] = (p.data[wi] &^ (uint64(0xFFFF) << sh)) | (uint64(id) << sh)
		return oldID, true
	}

	oldPalIdx := p.getRaw(idx)
	oldID = p.palette[oldPalIdx]
	if oldID == id {
		return oldID, false
	}
	p.counts[oldPalIdx]--

	foundIdx := -1
	freeIdx := -1
	active := 0
	for i, pid := range p.palette {
		c := p.counts[i]
		if c > 0 {
			active++
			if pid == id {
				foundIdx = i
			}
		} else if freeIdx < 0 {
			freeIdx = i
		}
	}

	if foundIdx >= 0 {
		p.counts[foundIdx]++
		p.setRaw(idx, uint64(foundIdx))
		// If the chunk became completely uniform (only foundIdx remains), collapse
		// immediately to 0-bit storage and release the packed bit array.
		if active == 1 {
			p.bits = 0
			p.palette = []BlockID{id}
			p.counts = []uint32{uint32(p.volume)}
			p.data = nil
		}
		return oldID, true
	}

	// If oldPalIdx just hit zero count, reuse it in place without touching p.data.
	if p.counts[oldPalIdx] == 0 {
		p.palette[oldPalIdx] = id
		p.counts[oldPalIdx] = 1
		return oldID, true
	}

	// Reuse any other zero-count slot without growing the palette or bit width.
	if freeIdx >= 0 {
		p.palette[freeIdx] = id
		p.counts[freeIdx] = 1
		p.setRaw(idx, uint64(freeIdx))
		return oldID, true
	}

	// Append to palette if capacity allows at the current bit width.
	maxEntries := 1 << p.bits
	if len(p.palette) < maxEntries {
		newIdx := len(p.palette)
		p.palette = append(p.palette, id)
		p.counts = append(p.counts, 1)
		p.setRaw(idx, uint64(newIdx))
		return oldID, true
	}

	// Grow bit width: 1 -> 2 -> 4 -> 8 -> 16.
	p.grow()
	if p.bits == 16 {
		p.setRaw(idx, uint64(id))
		return oldID, true
	}
	newIdx := len(p.palette)
	p.palette = append(p.palette, id)
	p.counts = append(p.counts, 1)
	p.setRaw(idx, uint64(newIdx))
	return oldID, true
}

func (p *palettedBlocks) grow() {
	var nextBits uint8
	switch p.bits {
	case 1:
		nextBits = 2
	case 2:
		nextBits = 4
	case 4:
		nextBits = 8
	case 8:
		nextBits = 16
	default:
		return
	}

	newData := make([]uint64, wordsForBits(p.volume, nextBits))
	if nextBits == 16 {
		// Expand 8-bit palette indices into direct 16-bit BlockIDs.
		pal := p.palette
		for i := range p.volume {
			raw := (p.data[i>>3] >> (uint(i&7) << 3)) & 0xFF
			id := uint64(pal[raw])
			newData[i>>2] |= id << (uint(i&3) << 4)
		}
		p.bits = 16
		p.palette = nil
		p.counts = nil
		p.data = newData
		return
	}

	oldBits := p.bits
	oldData := p.data
	repackIndices(oldData, oldBits, newData, nextBits, p.volume, nil)
	p.bits = nextBits
	p.data = newData
}

// compact shrinks the palette and bit width to the tightest representation for
// the currently stored blocks.
func (p *palettedBlocks) compact() {
	if p.volume == 0 || p.bits == 0 {
		return
	}
	if p.bits == 16 {
		// Try to compress direct 16-bit back to palette mode.
		unpacked := make([]BlockID, p.volume)
		p.unpackInto(unpacked)
		rebuilt := newPalettedBlocksFromSlice(unpacked)
		if rebuilt.bits < 16 {
			*p = rebuilt
		}
		return
	}

	var remap [256]uint8
	newPal := make([]BlockID, 0, len(p.palette))
	newCounts := make([]uint32, 0, len(p.counts))
	for i, c := range p.counts {
		if c == 0 {
			continue
		}
		remap[i] = uint8(len(newPal))
		newPal = append(newPal, p.palette[i])
		newCounts = append(newCounts, c)
	}
	if len(newPal) <= 1 {
		id := Air
		if len(newPal) == 1 {
			id = newPal[0]
		}
		p.bits = 0
		p.palette = []BlockID{id}
		p.counts = []uint32{uint32(p.volume)}
		p.data = nil
		return
	}

	newBits := bitsForPaletteLen(len(newPal))
	if newBits == p.bits && len(newPal) == len(p.palette) {
		return
	}
	newData := make([]uint64, wordsForBits(p.volume, newBits))
	repackIndices(p.data, p.bits, newData, newBits, p.volume, remap[:len(p.palette)])
	p.bits = newBits
	p.palette = newPal
	p.counts = newCounts
	p.data = newData
}

func repackIndices(src []uint64, srcBits uint8, dst []uint64, dstBits uint8, vol int, remap []uint8) {
	for i := range vol {
		var v uint64
		switch srcBits {
		case 1:
			v = (src[i>>6] >> uint(i&63)) & 1
		case 2:
			v = (src[i>>5] >> (uint(i&31) << 1)) & 3
		case 4:
			v = (src[i>>4] >> (uint(i&15) << 2)) & 0xF
		case 8:
			v = (src[i>>3] >> (uint(i&7) << 3)) & 0xFF
		}
		if remap != nil {
			v = uint64(remap[v])
		}
		if v == 0 {
			continue
		}
		switch dstBits {
		case 1:
			dst[i>>6] |= v << uint(i&63)
		case 2:
			dst[i>>5] |= v << (uint(i&31) << 1)
		case 4:
			dst[i>>4] |= v << (uint(i&15) << 2)
		case 8:
			dst[i>>3] |= v << (uint(i&7) << 3)
		}
	}
}

// unpackInto writes all volume BlockIDs into dst (len(dst) >= p.volume).
func (p *palettedBlocks) unpackInto(dst []BlockID) {
	vol := p.volume
	if vol == 0 {
		return
	}
	switch p.bits {
	case 0:
		id := p.palette[0]
		for i := range vol {
			dst[i] = id
		}
	case 1:
		pal := p.palette
		p0, p1 := pal[0], pal[1]
		for wi, w := range p.data {
			base := wi << 6
			rem := min(64, vol-base)
			if w == 0 {
				for k := range rem {
					dst[base+k] = p0
				}
				continue
			}
			for k := range rem {
				if (w>>uint(k))&1 == 0 {
					dst[base+k] = p0
				} else {
					dst[base+k] = p1
				}
			}
		}
	case 2:
		pal := p.palette
		for wi, w := range p.data {
			base := wi << 5
			rem := min(32, vol-base)
			for k := range rem {
				dst[base+k] = pal[(w>>(uint(k)<<1))&3]
			}
		}
	case 4:
		pal := p.palette
		for wi, w := range p.data {
			base := wi << 4
			rem := min(16, vol-base)
			for k := range rem {
				dst[base+k] = pal[(w>>(uint(k)<<2))&0xF]
			}
		}
	case 8:
		pal := p.palette
		for wi, w := range p.data {
			base := wi << 3
			rem := min(8, vol-base)
			for k := range rem {
				dst[base+k] = pal[(w>>(uint(k)<<3))&0xFF]
			}
		}
	default:
		for wi, w := range p.data {
			base := wi << 2
			rem := min(4, vol-base)
			for k := range rem {
				dst[base+k] = BlockID((w >> (uint(k) << 4)) & 0xFFFF)
			}
		}
	}
}

// unpackRow writes n consecutive BlockIDs starting at offset into dst[:n].
func (p *palettedBlocks) unpackRow(offset, n int, dst []BlockID) {
	switch p.bits {
	case 0:
		id := p.palette[0]
		for i := range n {
			dst[i] = id
		}
	case 1:
		pal := p.palette
		for i := range n {
			idx := offset + i
			dst[i] = pal[(p.data[idx>>6]>>uint(idx&63))&1]
		}
	case 2:
		pal := p.palette
		for i := range n {
			idx := offset + i
			dst[i] = pal[(p.data[idx>>5]>>(uint(idx&31)<<1))&3]
		}
	case 4:
		pal := p.palette
		for i := range n {
			idx := offset + i
			dst[i] = pal[(p.data[idx>>4]>>(uint(idx&15)<<2))&0xF]
		}
	case 8:
		pal := p.palette
		for i := range n {
			idx := offset + i
			dst[i] = pal[(p.data[idx>>3]>>(uint(idx&7)<<3))&0xFF]
		}
	default:
		for i := range n {
			idx := offset + i
			dst[i] = BlockID((p.data[idx>>2] >> (uint(idx&3) << 4)) & 0xFFFF)
		}
	}
}

func (p *palettedBlocks) memoryBytes() int {
	return cap(p.data)*8 + cap(p.palette)*2 + cap(p.counts)*4
}

func (p *palettedBlocks) paletteLen() int {
	if p.volume == 0 {
		return 0
	}
	if p.bits == 16 {
		// Count unique entries in direct mode.
		seen := make(map[BlockID]struct{}, 256)
		for i := range p.volume {
			seen[p.get(i)] = struct{}{}
		}
		return len(seen)
	}
	n := 0
	for _, c := range p.counts {
		if c > 0 {
			n++
		}
	}
	return n
}

func (p *palettedBlocks) encodeRuns() []string {
	if p.volume == 0 {
		return nil
	}
	if p.bits == 0 {
		return []string{formatRunToken(p.palette[0], p.volume)}
	}
	runs := make([]string, 0, 16)
	cur := p.get(0)
	count := 1
	for i := 1; i < p.volume; i++ {
		id := p.get(i)
		if id == cur {
			count++
			continue
		}
		runs = append(runs, formatRunToken(cur, count))
		cur = id
		count = 1
	}
	runs = append(runs, formatRunToken(cur, count))
	return runs
}

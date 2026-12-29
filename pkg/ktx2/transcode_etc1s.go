package ktx2

import (
	"encoding/binary"
	"math"
	"sync"
)

// Direct block-to-block transcoders from BasisLZ/ETC1S to ETC2 RGB8, ETC2 RGBA8,
// BC1, BC3, BC7, and ASTC 4x4 without decoding a whole mip level to RGBA.

// etc1sRowToETC1 maps (row y in 0..3, packed 4x2-bit Basis selector row byte)
// directly to its column-major ETC1 32-bit (msb<<16 | lsb) bit contribution.
var etc1sRowToETC1 [4][256]uint32

// etc1sAlphaToEAC maps (color5_g in 0..31, inten in 0..7) to the optimal EAC
// alpha header + 4-entry 3-bit index remap table for Basis selectors 0..3.
type etc1sEACEntry struct {
	base   uint8
	mulTbl uint8
	idxMap [4]uint8
}

var etc1sAlphaToEAC [32][8]etc1sEACEntry

var etc1sTablesOnce sync.Once

func ensureETC1STables() {
	etc1sTablesOnce.Do(func() {
		ensureUASTCTables()
		initETC1STables()
	})
}

func initETC1STables() {
	// Basis selector -> Khronos ETC1 (msb<<1 | lsb):
	// 0 (-large) -> 3 (msb=1, lsb=1)
	// 1 (-small) -> 2 (msb=1, lsb=0)
	// 2 (+small) -> 0 (msb=0, lsb=0)
	// 3 (+large) -> 1 (msb=0, lsb=1)
	basisToETC1 := [4]uint32{3, 2, 0, 1}
	for y := range 4 {
		for rowByte := range 256 {
			var word uint32
			for x := range 4 {
				bsel := (rowByte >> (x * 2)) & 3
				esel := basisToETC1[bsel]
				bit := uint(x*4 + y)
				if esel&1 != 0 {
					word |= 1 << bit
				}
				if esel&2 != 0 {
					word |= 1 << (bit + 16)
				}
			}
			etc1sRowToETC1[y][rowByte] = word
		}
	}

	// Precompute exact optimal EAC parameters for all 32*8 = 256 ETC1S alpha endpoints.
	for c5 := range 32 {
		baseG := expand5(c5)
		for inten := range 8 {
			mods := etc1sModifierTable[inten]
			var ap [4]int
			for k := range 4 {
				ap[k] = int(clampByte(baseG + mods[k]))
			}
			if ap[0] == ap[3] {
				etc1sAlphaToEAC[c5][inten] = etc1sEACEntry{
					base:   uint8(ap[0]),
					mulTbl: 0,
					idxMap: [4]uint8{0, 0, 0, 0},
				}
				continue
			}

			bestErr := math.MaxInt
			var best etc1sEACEntry
			span := ap[3] - ap[0]
			for tbl := range 16 {
				em := eacModifierTable[tbl]
				modSpan := em[7] - em[3]
				estMul := max(1, min(15, (span+modSpan/2)/modSpan))
				for mul := max(1, estMul-1); mul <= min(15, estMul+1); mul++ {
					eb := ((ap[0] - em[3]*mul) + (ap[3] - em[7]*mul)) / 2
					if eb < 0 {
						eb = 0
					} else if eb > 255 {
						eb = 255
					}
					var pal [8]int
					for k := range 8 {
						pal[k] = int(clampByte(eb + em[k]*mul))
					}
					curErr := 0
					var idxMap [4]uint8
					for s := range 4 {
						bK := uint8(0)
						bD := math.MaxInt
						for k := range 8 {
							d := ap[s] - pal[k]
							if d*d < bD {
								bD = d * d
								bK = uint8(k)
							}
						}
						curErr += bD
						idxMap[s] = bK
					}
					if curErr < bestErr {
						bestErr = curErr
						best = etc1sEACEntry{
							base:   uint8(eb),
							mulTbl: uint8((mul << 4) | tbl),
							idxMap: idxMap,
						}
					}
				}
			}
			etc1sAlphaToEAC[c5][inten] = best
		}
	}
}

// etc1sSelectorMeta caches compact per-codebook-selector facts used by all ETC1S transcoders.
type etc1sSelectorMeta struct {
	minSel   uint8
	maxSel   uint8
	etc1Word uint32
}

type etc1sLevelBlocks struct {
	gd          *basisLZGlobalData
	rgbBlocks   []etc1sBlockRef
	alphaBlocks []etc1sBlockRef
	selMeta     []etc1sSelectorMeta
	etc1EpHdr   []uint64
}

func (gd *basisLZGlobalData) ensureTranscodeCache() ([]etc1sSelectorMeta, []uint64) {
	gd.transcodeCacheOnce.Do(func() {
		ensureETC1STables()
		selMeta := make([]etc1sSelectorMeta, len(gd.selectors))
		for i, sel := range gd.selectors {
			w := etc1sRowToETC1[0][sel.rows[0]] |
				etc1sRowToETC1[1][sel.rows[1]] |
				etc1sRowToETC1[2][sel.rows[2]] |
				etc1sRowToETC1[3][sel.rows[3]]
			minS, maxS := uint8(3), uint8(0)
			for y := range 4 {
				rb := sel.rows[y]
				for x := range 4 {
					s := (rb >> (x * 2)) & 3
					if s < minS {
						minS = s
					}
					if s > maxS {
						maxS = s
					}
				}
			}
			selMeta[i] = etc1sSelectorMeta{minSel: minS, maxSel: maxS, etc1Word: w}
		}

		etc1EpHdr := make([]uint64, len(gd.endpoints))
		for i, ep := range gd.endpoints {
			r5 := uint64(ep.color5[0])
			g5 := uint64(ep.color5[1])
			b5 := uint64(ep.color5[2])
			cw := uint64(ep.inten)
			// Differential ETC1 block (diff=1, flip=0, dR=dG=dB=0, cw1=cw2=inten).
			etc1EpHdr[i] = (r5 << 59) | (g5 << 51) | (b5 << 43) | (cw << 37) | (cw << 34) | (1 << 33)
		}

		gd.selMeta = selMeta
		gd.etc1EpHdr = etc1EpHdr
	})
	return gd.selMeta, gd.etc1EpHdr
}

// decodeETC1SLevelBlocks decodes the block references of every layer of level back to back, as the level's transcoded blocks lie, with alpha blocks only when every layer has an alpha slice.
func (t *Texture) decodeETC1SLevelBlocks(level int) (*etc1sLevelBlocks, error) {
	ensureETC1STables()
	gd, err := t.etc1sGlobal()
	if err != nil {
		return nil, err
	}
	var rgbBlocks, alphaBlocks []etc1sBlockRef
	for layer := range t.LayerCount() {
		rgb, alpha, err := t.etc1sImageBlocks(gd, level, layer)
		if err != nil {
			return nil, err
		}
		if layer == 0 {
			rgbBlocks, alphaBlocks = rgb, alpha
			continue
		}
		rgbBlocks = append(rgbBlocks, rgb...)
		if alphaBlocks != nil && alpha != nil {
			alphaBlocks = append(alphaBlocks, alpha...)
		} else {
			alphaBlocks = nil
		}
	}

	selMeta, etc1EpHdr := gd.ensureTranscodeCache()
	return &etc1sLevelBlocks{
		gd:          gd,
		rgbBlocks:   rgbBlocks,
		alphaBlocks: alphaBlocks,
		selMeta:     selMeta,
		etc1EpHdr:   etc1EpHdr,
	}, nil
}

func etc1sEndpointPalette(ep etc1sEndpoint) (pal [4][3]uint8) {
	baseR := expand5(int(ep.color5[0]))
	baseG := expand5(int(ep.color5[1]))
	baseB := expand5(int(ep.color5[2]))
	mods := etc1sModifierTable[ep.inten]
	for k := range 4 {
		m := mods[k]
		pal[k] = [3]uint8{
			clampByte(baseR + m),
			clampByte(baseG + m),
			clampByte(baseB + m),
		}
	}
	return pal
}

func etc1sAlphaPalette(ep etc1sEndpoint) (pal [4]uint8) {
	baseG := expand5(int(ep.color5[1]))
	mods := etc1sModifierTable[ep.inten]
	for k := range 4 {
		pal[k] = clampByte(baseG + mods[k])
	}
	return pal
}

func writeETC1SBlockToBC1Opaque(dst []byte, ep etc1sEndpoint, sel etc1sSelector, meta etc1sSelectorMeta) {
	pal := etc1sEndpointPalette(ep)
	if meta.minSel == meta.maxSel {
		c := rgb888To565(pal[meta.minSel][0], pal[meta.minSel][1], pal[meta.minSel][2])
		binary.LittleEndian.PutUint16(dst[0:2], c)
		binary.LittleEndian.PutUint16(dst[2:4], c)
		binary.LittleEndian.PutUint32(dst[4:8], 0)
		return
	}
	lo := pal[meta.minSel]
	hi := pal[meta.maxSel]
	c0 := rgb888To565(hi[0], hi[1], hi[2])
	c1 := rgb888To565(lo[0], lo[1], lo[2])
	if c0 < c1 {
		c0, c1 = c1, c0
	}
	if c0 == c1 {
		binary.LittleEndian.PutUint16(dst[0:2], c0)
		binary.LittleEndian.PutUint16(dst[2:4], c1)
		binary.LittleEndian.PutUint32(dst[4:8], 0)
		return
	}
	bc1Pal := bc1Palette4(c0, c1)
	var selMap [4]uint32
	for s := meta.minSel; s <= meta.maxSel; s++ {
		r, g, b := int(pal[s][0]), int(pal[s][1]), int(pal[s][2])
		bestK := uint32(0)
		bestD := math.MaxInt
		for k := range 4 {
			dr := r - bc1Pal[k][0]
			dg := g - bc1Pal[k][1]
			db := b - bc1Pal[k][2]
			d := dr*dr + dg*dg + db*db
			if d < bestD {
				bestD = d
				bestK = uint32(k)
			}
		}
		selMap[s] = bestK
	}
	var indices uint32
	for y := range 4 {
		rb := sel.rows[y]
		shift := uint(y * 8)
		indices |= selMap[rb&3] << shift
		indices |= selMap[(rb>>2)&3] << (shift + 2)
		indices |= selMap[(rb>>4)&3] << (shift + 4)
		indices |= selMap[(rb>>6)&3] << (shift + 6)
	}
	binary.LittleEndian.PutUint16(dst[0:2], c0)
	binary.LittleEndian.PutUint16(dst[2:4], c1)
	binary.LittleEndian.PutUint32(dst[4:8], indices)
}

func writeETC1SBlockToBC1Alpha(dst []byte, ep etc1sEndpoint, sel etc1sSelector, meta etc1sSelectorMeta, aEp etc1sEndpoint, aSel etc1sSelector, aMeta etc1sSelectorMeta) {
	aPal := etc1sAlphaPalette(aEp)
	if aPal[aMeta.minSel] >= 128 {
		writeETC1SBlockToBC1Opaque(dst, ep, sel, meta)
		return
	}
	if aPal[aMeta.maxSel] < 128 {
		binary.LittleEndian.PutUint16(dst[0:2], 0)
		binary.LittleEndian.PutUint16(dst[2:4], 0)
		binary.LittleEndian.PutUint32(dst[4:8], 0xFFFFFFFF)
		return
	}
	// Mixed punch-through alpha -> BC1 3-color mode (c0 <= c1).
	pal := etc1sEndpointPalette(ep)
	lo := pal[meta.minSel]
	hi := pal[meta.maxSel]
	c0 := rgb888To565(lo[0], lo[1], lo[2])
	c1 := rgb888To565(hi[0], hi[1], hi[2])
	if c0 > c1 {
		c0, c1 = c1, c0
	}
	bc1Pal := bc1Palette3(c0, c1)
	var selMap [4]uint32
	for s := meta.minSel; s <= meta.maxSel; s++ {
		r, g, b := int(pal[s][0]), int(pal[s][1]), int(pal[s][2])
		bestK := uint32(0)
		bestD := math.MaxInt
		for k := range 3 {
			dr := r - bc1Pal[k][0]
			dg := g - bc1Pal[k][1]
			db := b - bc1Pal[k][2]
			d := dr*dr + dg*dg + db*db
			if d < bestD {
				bestD = d
				bestK = uint32(k)
			}
		}
		selMap[s] = bestK
	}
	var indices uint32
	for y := range 4 {
		rb := sel.rows[y]
		ab := aSel.rows[y]
		for x := range 4 {
			var idx uint32
			if aPal[(ab>>(x*2))&3] < 128 {
				idx = 3
			} else {
				idx = selMap[(rb>>(x*2))&3]
			}
			indices |= idx << uint((y*4+x)*2)
		}
	}
	binary.LittleEndian.PutUint16(dst[0:2], c0)
	binary.LittleEndian.PutUint16(dst[2:4], c1)
	binary.LittleEndian.PutUint32(dst[4:8], indices)
}

func writeETC1SAlphaToBC3(dst []byte, aEp etc1sEndpoint, aSel etc1sSelector, aMeta etc1sSelectorMeta) {
	aPal := etc1sAlphaPalette(aEp)
	lo := aPal[aMeta.minSel]
	hi := aPal[aMeta.maxSel]
	if lo == hi {
		dst[0], dst[1] = hi, lo
		clear(dst[2:8])
		return
	}
	bc3Pal := bc3AlphaPalette(hi, lo)
	var selMap [4]uint64
	for s := aMeta.minSel; s <= aMeta.maxSel; s++ {
		a := int(aPal[s])
		bestK := uint64(0)
		bestD := math.MaxInt
		for k := range 8 {
			d := a - int(bc3Pal[k])
			if d*d < bestD {
				bestD = d * d
				bestK = uint64(k)
			}
		}
		selMap[s] = bestK
	}
	var bits48 uint64
	for y := range 4 {
		ab := aSel.rows[y]
		base := uint(y * 12)
		bits48 |= selMap[ab&3] << base
		bits48 |= selMap[(ab>>2)&3] << (base + 3)
		bits48 |= selMap[(ab>>4)&3] << (base + 6)
		bits48 |= selMap[(ab>>6)&3] << (base + 9)
	}
	dst[0] = hi
	dst[1] = lo
	dst[2] = byte(bits48)
	dst[3] = byte(bits48 >> 8)
	dst[4] = byte(bits48 >> 16)
	dst[5] = byte(bits48 >> 24)
	dst[6] = byte(bits48 >> 32)
	dst[7] = byte(bits48 >> 40)
}

func writeETC1SAlphaToEAC(dst []byte, aEp etc1sEndpoint, aSel etc1sSelector, aMeta etc1sSelectorMeta) {
	if aMeta.minSel == aMeta.maxSel {
		aPal := etc1sAlphaPalette(aEp)
		clear(dst[:8])
		dst[0] = aPal[aMeta.minSel]
		return
	}
	e := etc1sAlphaToEAC[aEp.color5[1]][aEp.inten]
	var bits48 uint64
	for y := range 4 {
		ab := aSel.rows[y]
		for x := range 4 {
			k := uint64(e.idxMap[(ab>>(x*2))&3])
			pi := x*4 + y
			bits48 |= k << uint(45-3*pi)
		}
	}
	dst[0] = e.base
	dst[1] = e.mulTbl
	dst[2] = byte(bits48 >> 40)
	dst[3] = byte(bits48 >> 32)
	dst[4] = byte(bits48 >> 24)
	dst[5] = byte(bits48 >> 16)
	dst[6] = byte(bits48 >> 8)
	dst[7] = byte(bits48)
}

func writeETC1SBlockToBC7(dst []byte, ep etc1sEndpoint, sel etc1sSelector, meta etc1sSelectorMeta, hasAlpha bool, aEp etc1sEndpoint, aSel etc1sSelector, aMeta etc1sSelectorMeta) {
	pal := etc1sEndpointPalette(ep)
	if !hasAlpha {
		if meta.minSel == meta.maxSel {
			c := pal[meta.minSel]
			writeBC7Mode5Solid(dst, [4]uint8{c[0], c[1], c[2], 255})
			return
		}
		lo := [4]uint8{pal[meta.minSel][0], pal[meta.minSel][1], pal[meta.minSel][2], 255}
		hi := [4]uint8{pal[meta.maxSel][0], pal[meta.maxSel][1], pal[meta.maxSel][2], 255}
		qLo := [3]int{int((bc7Quant7P[lo[0]][1].val << 1) | 1), int((bc7Quant7P[lo[1]][1].val << 1) | 1), int((bc7Quant7P[lo[2]][1].val << 1) | 1)}
		qHi := [3]int{int((bc7Quant7P[hi[0]][1].val << 1) | 1), int((bc7Quant7P[hi[1]][1].val << 1) | 1), int((bc7Quant7P[hi[2]][1].val << 1) | 1)}
		var wMap [4]uint8
		for s := meta.minSel; s <= meta.maxSel; s++ {
			c := pal[s]
			bestK := uint8(0)
			bestD := math.MaxInt
			for k, w := range bc7Weights4 {
				r := ((64-w)*qLo[0] + w*qHi[0] + 32) >> 6
				g := ((64-w)*qLo[1] + w*qHi[1] + 32) >> 6
				b := ((64-w)*qLo[2] + w*qHi[2] + 32) >> 6
				dr, dg, db := int(c[0])-r, int(c[1])-g, int(c[2])-b
				d := dr*dr + dg*dg + db*db
				if d < bestD {
					bestD = d
					bestK = uint8(k)
				}
			}
			wMap[s] = bestK
		}
		var idx [16]uint8
		for y := range 4 {
			rb := sel.rows[y]
			row := y * 4
			idx[row+0] = wMap[rb&3]
			idx[row+1] = wMap[(rb>>2)&3]
			idx[row+2] = wMap[(rb>>4)&3]
			idx[row+3] = wMap[(rb>>6)&3]
		}
		writeBC7Mode6Direct(dst, lo, hi, idx, true)
		return
	}

	// Alpha ETC1S -> BC7 Mode 5 (independent 2-bit RGB and 2-bit Alpha planes).
	aPal := etc1sAlphaPalette(aEp)
	if meta.minSel == meta.maxSel && aMeta.minSel == aMeta.maxSel {
		c := pal[meta.minSel]
		writeBC7Mode5Solid(dst, [4]uint8{c[0], c[1], c[2], aPal[aMeta.minSel]})
		return
	}
	lo := [4]uint8{pal[meta.minSel][0], pal[meta.minSel][1], pal[meta.minSel][2], aPal[aMeta.minSel]}
	hi := [4]uint8{pal[meta.maxSel][0], pal[meta.maxSel][1], pal[meta.maxSel][2], aPal[aMeta.maxSel]}

	var cMap, aMap [4]uint8
	cMap[meta.minSel] = 0
	cMap[meta.maxSel] = 3
	if meta.minSel+1 < meta.maxSel {
		r1 := ((64-21)*int(lo[0]) + 21*int(hi[0]) + 32) >> 6
		g1 := ((64-21)*int(lo[1]) + 21*int(hi[1]) + 32) >> 6
		b1 := ((64-21)*int(lo[2]) + 21*int(hi[2]) + 32) >> 6
		r2 := ((64-43)*int(lo[0]) + 43*int(hi[0]) + 32) >> 6
		g2 := ((64-43)*int(lo[1]) + 43*int(hi[1]) + 32) >> 6
		b2 := ((64-43)*int(lo[2]) + 43*int(hi[2]) + 32) >> 6
		for s := meta.minSel + 1; s < meta.maxSel; s++ {
			c := pal[s]
			cr, cg, cb := int(c[0]), int(c[1]), int(c[2])
			d0 := (cr-int(lo[0]))*(cr-int(lo[0])) + (cg-int(lo[1]))*(cg-int(lo[1])) + (cb-int(lo[2]))*(cb-int(lo[2]))
			bestK, bestD := uint8(0), d0
			if d1 := (cr-r1)*(cr-r1) + (cg-g1)*(cg-g1) + (cb-b1)*(cb-b1); d1 < bestD {
				bestK, bestD = 1, d1
			}
			if d2 := (cr-r2)*(cr-r2) + (cg-g2)*(cg-g2) + (cb-b2)*(cb-b2); d2 < bestD {
				bestK, bestD = 2, d2
			}
			if d3 := (cr-int(hi[0]))*(cr-int(hi[0])) + (cg-int(hi[1]))*(cg-int(hi[1])) + (cb-int(hi[2]))*(cb-int(hi[2])); d3 < bestD {
				bestK = 3
			}
			cMap[s] = bestK
		}
	}
	aMap[aMeta.minSel] = 0
	aMap[aMeta.maxSel] = 3
	if aMeta.minSel+1 < aMeta.maxSel {
		a0, a3 := int(lo[3]), int(hi[3])
		a1 := ((64-21)*a0 + 21*a3 + 32) >> 6
		a2 := ((64-43)*a0 + 43*a3 + 32) >> 6
		for s := aMeta.minSel + 1; s < aMeta.maxSel; s++ {
			a := int(aPal[s])
			d0 := a - a0
			d0 *= d0
			bestK, bestD := uint8(0), d0
			if d1 := (a - a1) * (a - a1); d1 < bestD {
				bestK, bestD = 1, d1
			}
			if d2 := (a - a2) * (a - a2); d2 < bestD {
				bestK, bestD = 2, d2
			}
			if d3 := (a - a3) * (a - a3); d3 < bestD {
				bestK = 3
			}
			aMap[s] = bestK
		}
	}

	var w0, w1 [16]uint8
	for y := range 4 {
		rb := sel.rows[y]
		ab := aSel.rows[y]
		row := y * 4
		w0[row+0] = cMap[rb&3]
		w0[row+1] = cMap[(rb>>2)&3]
		w0[row+2] = cMap[(rb>>4)&3]
		w0[row+3] = cMap[(rb>>6)&3]
		w1[row+0] = aMap[ab&3]
		w1[row+1] = aMap[(ab>>2)&3]
		w1[row+2] = aMap[(ab>>4)&3]
		w1[row+3] = aMap[(ab>>6)&3]
	}
	writeBC7Mode5Direct(dst, lo, hi, w0, w1, 3)
}

func writeETC1SBlockToASTC(dst []byte, ep etc1sEndpoint, sel etc1sSelector, meta etc1sSelectorMeta, hasAlpha bool, aEp etc1sEndpoint, aSel etc1sSelector, aMeta etc1sSelectorMeta) {
	pal := etc1sEndpointPalette(ep)
	if !hasAlpha {
		if meta.minSel == meta.maxSel {
			c := pal[meta.minSel]
			writeASTCVoidExtent(dst, c[0], c[1], c[2], 255)
			return
		}
		lo := pal[meta.minSel]
		hi := pal[meta.maxSel]
		// 1-partition CEM 8 with 4-bit weights (0x242) and astcQuant192 endpoints (~7.6 bits).
		rawEP := [6]uint8{
			astcQuant192Nearest[lo[0]], astcQuant192Nearest[hi[0]],
			astcQuant192Nearest[lo[1]], astcQuant192Nearest[hi[1]],
			astcQuant192Nearest[lo[2]], astcQuant192Nearest[hi[2]],
		}
		qLo := [3]uint8{uastcUnquant012[rawEP[0]], uastcUnquant012[rawEP[2]], uastcUnquant012[rawEP[4]]}
		qHi := [3]uint8{uastcUnquant012[rawEP[1]], uastcUnquant012[rawEP[3]], uastcUnquant012[rawEP[5]]}
		if int(qLo[0])+int(qLo[1])+int(qLo[2]) > int(qHi[0])+int(qHi[1])+int(qHi[2]) {
			rawEP[0], rawEP[1] = rawEP[1], rawEP[0]
			rawEP[2], rawEP[3] = rawEP[3], rawEP[2]
			rawEP[4], rawEP[5] = rawEP[5], rawEP[4]
			qLo, qHi = qHi, qLo
		}
		var wMap [4]uint32
		for s := meta.minSel; s <= meta.maxSel; s++ {
			c := pal[s]
			bestK := uint32(0)
			bestD := math.MaxInt
			for k, w := range uastcWeights4 {
				r := int(uastcInterpolate(qLo[0], qHi[0], w, false))
				g := int(uastcInterpolate(qLo[1], qHi[1], w, false))
				b := int(uastcInterpolate(qLo[2], qHi[2], w, false))
				dr, dg, db := int(c[0])-r, int(c[1])-g, int(c[2])-b
				d := dr*dr + dg*dg + db*db
				if d < bestD {
					bestD = d
					bestK = uint32(k)
				}
			}
			wMap[s] = bestK
		}
		var out bits128
		out.write(0, 11, 0x242) // 4x4 grid, 4-bit weights, 1 plane
		out.write(11, 2, 0)     // 1 partition
		out.write(13, 4, 8)     // CEM 8: LDR RGB Direct
		astcEncodeISE128(&out, 17, astcQuant192, rawEP[:])

		var wBits bits128
		wPos := uint(0)
		for y := range 4 {
			rb := sel.rows[y]
			for x := range 4 {
				wBits.write(wPos, 4, wMap[(rb>>(x*2))&3])
				wPos += 4
			}
		}
		rev := wBits.reverse()
		out.lo |= rev.lo
		out.hi |= rev.hi
		out.store(dst)
		return
	}

	// Alpha ETC1S -> ASTC 4x4 dual-plane CEM 12, 2-bit weights (0x442, ccs=3, astcQuant48).
	aPal := etc1sAlphaPalette(aEp)
	if meta.minSel == meta.maxSel && aMeta.minSel == aMeta.maxSel {
		c := pal[meta.minSel]
		writeASTCVoidExtent(dst, c[0], c[1], c[2], aPal[aMeta.minSel])
		return
	}
	lo := [4]uint8{pal[meta.minSel][0], pal[meta.minSel][1], pal[meta.minSel][2], aPal[aMeta.minSel]}
	hi := [4]uint8{pal[meta.maxSel][0], pal[meta.maxSel][1], pal[meta.maxSel][2], aPal[aMeta.maxSel]}

	rawEP := [8]uint8{
		astcQuant48Nearest[lo[0]], astcQuant48Nearest[hi[0]],
		astcQuant48Nearest[lo[1]], astcQuant48Nearest[hi[1]],
		astcQuant48Nearest[lo[2]], astcQuant48Nearest[hi[2]],
		astcQuant48Nearest[lo[3]], astcQuant48Nearest[hi[3]],
	}
	qLo := [4]uint8{uastcUnquant1011[rawEP[0]], uastcUnquant1011[rawEP[2]], uastcUnquant1011[rawEP[4]], uastcUnquant1011[rawEP[6]]}
	qHi := [4]uint8{uastcUnquant1011[rawEP[1]], uastcUnquant1011[rawEP[3]], uastcUnquant1011[rawEP[5]], uastcUnquant1011[rawEP[7]]}
	// Guarantee no blue contraction even after quantization.
	if int(qLo[0])+int(qLo[1])+int(qLo[2]) > int(qHi[0])+int(qHi[1])+int(qHi[2]) {
		rawEP[0], rawEP[1] = rawEP[1], rawEP[0]
		rawEP[2], rawEP[3] = rawEP[3], rawEP[2]
		rawEP[4], rawEP[5] = rawEP[5], rawEP[4]
		rawEP[6], rawEP[7] = rawEP[7], rawEP[6]
		qLo, qHi = qHi, qLo
	}

	var cMap, aMap [4]uint32
	for s := meta.minSel; s <= meta.maxSel; s++ {
		c := pal[s]
		bestK := uint32(0)
		bestD := math.MaxInt
		for k, w := range uastcWeights2 {
			r := int(uastcInterpolate(qLo[0], qHi[0], w, false))
			g := int(uastcInterpolate(qLo[1], qHi[1], w, false))
			b := int(uastcInterpolate(qLo[2], qHi[2], w, false))
			dr, dg, db := int(c[0])-r, int(c[1])-g, int(c[2])-b
			d := dr*dr + dg*dg + db*db
			if d < bestD {
				bestD = d
				bestK = uint32(k)
			}
		}
		cMap[s] = bestK
	}
	for s := aMeta.minSel; s <= aMeta.maxSel; s++ {
		a := int(aPal[s])
		bestK := uint32(0)
		bestD := math.MaxInt
		for k, w := range uastcWeights2 {
			va := int(uastcInterpolate(qLo[3], qHi[3], w, false))
			d := a - va
			if d*d < bestD {
				bestD = d * d
				bestK = uint32(k)
			}
		}
		aMap[s] = bestK
	}

	var out bits128
	out.write(0, 11, 0x442) // 4x4 grid, 2-bit weights, 2 planes
	out.write(11, 2, 0)     // 1 partition
	out.write(13, 4, 12)    // CEM 12: LDR RGBA Direct
	out.write(128-64-2, 2, 3)
	astcEncodeISE128(&out, 17, astcQuant48, rawEP[:])

	var wBits bits128
	wPos := uint(0)
	for y := range 4 {
		rb := sel.rows[y]
		ab := aSel.rows[y]
		for x := range 4 {
			wBits.write(wPos, 2, cMap[(rb>>(x*2))&3])
			wPos += 2
			wBits.write(wPos, 2, aMap[(ab>>(x*2))&3])
			wPos += 2
		}
	}
	rev := wBits.reverse()
	out.lo |= rev.lo
	out.hi |= rev.hi
	out.store(dst)
}

// transcodeETC1SBlocksRange transcodes blocks [startBlock, endBlock) of an ETC1S level
// directly into dst (allocated for the full level in target format).
func transcodeETC1SBlocksRange(lb *etc1sLevelBlocks, dst []byte, target Format, startBlock, endBlock int) {
	ensureETC1STables()
	gd := lb.gd
	rgbBlocks := lb.rgbBlocks
	alphaBlocks := lb.alphaBlocks
	selMeta := lb.selMeta
	hasAlpha := alphaBlocks != nil

	switch target {
	case FormatETC2:
		epHdr := lb.etc1EpHdr
		for blk := startBlock; blk < endBlock; blk++ {
			ref := rgbBlocks[blk]
			word := epHdr[ref.endpointIdx] | uint64(selMeta[ref.selectorIdx].etc1Word)
			binary.BigEndian.PutUint64(dst[blk*8:blk*8+8], word)
		}
	case FormatETC2RGBA:
		epHdr := lb.etc1EpHdr
		for blk := startBlock; blk < endBlock; blk++ {
			off := blk * 16
			if hasAlpha {
				aRef := alphaBlocks[blk]
				writeETC1SAlphaToEAC(dst[off:off+8], gd.endpoints[aRef.endpointIdx], gd.selectors[aRef.selectorIdx], selMeta[aRef.selectorIdx])
			} else {
				clear(dst[off : off+8])
				dst[off] = 255
			}
			ref := rgbBlocks[blk]
			word := epHdr[ref.endpointIdx] | uint64(selMeta[ref.selectorIdx].etc1Word)
			binary.BigEndian.PutUint64(dst[off+8:off+16], word)
		}
	case FormatBC1:
		for blk := startBlock; blk < endBlock; blk++ {
			ref := rgbBlocks[blk]
			if hasAlpha {
				aRef := alphaBlocks[blk]
				writeETC1SBlockToBC1Alpha(
					dst[blk*8:blk*8+8],
					gd.endpoints[ref.endpointIdx], gd.selectors[ref.selectorIdx], selMeta[ref.selectorIdx],
					gd.endpoints[aRef.endpointIdx], gd.selectors[aRef.selectorIdx], selMeta[aRef.selectorIdx],
				)
			} else {
				writeETC1SBlockToBC1Opaque(
					dst[blk*8:blk*8+8],
					gd.endpoints[ref.endpointIdx], gd.selectors[ref.selectorIdx], selMeta[ref.selectorIdx],
				)
			}
		}
	case FormatBC3:
		for blk := startBlock; blk < endBlock; blk++ {
			off := blk * 16
			if hasAlpha {
				aRef := alphaBlocks[blk]
				writeETC1SAlphaToBC3(dst[off:off+8], gd.endpoints[aRef.endpointIdx], gd.selectors[aRef.selectorIdx], selMeta[aRef.selectorIdx])
			} else {
				dst[off], dst[off+1] = 255, 255
				clear(dst[off+2 : off+8])
			}
			ref := rgbBlocks[blk]
			writeETC1SBlockToBC1Opaque(dst[off+8:off+16], gd.endpoints[ref.endpointIdx], gd.selectors[ref.selectorIdx], selMeta[ref.selectorIdx])
		}
	case FormatBC7:
		for blk := startBlock; blk < endBlock; blk++ {
			off := blk * 16
			ref := rgbBlocks[blk]
			var aEp etc1sEndpoint
			var aSel etc1sSelector
			var aMeta etc1sSelectorMeta
			if hasAlpha {
				aRef := alphaBlocks[blk]
				aEp = gd.endpoints[aRef.endpointIdx]
				aSel = gd.selectors[aRef.selectorIdx]
				aMeta = selMeta[aRef.selectorIdx]
			}
			writeETC1SBlockToBC7(dst[off:off+16], gd.endpoints[ref.endpointIdx], gd.selectors[ref.selectorIdx], selMeta[ref.selectorIdx], hasAlpha, aEp, aSel, aMeta)
		}
	case FormatASTC4x4:
		for blk := startBlock; blk < endBlock; blk++ {
			off := blk * 16
			ref := rgbBlocks[blk]
			var aEp etc1sEndpoint
			var aSel etc1sSelector
			var aMeta etc1sSelectorMeta
			if hasAlpha {
				aRef := alphaBlocks[blk]
				aEp = gd.endpoints[aRef.endpointIdx]
				aSel = gd.selectors[aRef.selectorIdx]
				aMeta = selMeta[aRef.selectorIdx]
			}
			writeETC1SBlockToASTC(dst[off:off+16], gd.endpoints[ref.endpointIdx], gd.selectors[ref.selectorIdx], selMeta[ref.selectorIdx], hasAlpha, aEp, aSel, aMeta)
		}
	}
}

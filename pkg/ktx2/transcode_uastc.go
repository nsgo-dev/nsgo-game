package ktx2

import (
	"encoding/binary"
	"math"
	"math/bits"
	"sync"
)

// Direct block-to-block transcoders from Khronos UASTC 4x4 to ASTC 4x4, BC7,
// ETC2 RGB8, ETC2 RGBA8, BC1, and BC3 without decoding a whole mip level to RGBA.

type bits128 struct {
	lo, hi uint64
}

func loadBits128(b []byte) bits128 {
	_ = b[15]
	return bits128{
		lo: binary.LittleEndian.Uint64(b[0:8]),
		hi: binary.LittleEndian.Uint64(b[8:16]),
	}
}

func (b bits128) read(pos, count uint) uint32 {
	if count == 0 {
		return 0
	}
	mask := (uint64(1) << count) - 1
	if pos < 64 {
		v := b.lo >> pos
		if pos+count > 64 {
			v |= b.hi << (64 - pos)
		}
		return uint32(v & mask)
	}
	return uint32((b.hi >> (pos - 64)) & mask)
}

func (b *bits128) write(pos, count uint, v uint32) {
	if count == 0 {
		return
	}
	val := uint64(v)
	if pos < 64 {
		b.lo |= val << pos
		if pos+count > 64 {
			b.hi |= val >> (64 - pos)
		}
		return
	}
	b.hi |= val << (pos - 64)
}

func (b bits128) store(dst []byte) {
	_ = dst[15]
	binary.LittleEndian.PutUint64(dst[0:8], b.lo)
	binary.LittleEndian.PutUint64(dst[8:16], b.hi)
}

// reverse reverses all 128 bits so bit k moves to bit 127-k (ASTC weight order).
func (b bits128) reverse() bits128 {
	return bits128{
		lo: bits.Reverse64(b.hi),
		hi: bits.Reverse64(b.lo),
	}
}

// uastcPartMap maps a UASTC partition pattern index to a BC7 partition index
// and subset mapping (perm[bc7Sub] = uastcSub).
type uastcPartMap struct {
	part uint16
	perm [3]uint8
}

// Verified ASTC 4x4 10-bit partition seeds matching uastcPat24916, uastcPat7, and uastcPat3
// with identity subset order.
var uastcPat24916ToASTC = [30]uint16{
	28, 20, 16, 29, 91, 9, 107, 72, 149, 204,
	50, 114, 496, 17, 78, 39, 252, 828, 43, 156,
	116, 210, 476, 273, 684, 359, 246, 195, 694, 524,
}

var uastcPat7ToASTC = [19]uint16{
	36, 48, 61, 137, 161, 183, 226, 281, 302, 307,
	479, 495, 593, 594, 605, 799, 812, 988, 993,
}

var uastcPat3ToASTC = [11]uint16{
	260, 74, 32, 156, 183, 15, 745, 0, 335, 902, 254,
}

// Verified BC7 partition mappings for UASTC 2-subset and 3-subset modes.
// Modes 2, 4, 9, 16 map to BC7 2-subset partitions; Mode 7 maps to BC7 3-subset
// partitions (Mode 2) with two subsets sharing endpoints; Mode 3 maps to BC7 3-subset.
var uastcPat24916ToBC7 = [30]uastcPartMap{
	{0, [3]uint8{0, 1, 0}}, {1, [3]uint8{0, 1, 0}}, {2, [3]uint8{1, 0, 0}},
	{3, [3]uint8{0, 1, 0}}, {4, [3]uint8{1, 0, 0}}, {5, [3]uint8{0, 1, 0}},
	{6, [3]uint8{1, 0, 0}}, {7, [3]uint8{1, 0, 0}}, {8, [3]uint8{0, 1, 0}},
	{9, [3]uint8{1, 0, 0}}, {10, [3]uint8{0, 1, 0}}, {11, [3]uint8{1, 0, 0}},
	{12, [3]uint8{1, 0, 0}}, {13, [3]uint8{1, 0, 0}}, {14, [3]uint8{0, 1, 0}},
	{15, [3]uint8{1, 0, 0}}, {17, [3]uint8{1, 0, 0}}, {18, [3]uint8{1, 0, 0}},
	{19, [3]uint8{0, 1, 0}}, {20, [3]uint8{0, 1, 0}}, {21, [3]uint8{0, 1, 0}},
	{22, [3]uint8{1, 0, 0}}, {23, [3]uint8{1, 0, 0}}, {24, [3]uint8{0, 1, 0}},
	{25, [3]uint8{1, 0, 0}}, {26, [3]uint8{0, 1, 0}}, {29, [3]uint8{1, 0, 0}},
	{32, [3]uint8{1, 0, 0}}, {33, [3]uint8{1, 0, 0}}, {52, [3]uint8{1, 0, 0}},
}

var uastcPat7ToBC7 = [19]uastcPartMap{
	{10, [3]uint8{0, 1, 0}}, {11, [3]uint8{0, 1, 0}}, {0, [3]uint8{1, 0, 0}},
	{2, [3]uint8{0, 1, 0}}, {8, [3]uint8{1, 0, 1}}, {13, [3]uint8{0, 1, 0}},
	{1, [3]uint8{0, 1, 1}}, {33, [3]uint8{0, 1, 1}}, {40, [3]uint8{1, 0, 0}},
	{20, [3]uint8{0, 1, 0}}, {21, [3]uint8{0, 0, 1}}, {58, [3]uint8{1, 0, 0}},
	{3, [3]uint8{0, 0, 1}}, {32, [3]uint8{0, 1, 1}}, {59, [3]uint8{1, 1, 0}},
	{34, [3]uint8{1, 0, 0}}, {20, [3]uint8{1, 1, 0}}, {14, [3]uint8{0, 1, 0}},
	{31, [3]uint8{1, 0, 0}},
}

var uastcPat3ToBC7 = [11]uastcPartMap{
	{4, [3]uint8{0, 1, 2}}, {8, [3]uint8{1, 0, 2}}, {9, [3]uint8{1, 0, 2}},
	{10, [3]uint8{1, 2, 0}}, {11, [3]uint8{1, 2, 0}}, {12, [3]uint8{0, 1, 2}},
	{13, [3]uint8{0, 2, 1}}, {20, [3]uint8{2, 0, 1}}, {35, [3]uint8{2, 0, 1}},
	{36, [3]uint8{1, 0, 2}}, {57, [3]uint8{0, 1, 2}},
}

type uastcASTCMode struct {
	blockMode  uint16
	cem        uint8
	colorQuant uint8
	weightBits uint8
}

// Per-mode ASTC 4x4 parameters corresponding 1-to-1 with Khronos UASTC modes 0..18.
var uastcToASTCMode = [19]uastcASTCMode{
	0:  {blockMode: 0x242, cem: 8, colorQuant: astcQuant192, weightBits: 64},
	1:  {blockMode: 0x042, cem: 8, colorQuant: astcQuant256, weightBits: 32},
	2:  {blockMode: 0x053, cem: 8, colorQuant: astcQuant16, weightBits: 48},
	3:  {blockMode: 0x042, cem: 8, colorQuant: astcQuant12, weightBits: 32},
	4:  {blockMode: 0x042, cem: 8, colorQuant: astcQuant40, weightBits: 32},
	5:  {blockMode: 0x053, cem: 8, colorQuant: astcQuant256, weightBits: 48},
	6:  {blockMode: 0x442, cem: 8, colorQuant: astcQuant160, weightBits: 64},
	7:  {blockMode: 0x042, cem: 8, colorQuant: astcQuant40, weightBits: 32},
	8:  {}, // Void-Extent
	9:  {blockMode: 0x042, cem: 12, colorQuant: astcQuant16, weightBits: 32},
	10: {blockMode: 0x242, cem: 12, colorQuant: astcQuant48, weightBits: 64},
	11: {blockMode: 0x442, cem: 12, colorQuant: astcQuant48, weightBits: 64},
	12: {blockMode: 0x053, cem: 12, colorQuant: astcQuant192, weightBits: 48},
	13: {blockMode: 0x441, cem: 12, colorQuant: astcQuant256, weightBits: 32},
	14: {blockMode: 0x042, cem: 12, colorQuant: astcQuant256, weightBits: 32},
	15: {blockMode: 0x242, cem: 4, colorQuant: astcQuant256, weightBits: 64},
	16: {blockMode: 0x042, cem: 4, colorQuant: astcQuant256, weightBits: 32},
	17: {blockMode: 0x442, cem: 4, colorQuant: astcQuant256, weightBits: 64},
	18: {blockMode: 0x253, cem: 8, colorQuant: astcQuant32, weightBits: 80},
}

// Precomputed lookup tables initialized once by ensureUASTCTables.
var (
	astcPackTrits  [243]uint8
	astcPackQuints [125]uint8

	// bc7QuantEntry holds the best quantized endpoint bits and squared error to c.
	bc7Quant5  [256]uint8
	bc7Quant7  [256]uint8
	bc7Quant5P [256][2]bc7QuantErr // 5 bits + P = 6-bit effective (Mode 7)
	bc7Quant6P [256][2]bc7QuantErr // 6 bits + P = 7-bit effective (Mode 1)
	bc7Quant7P [256][2]bc7QuantErr // 7 bits + P = 8-bit effective (Modes 3, 6)

	// bc7Mode5Solid maps any 8-bit channel c to exact (e0, e1) 7-bit endpoints
	// such that Mode 5 index 1 (weight 21/64) decodes to c with 0 error.
	bc7Mode5Solid [256][2]uint8

	// astcQuant48Nearest maps an 8-bit value to its nearest scrambled astcQuant48 code.
	astcQuant48Nearest [256]uint8
	// astcQuant192Nearest maps an 8-bit value to its nearest scrambled astcQuant192 code.
	astcQuant192Nearest [256]uint8

	// eacSpanLUT picks a fast nearly-uniform (table, mul) for a given alpha span [0..255].
	eacSpanLUT [256][2]uint8
)

type bc7QuantErr struct {
	val uint8
	err uint16
}

// Weight remapping tables from UASTC weight bit widths to BC7 / BC1 / BC3.
var (
	uastcW2ToBC7W4 = [4]uint8{0, 5, 10, 15}
	uastcW3ToBC7W4 = [8]uint8{0, 2, 4, 6, 9, 11, 13, 15}
	uastcW5ToBC7W4 = [32]uint8{
		0, 0, 1, 1, 2, 2, 3, 3, 4, 4, 5, 5, 6, 6, 7, 7,
		8, 8, 9, 9, 10, 10, 11, 11, 12, 12, 13, 13, 14, 14, 15, 15,
	}
	uastcW1ToBC7W2 = [2]uint8{0, 3}

	// BC1 4-color selectors: 0 -> 0/3, 2 -> 1/3 (21/64), 3 -> 2/3 (43/64), 1 -> 3/3 (64/64).
	uastcW1ToBC1 = [2]uint8{0, 1}
	uastcW2ToBC1 = [4]uint8{0, 2, 3, 1}
	uastcW3ToBC1 = [8]uint8{0, 0, 2, 2, 3, 3, 1, 1}
	uastcW4ToBC1 = [16]uint8{0, 0, 0, 2, 2, 2, 2, 2, 3, 3, 3, 3, 3, 1, 1, 1}
	uastcW5ToBC1 = [32]uint8{
		0, 0, 0, 0, 0, 0,
		2, 2, 2, 2, 2, 2, 2, 2, 2, 2,
		3, 3, 3, 3, 3, 3, 3, 3, 3, 3,
		1, 1, 1, 1, 1, 1,
	}

	// BC3 8-entry alpha selectors (a0 > a1):
	// 0->0/7, 2->1/7, 3->2/7, 4->3/7, 5->4/7, 6->5/7, 7->6/7, 1->7/7.
	uastcW1ToBC3A = [2]uint8{0, 1}
	uastcW2ToBC3A = [4]uint8{0, 3, 6, 1}
	uastcW3ToBC3A = [8]uint8{0, 2, 3, 4, 5, 6, 7, 1}
	uastcW4ToBC3A = [16]uint8{0, 0, 2, 2, 3, 3, 4, 4, 5, 5, 6, 6, 7, 7, 1, 1}
	uastcW5ToBC3A = [32]uint8{
		0, 0, 0, 2, 2, 2, 2, 3, 3, 3, 3, 4, 4, 4, 4, 4,
		5, 5, 5, 5, 5, 6, 6, 6, 6, 7, 7, 7, 7, 1, 1, 1,
	}
)

var uastcTablesOnce sync.Once

func ensureUASTCTables() {
	uastcTablesOnce.Do(initUASTCTables)
}

func initUASTCTables() {
	initUASTCHuffTable()
	// Invert astcUnpackTrits using the smallest canonical 8-bit code for each 5-trit tuple
	// so trailing zero trits always leave upper bits zero (required for partial BISE groups).
	var seenT [243]bool
	for t := range uint32(256) {
		tr := astcUnpackTrits(t)
		key := int(tr[0]) + int(tr[1])*3 + int(tr[2])*9 + int(tr[3])*27 + int(tr[4])*81
		if !seenT[key] {
			seenT[key] = true
			astcPackTrits[key] = uint8(t)
		}
	}
	var seenQ [125]bool
	for q := range uint32(128) {
		qr := astcUnpackQuints(q)
		key := int(qr[0]) + int(qr[1])*5 + int(qr[2])*25
		if !seenQ[key] {
			seenQ[key] = true
			astcPackQuints[key] = uint8(q)
		}
	}

	// Build exact BC7 endpoint quantization tables from bc7Dequant.
	for c := range 256 {
		best5, bestD5 := uint8(0), math.MaxInt
		for v := range uint32(32) {
			d := int(bc7Dequant(v, 5)) - c
			if d*d < bestD5 {
				bestD5 = d * d
				best5 = uint8(v)
			}
		}
		bc7Quant5[c] = best5

		best7, bestD7 := uint8(0), math.MaxInt
		for v := range uint32(128) {
			d := int(bc7Dequant(v, 7)) - c
			if d*d < bestD7 {
				bestD7 = d * d
				best7 = uint8(v)
			}
		}
		bc7Quant7[c] = best7

		for p := range uint32(2) {
			bestV, bestD := uint8(0), math.MaxInt
			for e := range uint32(32) {
				d := int(bc7Dequant((e<<1)|p, 6)) - c
				if d*d < bestD {
					bestD = d * d
					bestV = uint8(e)
				}
			}
			bc7Quant5P[c][p] = bc7QuantErr{val: bestV, err: uint16(bestD)}

			bestV, bestD = 0, math.MaxInt
			for e := range uint32(64) {
				d := int(bc7Dequant((e<<1)|p, 7)) - c
				if d*d < bestD {
					bestD = d * d
					bestV = uint8(e)
				}
			}
			bc7Quant6P[c][p] = bc7QuantErr{val: bestV, err: uint16(bestD)}

			bestV, bestD = 0, math.MaxInt
			for e := range uint32(128) {
				d := int((e<<1)|p) - c
				if d*d < bestD {
					bestD = d * d
					bestV = uint8(e)
				}
			}
			bc7Quant7P[c][p] = bc7QuantErr{val: bestV, err: uint16(bestD)}
		}
	}

	// Build exact 0-error BC7 Mode 5 solid color table (index=1 -> weight 21/64)
	// in a single O(128*128) pass, keeping the lexicographically first (e0, e1) per channel value.
	var seenSolid [256]bool
	var deq7 [128]int
	for e := range uint32(128) {
		deq7[e] = int(bc7Dequant(e, 7))
	}
	foundSolid := 0
	for e0 := range 128 {
		base := 43*deq7[e0] + 32
		for e1 := range 128 {
			c := (base + 21*deq7[e1]) >> 6
			if !seenSolid[c] {
				seenSolid[c] = true
				bc7Mode5Solid[c] = [2]uint8{uint8(e0), uint8(e1)}
				foundSolid++
				if foundSolid == 256 {
					break
				}
			}
		}
		if foundSolid == 256 {
			break
		}
	}

	// Build nearest astcQuant48 (48 levels) and astcQuant192 (192 levels) tables.
	for c := range 256 {
		bestK, bestD := uint8(0), math.MaxInt
		for k, v := range uastcUnquant1011 {
			d := int(v) - c
			if d*d < bestD {
				bestD = d * d
				bestK = uint8(k)
			}
		}
		astcQuant48Nearest[c] = bestK

		bestK, bestD = 0, math.MaxInt
		for k, v := range uastcUnquant012 {
			d := int(v) - c
			if d*d < bestD {
				bestD = d * d
				bestK = uint8(k)
			}
		}
		astcQuant192Nearest[c] = bestK
	}

	// Build fast EAC (table, multiplier) lookup by alpha span [0..255].
	// Prefer well-spaced tables (table 13 for tiny spans, table 15/11/4/0 for larger spans).
	eacCandidateTables := []int{15, 14, 13, 12, 11, 8, 4, 1, 0}
	for span := range 256 {
		if span == 0 {
			eacSpanLUT[0] = [2]uint8{0, 0}
			continue
		}
		bestScore := math.MaxInt
		bestTbl, bestMul := uint8(15), uint8(1)
		for _, tbl := range eacCandidateTables {
			mods := eacModifierTable[tbl]
			modSpan := mods[7] - mods[3]
			for mul := 1; mul <= 15; mul++ {
				covered := modSpan * mul
				// Compute worst gap across [0..span] when centered.
				base := (-mods[3]*mul + (span - mods[7]*mul)) / 2
				var pal [8]int
				for k := range 8 {
					pal[k] = base + mods[k]*mul
				}
				// Evaluate max squared error on 9 evenly spaced samples across [0..span].
				score := 0
				for s := range 9 {
					target := (span * s) / 8
					bestD := math.MaxInt
					for k := range 8 {
						d := target - pal[k]
						if d*d < bestD {
							bestD = d * d
						}
					}
					score += bestD
				}
				// Slight penalty if total range vastly overshoots span.
				if covered > span*2+16 {
					score += (covered - span*2)
				}
				if score < bestScore {
					bestScore = score
					bestTbl = uint8(tbl)
					bestMul = uint8(mul)
				}
			}
		}
		eacSpanLUT[span] = [2]uint8{bestTbl, bestMul}
	}
}

// astcEncodeISE128 encodes vals into out starting at bitOffset using ASTC BISE.
func astcEncodeISE128(out *bits128, bitOffset int, quant uint8, vals []uint8) {
	ensureUASTCTables()
	astcEncodeISE128Ready(out, bitOffset, quant, vals)
}

func astcEncodeISE128Ready(out *bits128, bitOffset int, quant uint8, vals []uint8) {
	q := astcQuantTable[quant]
	nbits := uint(q.bits)
	pos := uint(bitOffset)
	mask := uint8((1 << nbits) - 1)
	count := len(vals)

	if q.trits != 0 {
		tbits := [5]uint{2, 2, 1, 2, 1}
		tshift := [5]uint{0, 2, 4, 5, 7}
		for i := 0; i < count; i += 5 {
			n := min(5, count-i)
			var tr [5]int
			for j := range n {
				tr[j] = int(vals[i+j] >> nbits)
			}
			t := uint32(astcPackTrits[tr[0]+tr[1]*3+tr[2]*9+tr[3]*27+tr[4]*81])
			for j := range n {
				if nbits > 0 {
					out.write(pos, nbits, uint32(vals[i+j]&mask))
					pos += nbits
				}
				tb := tbits[j]
				out.write(pos, tb, (t>>tshift[j])&((1<<tb)-1))
				pos += tb
			}
		}
		return
	}

	if q.quints != 0 {
		qbits := [3]uint{3, 2, 2}
		qshift := [3]uint{0, 3, 5}
		for i := 0; i < count; i += 3 {
			n := min(3, count-i)
			var qr [3]int
			for j := range n {
				qr[j] = int(vals[i+j] >> nbits)
			}
			qv := uint32(astcPackQuints[qr[0]+qr[1]*5+qr[2]*25])
			for j := range n {
				if nbits > 0 {
					out.write(pos, nbits, uint32(vals[i+j]&mask))
					pos += nbits
				}
				qb := qbits[j]
				out.write(pos, qb, (qv>>qshift[j])&((1<<qb)-1))
				pos += qb
			}
		}
		return
	}

	for i := range count {
		out.write(pos, nbits, uint32(vals[i]))
		pos += nbits
	}
}

// uastcParsed holds the unpacked fields of one 16-byte UASTC 4x4 block on the stack.
type uastcParsed struct {
	mode      uint8
	subsets   uint8
	planes    uint8
	comps     uint8
	wbits     uint8
	pat       uint8
	csel      uint8
	numEP     uint8
	rawEP     [18]uint8 // raw ASTC-BISE scrambled endpoint codes
	unqEP     [18]uint8 // unquantized 8-bit endpoint values
	w0        [16]uint8 // raw weight indices (0..(1<<wbits)-1)
	w1        [16]uint8 // second plane raw weight indices
	solidRGBA [4]uint8  // mode 8 solid RGBA
}

// parseUASTCBlock unpacks one 16-byte UASTC block into p using fast 128-bit shifts.
// Returns false on reserved/invalid mode or out-of-range partition index.
func parseUASTCBlock(block []byte, p *uastcParsed) bool {
	// The mode table is the only one read here; every decode and transcode path parses through this function, so initializing it here covers callers that never transcode (#4045).
	ensureUASTCTables()
	return parseUASTCBlockReady(block, p)
}

func parseUASTCBlockReady(block []byte, p *uastcParsed) bool {
	if len(block) < 16 {
		return false
	}
	b := loadBits128(block)
	mode := uastcHuffTable[uint8(b.lo)&0x7F]
	if mode >= 19 {
		return false
	}
	p.mode = mode
	if mode == 8 {
		p.subsets = 0
		p.planes = 0
		p.comps = 4
		p.solidRGBA[0] = uint8(b.read(5, 8))
		p.solidRGBA[1] = uint8(b.read(13, 8))
		p.solidRGBA[2] = uint8(b.read(21, 8))
		p.solidRGBA[3] = uint8(b.read(29, 8))
		return true
	}

	info := uastcModes[mode]
	p.subsets = info.subsets
	p.planes = info.planes
	p.comps = info.comps
	p.wbits = info.wbits

	// Skip mode Huffman code and transcoding hints.
	pos := uint(info.huffLen) + 1 + 1 + 1 + 3 + 3 // huff + BC1H0 + ETC1F + ETC1D + ETCI0 + ETCI1
	if info.hasBC1H1 {
		pos++
	}
	if info.hasETCBI {
		pos += 5
	}
	if info.hasETC2 {
		pos += 8
	}

	var pat uint32
	if info.patBits > 0 {
		pat = b.read(pos, uint(info.patBits))
		pos += uint(info.patBits)
	}
	p.pat = uint8(pat)

	var csel uint32
	if info.hasCSEL {
		csel = b.read(pos, 2)
		pos += 2
	} else if mode == 17 {
		csel = 3
	}
	p.csel = uint8(csel)

	var anchorMask uint16
	switch info.subsets {
	case 1:
		anchorMask = 1
	case 2:
		if mode == 7 {
			if pat >= uint32(len(uastcPat7)) {
				return false
			}
			a := uastcAnchors7[pat]
			anchorMask = (1 << a[0]) | (1 << a[1])
		} else {
			if pat >= uint32(len(uastcPat24916)) {
				return false
			}
			a := uastcAnchors24916[pat]
			anchorMask = (1 << a[0]) | (1 << a[1])
		}
	case 3:
		if pat >= uint32(len(uastcPat3)) {
			return false
		}
		a := uastcAnchors3[pat]
		anchorMask = (1 << a[0]) | (1 << a[1]) | (1 << a[2])
	}

	numEP := int(info.subsets) * int(info.comps) * 2
	p.numEP = uint8(numEP)

	var tq [18]uint32
	switch info.tritOrQuint {
	case 3:
		idx := 0
		for idx < numEP {
			rem := numEP - idx
			var nbits uint
			var count int
			switch rem {
			case 1:
				nbits, count = 2, 1
			case 2:
				nbits, count = 4, 2
			case 3:
				nbits, count = 5, 3
			case 4:
				nbits, count = 7, 4
			default:
				nbits, count = 8, 5
			}
			et := b.read(pos, nbits)
			pos += nbits
			if et >= 243 {
				et -= 243
			}
			for range count {
				tq[idx] = et % 3
				et /= 3
				idx++
			}
		}
	case 5:
		idx := 0
		for idx < numEP {
			nbits := uint(7)
			switch numEP - idx {
			case 1:
				nbits = 3
			case 2:
				nbits = 5
			}
			eq := b.read(pos, nbits)
			pos += nbits
			if eq >= 125 {
				eq -= 125
			}
			for range 3 {
				if idx < numEP {
					tq[idx] = eq % 5
					eq /= 5
					idx++
				}
			}
		}
	}

	ebits := uint(info.ebits)
	if info.tritOrQuint == 0 {
		for i := range numEP {
			eb := b.read(pos, ebits)
			pos += ebits
			p.rawEP[i] = uint8(eb)
			p.unqEP[i] = replicateTo8(eb, info.ebits)
		}
	} else {
		for i := range numEP {
			eb := b.read(pos, ebits)
			pos += ebits
			key := (tq[i] << ebits) | eb
			p.rawEP[i] = uint8(key)
			switch mode {
			case 3:
				p.unqEP[i] = uastcUnquant3[key]
			case 4, 7:
				p.unqEP[i] = uastcUnquant47[key]
			case 10, 11:
				p.unqEP[i] = uastcUnquant1011[key]
			case 6:
				p.unqEP[i] = uastcUnquant6[key]
			case 0, 12:
				p.unqEP[i] = uastcUnquant012[key]
			}
		}
	}

	wbits := uint(info.wbits)
	// Shift the 128-bit block right to pos once so weight reads are branchless.
	var curLo, curHi uint64
	if pos == 0 {
		curLo, curHi = b.lo, b.hi
	} else if pos < 64 {
		curLo = (b.lo >> pos) | (b.hi << (64 - pos))
		curHi = b.hi >> pos
	} else {
		curLo = b.hi >> (pos - 64)
		curHi = 0
	}
	wMask := (uint64(1) << wbits) - 1
	aBits := wbits - 1
	aMask := (uint64(1) << aBits) - 1
	wShiftHi := 64 - wbits
	aShiftHi := 64 - aBits

	if info.planes == 1 {
		if info.subsets == 1 {
			// Anchor is always texel 0 for single-subset modes.
			if aBits > 0 {
				p.w0[0] = uint8(curLo & aMask)
				curLo = (curLo >> aBits) | (curHi << aShiftHi)
				curHi >>= aBits
			} else {
				p.w0[0] = 0
			}
			for i := 1; i < 16; i++ {
				p.w0[i] = uint8(curLo & wMask)
				curLo = (curLo >> wbits) | (curHi << wShiftHi)
				curHi >>= wbits
			}
		} else {
			for i := range uint(16) {
				if (anchorMask>>i)&1 != 0 {
					if aBits > 0 {
						p.w0[i] = uint8(curLo & aMask)
						curLo = (curLo >> aBits) | (curHi << aShiftHi)
						curHi >>= aBits
					} else {
						p.w0[i] = 0
					}
				} else {
					p.w0[i] = uint8(curLo & wMask)
					curLo = (curLo >> wbits) | (curHi << wShiftHi)
					curHi >>= wbits
				}
			}
		}
	} else {
		for i := range uint(16) {
			if (anchorMask>>i)&1 != 0 {
				if aBits > 0 {
					p.w0[i] = uint8(curLo & aMask)
					curLo = (curLo >> aBits) | (curHi << aShiftHi)
					curHi >>= aBits
					p.w1[i] = uint8(curLo & aMask)
					curLo = (curLo >> aBits) | (curHi << aShiftHi)
					curHi >>= aBits
				} else {
					p.w0[i] = 0
					p.w1[i] = 0
				}
			} else {
				p.w0[i] = uint8(curLo & wMask)
				curLo = (curLo >> wbits) | (curHi << wShiftHi)
				curHi >>= wbits
				p.w1[i] = uint8(curLo & wMask)
				curLo = (curLo >> wbits) | (curHi << wShiftHi)
				curHi >>= wbits
			}
		}
	}
	return true
}

func (p *uastcParsed) expandEndpoints() (ep [3][2][4]uint8) {
	eIdx := 0
	for s := range int(p.subsets) {
		switch p.comps {
		case 3:
			ep[s][0] = [4]uint8{p.unqEP[eIdx+0], p.unqEP[eIdx+2], p.unqEP[eIdx+4], 255}
			ep[s][1] = [4]uint8{p.unqEP[eIdx+1], p.unqEP[eIdx+3], p.unqEP[eIdx+5], 255}
			eIdx += 6
		case 4:
			ep[s][0] = [4]uint8{p.unqEP[eIdx+0], p.unqEP[eIdx+2], p.unqEP[eIdx+4], p.unqEP[eIdx+6]}
			ep[s][1] = [4]uint8{p.unqEP[eIdx+1], p.unqEP[eIdx+3], p.unqEP[eIdx+5], p.unqEP[eIdx+7]}
			eIdx += 8
		case 2:
			l0, l1 := p.unqEP[eIdx+0], p.unqEP[eIdx+1]
			a0, a1 := p.unqEP[eIdx+2], p.unqEP[eIdx+3]
			ep[s][0] = [4]uint8{l0, l0, l0, a0}
			ep[s][1] = [4]uint8{l1, l1, l1, a1}
			eIdx += 4
		}
	}
	return ep
}

func (p *uastcParsed) subsetMap() *[16]uint8 {
	switch p.subsets {
	case 2:
		if p.mode == 7 {
			return &uastcPat7[p.pat]
		}
		return &uastcPat24916[p.pat]
	case 3:
		return &uastcPat3[p.pat]
	default:
		return nil
	}
}

func (p *uastcParsed) decodePixels(srgb bool, out *[16][4]uint8) {
	if p.mode == 8 {
		c := p.solidRGBA
		for i := range 16 {
			out[i] = c
		}
		return
	}
	var wtab []uint32
	switch p.wbits {
	case 1:
		wtab = uastcWeights1[:]
	case 2:
		wtab = uastcWeights2[:]
	case 3:
		wtab = uastcWeights3[:]
	case 4:
		wtab = uastcWeights4[:]
	case 5:
		wtab = uastcWeights5[:]
	default:
		clear(out[:])
		return
	}
	wMask := uint8(len(wtab) - 1)
	ep := p.expandEndpoints()

	if p.subsets == 1 && p.planes == 1 {
		lo, hi := ep[0][0], ep[0][1]
		var b0, b1, b2, b3, d0, d1, d2, d3 int32
		if srgb {
			cl0, ch0 := int32(lo[0])<<8|0x80, int32(hi[0])<<8|0x80
			cl1, ch1 := int32(lo[1])<<8|0x80, int32(hi[1])<<8|0x80
			cl2, ch2 := int32(lo[2])<<8|0x80, int32(hi[2])<<8|0x80
			cl3, ch3 := int32(lo[3])<<8|0x80, int32(hi[3])<<8|0x80
			b0, d0 = cl0*64+32, ch0-cl0
			b1, d1 = cl1*64+32, ch1-cl1
			b2, d2 = cl2*64+32, ch2-cl2
			b3, d3 = cl3*64+32, ch3-cl3
		} else {
			cl0, ch0 := int32(lo[0])<<8|int32(lo[0]), int32(hi[0])<<8|int32(hi[0])
			cl1, ch1 := int32(lo[1])<<8|int32(lo[1]), int32(hi[1])<<8|int32(hi[1])
			cl2, ch2 := int32(lo[2])<<8|int32(lo[2]), int32(hi[2])<<8|int32(hi[2])
			cl3, ch3 := int32(lo[3])<<8|int32(lo[3]), int32(hi[3])<<8|int32(hi[3])
			b0, d0 = cl0*64+32, ch0-cl0
			b1, d1 = cl1*64+32, ch1-cl1
			b2, d2 = cl2*64+32, ch2-cl2
			b3, d3 = cl3*64+32, ch3-cl3
		}
		if lo[3] == 255 && hi[3] == 255 {
			for i := range 16 {
				w := int32(wtab[p.w0[i]&wMask])
				out[i] = [4]uint8{
					uint8(uint32(b0+d0*w) >> 14),
					uint8(uint32(b1+d1*w) >> 14),
					uint8(uint32(b2+d2*w) >> 14),
					255,
				}
			}
		} else {
			for i := range 16 {
				w := int32(wtab[p.w0[i]&wMask])
				out[i] = [4]uint8{
					uint8(uint32(b0+d0*w) >> 14),
					uint8(uint32(b1+d1*w) >> 14),
					uint8(uint32(b2+d2*w) >> 14),
					uint8(uint32(b3+d3*w) >> 14),
				}
			}
		}
		return
	}

	// Precompute per-subset endpoint linear interpolation coefficients.
	var base [3][4]int32
	var diff [3][4]int32
	for s := range int(p.subsets) {
		lo, hi := ep[s][0], ep[s][1]
		for ch := range 4 {
			var cl, chv int32
			if srgb {
				cl = (int32(lo[ch]) << 8) | 0x80
				chv = (int32(hi[ch]) << 8) | 0x80
			} else {
				cl = (int32(lo[ch]) << 8) | int32(lo[ch])
				chv = (int32(hi[ch]) << 8) | int32(hi[ch])
			}
			base[s][ch] = cl*64 + 32
			diff[s][ch] = chv - cl
		}
	}

	subMap := p.subsetMap()
	if p.planes == 1 {
		for i := range 16 {
			s := subMap[i]
			w := int32(wtab[p.w0[i]&wMask])
			b := &base[s]
			d := &diff[s]
			out[i] = [4]uint8{
				uint8(uint32(b[0]+d[0]*w) >> 14),
				uint8(uint32(b[1]+d[1]*w) >> 14),
				uint8(uint32(b[2]+d[2]*w) >> 14),
				uint8(uint32(b[3]+d[3]*w) >> 14),
			}
		}
		return
	}

	// 2-plane mode (always 1 subset in UASTC).
	b := &base[0]
	d := &diff[0]
	csel := p.csel
	for i := range 16 {
		w0 := int32(wtab[p.w0[i]&wMask])
		w1 := int32(wtab[p.w1[i]&wMask])
		out[i] = [4]uint8{
			uint8(uint32(b[0]+d[0]*w0) >> 14),
			uint8(uint32(b[1]+d[1]*w0) >> 14),
			uint8(uint32(b[2]+d[2]*w0) >> 14),
			uint8(uint32(b[3]+d[3]*w0) >> 14),
		}
		out[i][csel] = uint8(uint32(b[csel]+d[csel]*w1) >> 14)
	}
}

// --- UASTC -> ASTC 4x4 (Exact 1-to-1 lossless transcode) ---

func writeASTCVoidExtent(dst []byte, r, g, b, a uint8) {
	_ = dst[15]
	dst[0] = 0xFC
	dst[1] = 0xFD
	dst[2], dst[3], dst[4], dst[5], dst[6], dst[7] = 0xFF, 0xFF, 0xFF, 0xFF, 0xFF, 0xFF
	binary.LittleEndian.PutUint16(dst[8:10], uint16(r)<<8|uint16(r))
	binary.LittleEndian.PutUint16(dst[10:12], uint16(g)<<8|uint16(g))
	binary.LittleEndian.PutUint16(dst[12:14], uint16(b)<<8|uint16(b))
	binary.LittleEndian.PutUint16(dst[14:16], uint16(a)<<8|uint16(a))
}

func transcodeUASTCBlockToASTC(src, dst []byte) {
	ensureUASTCTables()
	transcodeUASTCBlockToASTCReady(src, dst)
}

func transcodeUASTCBlockToASTCReady(src, dst []byte) {
	var p uastcParsed
	if !parseUASTCBlockReady(src, &p) {
		writeASTCVoidExtent(dst, 255, 0, 255, 255)
		return
	}
	if p.mode == 8 {
		writeASTCVoidExtent(dst, p.solidRGBA[0], p.solidRGBA[1], p.solidRGBA[2], p.solidRGBA[3])
		return
	}

	m := uastcToASTCMode[p.mode]

	// Prevent ASTC blue-contraction on CEM 8 (RGB Direct) and CEM 12 (RGBA Direct):
	// if sum(RGB0) > sum(RGB1) for a subset, swap its endpoint pairs and invert its weights.
	var flipSub [3]bool
	if m.cem == 8 || m.cem == 12 {
		stride := int(p.comps) * 2
		for s := range int(p.subsets) {
			base := s * stride
			sum0 := int(p.unqEP[base+0]) + int(p.unqEP[base+2]) + int(p.unqEP[base+4])
			sum1 := int(p.unqEP[base+1]) + int(p.unqEP[base+3]) + int(p.unqEP[base+5])
			if sum0 > sum1 {
				flipSub[s] = true
				for c := range int(p.comps) {
					p.rawEP[base+c*2], p.rawEP[base+c*2+1] = p.rawEP[base+c*2+1], p.rawEP[base+c*2]
				}
			}
		}
	}

	var out bits128
	out.write(0, 11, uint32(m.blockMode))
	out.write(11, 2, uint32(p.subsets-1))

	var colorStart int
	if p.subsets == 1 {
		out.write(13, 4, uint32(m.cem))
		colorStart = 17
	} else {
		var seed uint16
		switch p.subsets {
		case 2:
			if p.mode == 7 {
				seed = uastcPat7ToASTC[p.pat]
			} else {
				seed = uastcPat24916ToASTC[p.pat]
			}
		case 3:
			seed = uastcPat3ToASTC[p.pat]
		}
		out.write(13, 10, uint32(seed))
		out.write(23, 6, uint32(m.cem)<<2) // baseClass=0 (shared CEM)
		colorStart = 29
	}

	if p.planes == 2 {
		out.write(uint(128-int(m.weightBits)-2), 2, uint32(p.csel))
	}

	astcEncodeISE128Ready(&out, colorStart, m.colorQuant, p.rawEP[:p.numEP])

	var wBits bits128
	wbits := uint(p.wbits)
	maxW := uint8((1 << wbits) - 1)
	wPos := uint(0)

	if p.planes == 1 {
		if p.subsets == 1 {
			if flipSub[0] {
				for i := range 16 {
					wBits.write(wPos, wbits, uint32(maxW-p.w0[i]))
					wPos += wbits
				}
			} else {
				for i := range 16 {
					wBits.write(wPos, wbits, uint32(p.w0[i]))
					wPos += wbits
				}
			}
		} else {
			subMap := p.subsetMap()
			for i := range 16 {
				w := p.w0[i]
				if flipSub[subMap[i]] {
					w = maxW - w
				}
				wBits.write(wPos, wbits, uint32(w))
				wPos += wbits
			}
		}
	} else {
		// Dual-plane UASTC modes are always single-subset.
		if flipSub[0] {
			for i := range 16 {
				wBits.write(wPos, wbits, uint32(maxW-p.w0[i]))
				wPos += wbits
				wBits.write(wPos, wbits, uint32(maxW-p.w1[i]))
				wPos += wbits
			}
		} else {
			for i := range 16 {
				wBits.write(wPos, wbits, uint32(p.w0[i]))
				wPos += wbits
				wBits.write(wPos, wbits, uint32(p.w1[i]))
				wPos += wbits
			}
		}
	}

	rev := wBits.reverse()
	out.lo |= rev.lo
	out.hi |= rev.hi
	out.store(dst)
}

// --- UASTC -> BC7 (Direct multi-mode transcode: BC7 modes 1, 2, 3, 5, 6, 7) ---

func writeBC7Mode5Solid(dst []byte, c [4]uint8) {
	ensureUASTCTables()
	writeBC7Mode5SolidReady(dst, c)
}

func writeBC7Mode5SolidReady(dst []byte, c [4]uint8) {
	rPair := bc7Mode5Solid[c[0]]
	gPair := bc7Mode5Solid[c[1]]
	bPair := bc7Mode5Solid[c[2]]
	var out bits128
	out.write(5, 1, 1) // Mode 5
	// rotation = 0 (bits 6..7)
	out.write(8, 7, uint32(rPair[0]))
	out.write(15, 7, uint32(rPair[1]))
	out.write(22, 7, uint32(gPair[0]))
	out.write(29, 7, uint32(gPair[1]))
	out.write(36, 7, uint32(bPair[0]))
	out.write(43, 7, uint32(bPair[1]))
	out.write(50, 8, uint32(c[3]))
	out.write(58, 8, uint32(c[3]))
	// idx1: all 16 texels = 1 (texel 0 uses 1 bit = 1, texels 1..15 use 2 bits = 01).
	out.write(66, 31, 0x2AAAAAAB)
	// idx2: all 0 (uses a0).
	out.store(dst)
}

func writeBC7Mode6Direct(dst []byte, lo, hi [4]uint8, idx [16]uint8, opaqueAlpha bool) {
	if idx[0] >= 8 {
		lo, hi = hi, lo
		for i := range 16 {
			idx[i] = 15 - idx[i]
		}
	}
	var p0, p1 uint32
	if opaqueAlpha {
		// Keep alpha = 255 exact (127<<1 | 1 == 255) on opaque blocks.
		p0, p1 = 1, 1
	} else {
		e00 := int(bc7Quant7P[lo[0]][0].err) + int(bc7Quant7P[lo[1]][0].err) + int(bc7Quant7P[lo[2]][0].err) + int(bc7Quant7P[lo[3]][0].err)
		e01 := int(bc7Quant7P[lo[0]][1].err) + int(bc7Quant7P[lo[1]][1].err) + int(bc7Quant7P[lo[2]][1].err) + int(bc7Quant7P[lo[3]][1].err)
		if e01 < e00 {
			p0 = 1
		}
		e10 := int(bc7Quant7P[hi[0]][0].err) + int(bc7Quant7P[hi[1]][0].err) + int(bc7Quant7P[hi[2]][0].err) + int(bc7Quant7P[hi[3]][0].err)
		e11 := int(bc7Quant7P[hi[0]][1].err) + int(bc7Quant7P[hi[1]][1].err) + int(bc7Quant7P[hi[2]][1].err) + int(bc7Quant7P[hi[3]][1].err)
		if e11 < e10 {
			p1 = 1
		}
	}

	var out bits128
	out.write(6, 1, 1) // Mode 6
	pos := uint(7)
	for ch := range 4 {
		out.write(pos, 7, uint32(bc7Quant7P[lo[ch]][p0].val))
		pos += 7
		out.write(pos, 7, uint32(bc7Quant7P[hi[ch]][p1].val))
		pos += 7
	}
	out.write(pos, 1, p0)
	pos++
	out.write(pos, 1, p1)
	pos++
	out.write(pos, 3, uint32(idx[0]))
	pos += 3
	for i := 1; i < 16; i++ {
		out.write(pos, 4, uint32(idx[i]))
		pos += 4
	}
	out.store(dst)
}

func writeBC7Mode5Direct(dst []byte, lo, hi [4]uint8, w0, w1 [16]uint8, csel uint8) {
	// Rotation maps csel channel into the A slot (plane 1):
	// csel=0(R)->rot=1, csel=1(G)->rot=2, csel=2(B)->rot=3, csel=3(A)->rot=0.
	rot := (csel + 1) & 3
	if rot != 0 {
		ch := rot - 1
		lo[3], lo[ch] = lo[ch], lo[3]
		hi[3], hi[ch] = hi[ch], hi[3]
	}
	if w0[0] >= 2 {
		lo[0], hi[0] = hi[0], lo[0]
		lo[1], hi[1] = hi[1], lo[1]
		lo[2], hi[2] = hi[2], lo[2]
		for i := range 16 {
			w0[i] = 3 - w0[i]
		}
	}
	if w1[0] >= 2 {
		lo[3], hi[3] = hi[3], lo[3]
		for i := range 16 {
			w1[i] = 3 - w1[i]
		}
	}

	var out bits128
	out.write(5, 1, 1) // Mode 5
	out.write(6, 2, uint32(rot))
	pos := uint(8)
	for ch := range 3 {
		out.write(pos, 7, uint32(bc7Quant7[lo[ch]]))
		pos += 7
		out.write(pos, 7, uint32(bc7Quant7[hi[ch]]))
		pos += 7
	}
	out.write(pos, 8, uint32(lo[3]))
	pos += 8
	out.write(pos, 8, uint32(hi[3]))
	pos += 8
	out.write(pos, 1, uint32(w0[0]))
	pos++
	for i := 1; i < 16; i++ {
		out.write(pos, 2, uint32(w0[i]))
		pos += 2
	}
	out.write(pos, 1, uint32(w1[0]))
	pos++
	for i := 1; i < 16; i++ {
		out.write(pos, 2, uint32(w1[i]))
		pos += 2
	}
	out.store(dst)
}

func writeBC7Mode1Direct(dst []byte, part uint16, ep [2][2][4]uint8, w [16]uint8) {
	subOf := &bc7Partition2[part]
	a1 := int(bc7Anchor2Second[part])
	var flip [2]bool
	if w[0] >= 4 {
		ep[0][0], ep[0][1] = ep[0][1], ep[0][0]
		flip[0] = true
	}
	if w[a1] >= 4 {
		ep[1][0], ep[1][1] = ep[1][1], ep[1][0]
		flip[1] = true
	}

	var pBit [2]uint32
	for s := range 2 {
		err0, err1 := 0, 0
		for ch := range 3 {
			err0 += int(bc7Quant6P[ep[s][0][ch]][0].err) + int(bc7Quant6P[ep[s][1][ch]][0].err)
			err1 += int(bc7Quant6P[ep[s][0][ch]][1].err) + int(bc7Quant6P[ep[s][1][ch]][1].err)
		}
		if err1 < err0 {
			pBit[s] = 1
		}
	}

	var out bits128
	out.write(1, 1, 1) // Mode 1
	out.write(2, 6, uint32(part))
	pos := uint(8)
	for ch := range 3 {
		for s := range 2 {
			p := pBit[s]
			out.write(pos, 6, uint32(bc7Quant6P[ep[s][0][ch]][p].val))
			pos += 6
			out.write(pos, 6, uint32(bc7Quant6P[ep[s][1][ch]][p].val))
			pos += 6
		}
	}
	out.write(pos, 1, pBit[0])
	pos++
	out.write(pos, 1, pBit[1])
	pos++
	for i := range 16 {
		s := subOf[i]
		wi := w[i]
		if flip[s] {
			wi = 7 - wi
		}
		nb := uint(3)
		if i == 0 || i == a1 {
			nb = 2
		}
		out.write(pos, nb, uint32(wi))
		pos += nb
	}
	out.store(dst)
}

func writeBC7Mode2Direct(dst []byte, part uint16, ep [3][2][4]uint8, w [16]uint8) {
	subOf := &bc7Partition3[part]
	a1 := int(bc7Anchor3Second[part])
	a2 := int(bc7Anchor3Third[part])
	var flip [3]bool
	if w[0] >= 2 {
		ep[0][0], ep[0][1] = ep[0][1], ep[0][0]
		flip[0] = true
	}
	if w[a1] >= 2 {
		ep[1][0], ep[1][1] = ep[1][1], ep[1][0]
		flip[1] = true
	}
	if w[a2] >= 2 {
		ep[2][0], ep[2][1] = ep[2][1], ep[2][0]
		flip[2] = true
	}

	var out bits128
	out.write(2, 1, 1) // Mode 2
	out.write(3, 6, uint32(part))
	pos := uint(9)
	for ch := range 3 {
		for s := range 3 {
			out.write(pos, 5, uint32(bc7Quant5[ep[s][0][ch]]))
			pos += 5
			out.write(pos, 5, uint32(bc7Quant5[ep[s][1][ch]]))
			pos += 5
		}
	}
	for i := range 16 {
		s := subOf[i]
		wi := w[i]
		if flip[s] {
			wi = 3 - wi
		}
		nb := uint(2)
		if i == 0 || i == a1 || i == a2 {
			nb = 1
		}
		out.write(pos, nb, uint32(wi))
		pos += nb
	}
	out.store(dst)
}

func writeBC7Mode3Direct(dst []byte, part uint16, ep [2][2][4]uint8, w [16]uint8) {
	subOf := &bc7Partition2[part]
	a1 := int(bc7Anchor2Second[part])
	var flip [2]bool
	if w[0] >= 2 {
		ep[0][0], ep[0][1] = ep[0][1], ep[0][0]
		flip[0] = true
	}
	if w[a1] >= 2 {
		ep[1][0], ep[1][1] = ep[1][1], ep[1][0]
		flip[1] = true
	}

	var pBit [4]uint32
	for e := range 4 {
		c := ep[e>>1][e&1]
		e0 := int(bc7Quant7P[c[0]][0].err) + int(bc7Quant7P[c[1]][0].err) + int(bc7Quant7P[c[2]][0].err)
		e1 := int(bc7Quant7P[c[0]][1].err) + int(bc7Quant7P[c[1]][1].err) + int(bc7Quant7P[c[2]][1].err)
		if e1 < e0 {
			pBit[e] = 1
		}
	}

	var out bits128
	out.write(3, 1, 1) // Mode 3
	out.write(4, 6, uint32(part))
	pos := uint(10)
	for ch := range 3 {
		for e := range 4 {
			out.write(pos, 7, uint32(bc7Quant7P[ep[e>>1][e&1][ch]][pBit[e]].val))
			pos += 7
		}
	}
	for e := range 4 {
		out.write(pos, 1, pBit[e])
		pos++
	}
	for i := range 16 {
		s := subOf[i]
		wi := w[i]
		if flip[s] {
			wi = 3 - wi
		}
		nb := uint(2)
		if i == 0 || i == a1 {
			nb = 1
		}
		out.write(pos, nb, uint32(wi))
		pos += nb
	}
	out.store(dst)
}

func writeBC7Mode7Direct(dst []byte, part uint16, ep [2][2][4]uint8, w [16]uint8) {
	subOf := &bc7Partition2[part]
	a1 := int(bc7Anchor2Second[part])
	var flip [2]bool
	if w[0] >= 2 {
		ep[0][0], ep[0][1] = ep[0][1], ep[0][0]
		flip[0] = true
	}
	if w[a1] >= 2 {
		ep[1][0], ep[1][1] = ep[1][1], ep[1][0]
		flip[1] = true
	}

	var pBit [4]uint32
	for e := range 4 {
		c := ep[e>>1][e&1]
		e0 := int(bc7Quant5P[c[0]][0].err) + int(bc7Quant5P[c[1]][0].err) + int(bc7Quant5P[c[2]][0].err) + int(bc7Quant5P[c[3]][0].err)
		e1 := int(bc7Quant5P[c[0]][1].err) + int(bc7Quant5P[c[1]][1].err) + int(bc7Quant5P[c[2]][1].err) + int(bc7Quant5P[c[3]][1].err)
		if e1 < e0 {
			pBit[e] = 1
		}
	}

	var out bits128
	out.write(7, 1, 1) // Mode 7
	out.write(8, 6, uint32(part))
	pos := uint(14)
	for ch := range 4 {
		for e := range 4 {
			out.write(pos, 5, uint32(bc7Quant5P[ep[e>>1][e&1][ch]][pBit[e]].val))
			pos += 5
		}
	}
	for e := range 4 {
		out.write(pos, 1, pBit[e])
		pos++
	}
	for i := range 16 {
		s := subOf[i]
		wi := w[i]
		if flip[s] {
			wi = 3 - wi
		}
		nb := uint(2)
		if i == 0 || i == a1 {
			nb = 1
		}
		out.write(pos, nb, uint32(wi))
		pos += nb
	}
	out.store(dst)
}

func transcodeUASTCBlockToBC7(src, dst []byte) {
	ensureUASTCTables()
	transcodeUASTCBlockToBC7Ready(src, dst)
}

func transcodeUASTCBlockToBC7Ready(src, dst []byte) {
	var p uastcParsed
	if !parseUASTCBlockReady(src, &p) {
		writeBC7Mode5SolidReady(dst, [4]uint8{255, 0, 255, 255})
		return
	}
	if p.mode == 8 {
		writeBC7Mode5SolidReady(dst, p.solidRGBA)
		return
	}

	ep := p.expandEndpoints()

	switch p.mode {
	case 0, 10, 15: // 1-subset, 4-bit weights -> BC7 Mode 6
		writeBC7Mode6Direct(dst, ep[0][0], ep[0][1], p.w0, p.comps == 3)
	case 1, 14: // 1-subset, 2-bit weights -> BC7 Mode 6
		var idx [16]uint8
		for i := range 16 {
			idx[i] = uastcW2ToBC7W4[p.w0[i]]
		}
		writeBC7Mode6Direct(dst, ep[0][0], ep[0][1], idx, p.comps == 3)
	case 5, 12: // 1-subset, 3-bit weights -> BC7 Mode 6
		var idx [16]uint8
		for i := range 16 {
			idx[i] = uastcW3ToBC7W4[p.w0[i]]
		}
		writeBC7Mode6Direct(dst, ep[0][0], ep[0][1], idx, p.comps == 3)
	case 18: // 1-subset, 5-bit weights -> BC7 Mode 6
		var idx [16]uint8
		for i := range 16 {
			idx[i] = uastcW5ToBC7W4[p.w0[i]]
		}
		writeBC7Mode6Direct(dst, ep[0][0], ep[0][1], idx, true)
	case 2: // 2-subset RGB, 3-bit weights -> BC7 Mode 1
		pm := uastcPat24916ToBC7[p.pat]
		ep2 := [2][2][4]uint8{ep[pm.perm[0]], ep[pm.perm[1]]}
		writeBC7Mode1Direct(dst, pm.part, ep2, p.w0)
	case 4: // 2-subset RGB, 2-bit weights -> BC7 Mode 3
		pm := uastcPat24916ToBC7[p.pat]
		ep2 := [2][2][4]uint8{ep[pm.perm[0]], ep[pm.perm[1]]}
		writeBC7Mode3Direct(dst, pm.part, ep2, p.w0)
	case 7: // 2-subset RGB (pat7), 2-bit weights -> BC7 Mode 2 (3-subset)
		pm := uastcPat7ToBC7[p.pat]
		ep3 := [3][2][4]uint8{ep[pm.perm[0]], ep[pm.perm[1]], ep[pm.perm[2]]}
		writeBC7Mode2Direct(dst, pm.part, ep3, p.w0)
	case 3: // 3-subset RGB, 2-bit weights -> BC7 Mode 2
		pm := uastcPat3ToBC7[p.pat]
		ep3 := [3][2][4]uint8{ep[pm.perm[0]], ep[pm.perm[1]], ep[pm.perm[2]]}
		writeBC7Mode2Direct(dst, pm.part, ep3, p.w0)
	case 9, 16: // 2-subset RGBA/LA, 2-bit weights -> BC7 Mode 7
		pm := uastcPat24916ToBC7[p.pat]
		ep2 := [2][2][4]uint8{ep[pm.perm[0]], ep[pm.perm[1]]}
		writeBC7Mode7Direct(dst, pm.part, ep2, p.w0)
	case 6, 11, 17: // 1-subset dual-plane, 2-bit weights -> BC7 Mode 5
		writeBC7Mode5Direct(dst, ep[0][0], ep[0][1], p.w0, p.w1, p.csel)
	case 13: // 1-subset dual-plane, 1-bit weights -> BC7 Mode 5
		var w0, w1 [16]uint8
		for i := range 16 {
			w0[i] = uastcW1ToBC7W2[p.w0[i]]
			w1[i] = uastcW1ToBC7W2[p.w1[i]]
		}
		writeBC7Mode5Direct(dst, ep[0][0], ep[0][1], w0, w1, p.csel)
	}
}

// --- UASTC -> BC1 / BC3 (Direct single-subset & fast integer multi-subset) ---

func mapUASTCWeightsToBC1(w []uint8, wbits uint8, flip bool) uint32 {
	maxW := uint8((1 << wbits) - 1)
	var indices uint32
	switch wbits {
	case 1:
		for i := range 16 {
			wi := w[i]
			if flip {
				wi = maxW - wi
			}
			indices |= uint32(uastcW1ToBC1[wi]) << (2 * i)
		}
	case 2:
		for i := range 16 {
			wi := w[i]
			if flip {
				wi = maxW - wi
			}
			indices |= uint32(uastcW2ToBC1[wi]) << (2 * i)
		}
	case 3:
		for i := range 16 {
			wi := w[i]
			if flip {
				wi = maxW - wi
			}
			indices |= uint32(uastcW3ToBC1[wi]) << (2 * i)
		}
	case 4:
		for i := range 16 {
			wi := w[i]
			if flip {
				wi = maxW - wi
			}
			indices |= uint32(uastcW4ToBC1[wi]) << (2 * i)
		}
	case 5:
		for i := range 16 {
			wi := w[i]
			if flip {
				wi = maxW - wi
			}
			indices |= uint32(uastcW5ToBC1[wi]) << (2 * i)
		}
	}
	return indices
}

func mapUASTCWeightsToBC3Alpha(dst []byte, a0, a1 uint8, w []uint8, wbits uint8) {
	if a0 == a1 {
		dst[0], dst[1] = a0, a1
		clear(dst[2:8])
		return
	}
	flip := false
	if a0 < a1 {
		a0, a1 = a1, a0
		flip = true
	}
	maxW := uint8((1 << wbits) - 1)
	var bits48 uint64
	switch wbits {
	case 1:
		for i := range 16 {
			wi := w[i]
			if flip {
				wi = maxW - wi
			}
			bits48 |= uint64(uastcW1ToBC3A[wi]) << (3 * i)
		}
	case 2:
		for i := range 16 {
			wi := w[i]
			if flip {
				wi = maxW - wi
			}
			bits48 |= uint64(uastcW2ToBC3A[wi]) << (3 * i)
		}
	case 3:
		for i := range 16 {
			wi := w[i]
			if flip {
				wi = maxW - wi
			}
			bits48 |= uint64(uastcW3ToBC3A[wi]) << (3 * i)
		}
	case 4:
		for i := range 16 {
			wi := w[i]
			if flip {
				wi = maxW - wi
			}
			bits48 |= uint64(uastcW4ToBC3A[wi]) << (3 * i)
		}
	case 5:
		for i := range 16 {
			wi := w[i]
			if flip {
				wi = maxW - wi
			}
			bits48 |= uint64(uastcW5ToBC3A[wi]) << (3 * i)
		}
	}
	dst[0] = a0
	dst[1] = a1
	dst[2] = byte(bits48)
	dst[3] = byte(bits48 >> 8)
	dst[4] = byte(bits48 >> 16)
	dst[5] = byte(bits48 >> 24)
	dst[6] = byte(bits48 >> 32)
	dst[7] = byte(bits48 >> 40)
}

// encodeBC1BlockFast compresses 16 RGBA pixels to BC1 in pure integer arithmetic
// using farthest-pair endpoint selection (handles opposite-hue and multi-subset blocks
// accurately without float64 PCA/refinement).
func encodeBC1BlockFast(dst []byte, pix *[16][4]uint8, allowAlpha bool) {
	var sumR, sumG, sumB int
	opaqueCount := 0
	hasTrans := false
	for i := range 16 {
		if allowAlpha && pix[i][3] < 128 {
			hasTrans = true
			continue
		}
		opaqueCount++
		sumR += int(pix[i][0])
		sumG += int(pix[i][1])
		sumB += int(pix[i][2])
	}
	if opaqueCount == 0 {
		binary.LittleEndian.PutUint16(dst[0:2], 0)
		binary.LittleEndian.PutUint16(dst[2:4], 0)
		binary.LittleEndian.PutUint32(dst[4:8], 0xFFFFFFFF)
		return
	}
	meanR, meanG, meanB := sumR/opaqueCount, sumG/opaqueCount, sumB/opaqueCount

	// Find pixel farthest from mean, then pixel farthest from that pixel.
	idxA := 0
	bestD := -1
	for i := range 16 {
		if allowAlpha && pix[i][3] < 128 {
			continue
		}
		dr := int(pix[i][0]) - meanR
		dg := int(pix[i][1]) - meanG
		db := int(pix[i][2]) - meanB
		d := dr*dr + dg*dg + db*db
		if d > bestD {
			bestD = d
			idxA = i
		}
	}
	aR, aG, aB := int(pix[idxA][0]), int(pix[idxA][1]), int(pix[idxA][2])
	idxB := idxA
	bestD = -1
	for i := range 16 {
		if allowAlpha && pix[i][3] < 128 {
			continue
		}
		dr := int(pix[i][0]) - aR
		dg := int(pix[i][1]) - aG
		db := int(pix[i][2]) - aB
		d := dr*dr + dg*dg + db*db
		if d > bestD {
			bestD = d
			idxB = i
		}
	}

	c0 := rgb888To565(pix[idxA][0], pix[idxA][1], pix[idxA][2])
	c1 := rgb888To565(pix[idxB][0], pix[idxB][1], pix[idxB][2])

	// One integer 2-means step keeps multi-subset/multi-hue blocks close to PCA endpoints.
	if c0 != c1 {
		bR, bG, bB := int(pix[idxB][0]), int(pix[idxB][1]), int(pix[idxB][2])
		var sAR, sAG, sAB, nA int
		var sBR, sBG, sBB, nB int
		for i := range 16 {
			if allowAlpha && pix[i][3] < 128 {
				continue
			}
			pr, pg, pb := int(pix[i][0]), int(pix[i][1]), int(pix[i][2])
			dA := (pr-aR)*(pr-aR) + (pg-aG)*(pg-aG) + (pb-aB)*(pb-aB)
			dB := (pr-bR)*(pr-bR) + (pg-bG)*(pg-bG) + (pb-bB)*(pb-bB)
			if dA <= dB {
				sAR += pr
				sAG += pg
				sAB += pb
				nA++
			} else {
				sBR += pr
				sBG += pg
				sBB += pb
				nB++
			}
		}
		if nA > 0 && nB > 0 {
			m0 := rgb888To565(uint8(sAR/nA), uint8(sAG/nA), uint8(sAB/nA))
			m1 := rgb888To565(uint8(sBR/nB), uint8(sBG/nB), uint8(sBB/nB))
			if !hasTrans {
				if c0 < c1 {
					c0, c1 = c1, c0
				}
				if m0 < m1 {
					m0, m1 = m1, m0
				}
				idxOrig := matchBC1Indices4Color(pix, c0, c1)
				idxMean := uint32(0)
				if m0 != m1 {
					idxMean = matchBC1Indices4Color(pix, m0, m1)
				}
				if bc1BlockError(pix, m0, m1, idxMean, false) < bc1BlockError(pix, c0, c1, idxOrig, false) {
					c0, c1 = m0, m1
					idxOrig = idxMean
				}
				binary.LittleEndian.PutUint16(dst[0:2], c0)
				binary.LittleEndian.PutUint16(dst[2:4], c1)
				binary.LittleEndian.PutUint32(dst[4:8], idxOrig)
				return
			}
		}
	}

	if hasTrans {
		if c0 > c1 {
			c0, c1 = c1, c0
		}
		indices := matchBC1Indices3Color(pix, c0, c1)
		binary.LittleEndian.PutUint16(dst[0:2], c0)
		binary.LittleEndian.PutUint16(dst[2:4], c1)
		binary.LittleEndian.PutUint32(dst[4:8], indices)
		return
	}
	if c0 < c1 {
		c0, c1 = c1, c0
	}
	var indices uint32
	if c0 != c1 {
		indices = matchBC1Indices4Color(pix, c0, c1)
	}
	binary.LittleEndian.PutUint16(dst[0:2], c0)
	binary.LittleEndian.PutUint16(dst[2:4], c1)
	binary.LittleEndian.PutUint32(dst[4:8], indices)
}

func encodeBC3AlphaFast(dst []byte, pix *[16][4]uint8) {
	minA, maxA := uint8(255), uint8(0)
	for i := range 16 {
		a := pix[i][3]
		if a < minA {
			minA = a
		}
		if a > maxA {
			maxA = a
		}
	}
	if minA == maxA {
		dst[0], dst[1] = maxA, minA
		clear(dst[2:8])
		return
	}
	// 8-level uniform ramp: map alpha to k in [0..7] directly by scaling, then remap to BC3 index.
	var bc3Order = [8]uint64{1, 7, 6, 5, 4, 3, 2, 0} // 0/7 (minA=a1) .. 7/7 (maxA=a0)
	span := int(maxA - minA)
	half := span / 2
	var bits48 uint64
	for i := range 16 {
		step := ((int(pix[i][3]-minA) * 7) + half) / span
		bits48 |= bc3Order[step] << (3 * i)
	}
	dst[0] = maxA
	dst[1] = minA
	dst[2] = byte(bits48)
	dst[3] = byte(bits48 >> 8)
	dst[4] = byte(bits48 >> 16)
	dst[5] = byte(bits48 >> 24)
	dst[6] = byte(bits48 >> 32)
	dst[7] = byte(bits48 >> 40)
}

func transcodeUASTCBlockToBC1(src, dst []byte, allowAlpha, srgb bool) {
	var p uastcParsed
	if !parseUASTCBlock(src, &p) {
		c := rgb888To565(255, 0, 255)
		binary.LittleEndian.PutUint16(dst[0:2], c)
		binary.LittleEndian.PutUint16(dst[2:4], c)
		binary.LittleEndian.PutUint32(dst[4:8], 0)
		return
	}
	if p.mode == 8 {
		if allowAlpha && p.solidRGBA[3] < 128 {
			binary.LittleEndian.PutUint16(dst[0:2], 0)
			binary.LittleEndian.PutUint16(dst[2:4], 0)
			binary.LittleEndian.PutUint32(dst[4:8], 0xFFFFFFFF)
			return
		}
		c := rgb888To565(p.solidRGBA[0], p.solidRGBA[1], p.solidRGBA[2])
		binary.LittleEndian.PutUint16(dst[0:2], c)
		binary.LittleEndian.PutUint16(dst[2:4], c)
		binary.LittleEndian.PutUint32(dst[4:8], 0)
		return
	}
	// Fast direct path for single-subset blocks where RGB shares plane 0 and no punch-through alpha.
	if p.subsets == 1 && (p.planes == 1 || p.csel == 3) {
		ep := p.expandEndpoints()
		lo, hi := ep[0][0], ep[0][1]
		if !allowAlpha || (lo[3] >= 128 && hi[3] >= 128) {
			c0 := rgb888To565(lo[0], lo[1], lo[2])
			c1 := rgb888To565(hi[0], hi[1], hi[2])
			flip := false
			if c0 < c1 {
				c0, c1 = c1, c0
				flip = true
			}
			var indices uint32
			if c0 != c1 {
				indices = mapUASTCWeightsToBC1(p.w0[:], p.wbits, flip)
			}
			binary.LittleEndian.PutUint16(dst[0:2], c0)
			binary.LittleEndian.PutUint16(dst[2:4], c1)
			binary.LittleEndian.PutUint32(dst[4:8], indices)
			return
		}
	}
	var pix [16][4]uint8
	p.decodePixels(srgb, &pix)
	encodeBC1BlockFast(dst, &pix, allowAlpha)
}

func transcodeUASTCBlockToBC3(src, dst []byte, srgb bool) {
	var p uastcParsed
	if !parseUASTCBlock(src, &p) {
		dst[0], dst[1] = 255, 255
		clear(dst[2:8])
		c := rgb888To565(255, 0, 255)
		binary.LittleEndian.PutUint16(dst[8:10], c)
		binary.LittleEndian.PutUint16(dst[10:12], c)
		binary.LittleEndian.PutUint32(dst[12:16], 0)
		return
	}
	if p.mode == 8 {
		dst[0], dst[1] = p.solidRGBA[3], p.solidRGBA[3]
		clear(dst[2:8])
		c := rgb888To565(p.solidRGBA[0], p.solidRGBA[1], p.solidRGBA[2])
		binary.LittleEndian.PutUint16(dst[8:10], c)
		binary.LittleEndian.PutUint16(dst[10:12], c)
		binary.LittleEndian.PutUint32(dst[12:16], 0)
		return
	}
	if p.subsets == 1 && (p.planes == 1 || p.csel == 3) {
		ep := p.expandEndpoints()
		lo, hi := ep[0][0], ep[0][1]
		if p.comps == 3 {
			dst[0], dst[1] = 255, 255
			clear(dst[2:8])
		} else if p.planes == 2 {
			mapUASTCWeightsToBC3Alpha(dst[0:8], lo[3], hi[3], p.w1[:], p.wbits)
		} else {
			mapUASTCWeightsToBC3Alpha(dst[0:8], lo[3], hi[3], p.w0[:], p.wbits)
		}
		c0 := rgb888To565(lo[0], lo[1], lo[2])
		c1 := rgb888To565(hi[0], hi[1], hi[2])
		flip := false
		if c0 < c1 {
			c0, c1 = c1, c0
			flip = true
		}
		var indices uint32
		if c0 != c1 {
			indices = mapUASTCWeightsToBC1(p.w0[:], p.wbits, flip)
		}
		binary.LittleEndian.PutUint16(dst[8:10], c0)
		binary.LittleEndian.PutUint16(dst[10:12], c1)
		binary.LittleEndian.PutUint32(dst[12:16], indices)
		return
	}
	var pix [16][4]uint8
	p.decodePixels(srgb, &pix)
	encodeBC3AlphaFast(dst[0:8], &pix)
	encodeBC1BlockFast(dst[8:16], &pix, false)
}

// --- UASTC -> ETC2 RGB8 / ETC2 RGBA8 (Fast direct integer transcoders) ---

func encodeETC2SolidWord(r, g, b uint8) uint64 {
	r5 := uint64((int(r)*31 + 127) / 255)
	g5 := uint64((int(g)*31 + 127) / 255)
	b5 := uint64((int(b)*31 + 127) / 255)
	br, bg, bb := expand5(int(r5)), expand5(int(g5)), expand5(int(b5))
	// Differential mode (diff=1, flip=0, dRGB=0), pick best modifier in table 0 (±2, ±8).
	dy := (int(r) - br) + (int(g) - bg) + (int(b) - bb)
	// Table 0: idx0=+2, idx1=+8, idx2=-2, idx3=-8.
	var msb, lsb uint64
	switch {
	case dy >= 15:
		lsb = 0xFFFF // +8
	case dy >= 0:
		// +2 (msb=0, lsb=0)
	case dy > -15:
		msb = 0xFFFF // -2
	default:
		msb, lsb = 0xFFFF, 0xFFFF // -8
	}
	return (r5 << 59) | (g5 << 51) | (b5 << 43) | (1 << 33) | (msb << 16) | lsb
}

// encodeETC2PlanarFast computes an ETC2 Planar block using pure integer math (no float64).
func encodeETC2PlanarFast(pix *[16][4]uint8) (uint64, int) {
	// For x, y in {0,1,2,3}: 2x-3 in {-3,-1,1,3}, sum((2x-3)^2) = 80 across 16 pixels.
	// slopeX = sum((2x-3)*v) / 40, o = sum/16 - 3*(sumX+sumY)/80.
	// Use fixed-point denominator 80:
	//   o80 = 5*sum - 3*sumX - 3*sumY
	//   h80 = o80 + 8*sumX
	//   v80 = o80 + 8*sumY
	fit := func(ch int) (o, h, v int) {
		var sum, sumX, sumY int
		for y := range 4 {
			wy := 2*y - 3
			row := y * 4
			p0 := int(pix[row+0][ch])
			p1 := int(pix[row+1][ch])
			p2 := int(pix[row+2][ch])
			p3 := int(pix[row+3][ch])
			rowSum := p0 + p1 + p2 + p3
			sum += rowSum
			sumX += -3*p0 - p1 + p2 + 3*p3
			sumY += wy * rowSum
		}
		o80 := 5*sum - 3*sumX - 3*sumY
		h80 := o80 + 8*sumX
		v80 := o80 + 8*sumY
		return o80, h80, v80
	}
	q6 := func(v80 int) uint64 {
		if v80 <= 0 {
			return 0
		}
		q := (v80*63 + 10200) / 20400 // 80 * 255 = 20400
		if q > 63 {
			return 63
		}
		return uint64(q)
	}
	q7 := func(v80 int) uint64 {
		if v80 <= 0 {
			return 0
		}
		q := (v80*127 + 10200) / 20400
		if q > 127 {
			return 127
		}
		return uint64(q)
	}

	ro80, rh80, rv80 := fit(0)
	go80, gh80, gv80 := fit(1)
	bo80, bh80, bv80 := fit(2)

	ro6, rh6, rv6 := q6(ro80), q6(rh80), q6(rv80)
	go7, gh7, gv7 := q7(go80), q7(gh80), q7(gv80)
	bo6, bh6, bv6 := q6(bo80), q6(bh80), q6(bv80)

	var w uint64
	w |= (ro6 & 0x3F) << 57
	w |= ((go7 >> 6) & 1) << 56
	w |= (go7 & 0x3F) << 49
	w |= ((bo6 >> 5) & 1) << 48
	w |= ((bo6 >> 3) & 3) << 43
	w |= (bo6 & 7) << 39
	w |= ((rh6 >> 1) & 0x1F) << 34
	w |= 1 << 33
	w |= (rh6 & 1) << 32
	w |= (gh7 & 0x7F) << 25
	w |= (bh6 & 0x3F) << 19
	w |= (rv6 & 0x3F) << 13
	w |= (gv7 & 0x7F) << 6
	w |= bv6 & 0x3F

	if (w>>58)&1 == 1 {
		w |= 1 << 63
	}
	if (w>>50)&1 == 1 {
		w |= 1 << 55
	}
	bo43 := (bo6 >> 3) & 3
	bo21 := (bo6 >> 1) & 3
	if bo43+bo21 >= 4 {
		w |= 7 << 45
	} else {
		w |= 1 << 42
	}

	ro, rh, rv := expand6(ro6), expand6(rh6), expand6(rv6)
	go_, gh, gv := expand7(go7), expand7(gh7), expand7(gv7)
	bo, bh, bv := expand6(bo6), expand6(bh6), expand6(bv6)

	drx, dry := rh-ro, rv-ro
	dgx, dgy := gh-go_, gv-go_
	dbx, dby := bh-bo, bv-bo

	totalErr := 0
	for y := range 4 {
		yr := y*dry + 4*ro + 2
		yg := y*dgy + 4*go_ + 2
		yb := y*dby + 4*bo + 2
		row := y * 4
		for x := range 4 {
			r := int(clampByte((x*drx + yr) >> 2))
			g := int(clampByte((x*dgx + yg) >> 2))
			b := int(clampByte((x*dbx + yb) >> 2))
			p := pix[row+x]
			er := int(p[0]) - r
			eg := int(p[1]) - g
			eb := int(p[2]) - b
			totalErr += er*er + eg*eg + eb*eb
		}
	}
	return w, totalErr
}

// encodeETC1Fast picks the better flip split (vertical vs horizontal) from 2x2
// quadrant sums, selects differential or individual mode, and matches each subblock
// using direct luma-span codeword estimation.
func encodeETC1Fast(pix *[16][4]uint8) (uint64, int) {
	// Sum the four 2x2 quadrants.
	var q [4][3]int
	for y := range 4 {
		qy := (y >> 1) << 1
		row := y * 4
		for x := range 4 {
			qi := qy | (x >> 1)
			p := pix[row+x]
			q[qi][0] += int(p[0])
			q[qi][1] += int(p[1])
			q[qi][2] += int(p[2])
		}
	}
	// Flip=0 (left vs right) vs Flip=1 (top vs bottom): pick split with greater subblock contrast.
	lr0 := [3]int{q[0][0] + q[2][0], q[0][1] + q[2][1], q[0][2] + q[2][2]}
	lr1 := [3]int{q[1][0] + q[3][0], q[1][1] + q[3][1], q[1][2] + q[3][2]}
	tb0 := [3]int{q[0][0] + q[1][0], q[0][1] + q[1][1], q[0][2] + q[1][2]}
	tb1 := [3]int{q[2][0] + q[3][0], q[2][1] + q[3][1], q[2][2] + q[3][2]}

	dLR := (lr0[0]-lr1[0])*(lr0[0]-lr1[0]) + (lr0[1]-lr1[1])*(lr0[1]-lr1[1]) + (lr0[2]-lr1[2])*(lr0[2]-lr1[2])
	dTB := (tb0[0]-tb1[0])*(tb0[0]-tb1[0]) + (tb0[1]-tb1[1])*(tb0[1]-tb1[1]) + (tb0[2]-tb1[2])*(tb0[2]-tb1[2])

	flip := 0
	s1, s2 := lr0, lr1
	if dTB > dLR {
		flip = 1
		s1, s2 = tb0, tb1
	}

	// Quantize subblock averages to 5-bit; use Differential if deltas fit in [-4, 3], else Individual (4-bit).
	r1 := (s1[0]*31 + 1020) / 2040
	g1 := (s1[1]*31 + 1020) / 2040
	b1 := (s1[2]*31 + 1020) / 2040
	r2 := (s2[0]*31 + 1020) / 2040
	g2 := (s2[1]*31 + 1020) / 2040
	b2 := (s2[2]*31 + 1020) / 2040
	dr, dg, db := r2-r1, g2-g1, b2-b1

	var header uint64
	var base1, base2 [3]int
	if dr >= -4 && dr <= 3 && dg >= -4 && dg <= 3 && db >= -4 && db <= 3 {
		base1 = [3]int{expand5(r1), expand5(g1), expand5(b1)}
		base2 = [3]int{expand5(r2), expand5(g2), expand5(b2)}
		header = (uint64(r1) << 59) | (uint64(dr&7) << 56) |
			(uint64(g1) << 51) | (uint64(dg&7) << 48) |
			(uint64(b1) << 43) | (uint64(db&7) << 40) |
			(1 << 33) | (uint64(flip) << 32)
	} else {
		r14, g14, b14 := (s1[0]*15+1020)/2040, (s1[1]*15+1020)/2040, (s1[2]*15+1020)/2040
		r24, g24, b24 := (s2[0]*15+1020)/2040, (s2[1]*15+1020)/2040, (s2[2]*15+1020)/2040
		base1 = [3]int{(r14 << 4) | r14, (g14 << 4) | g14, (b14 << 4) | b14}
		base2 = [3]int{(r24 << 4) | r24, (g24 << 4) | g24, (b24 << 4) | b24}
		header = (uint64(r14) << 60) | (uint64(r24) << 56) |
			(uint64(g14) << 52) | (uint64(g24) << 48) |
			(uint64(b14) << 44) | (uint64(b24) << 40) |
			(uint64(flip) << 32)
	}

	fitSub := func(sub int, base [3]int) (bestCW int, msb, lsb uint32, bestErr int) {
		var coords [8][2]uint8
		if flip == 0 {
			x0 := uint8(sub * 2)
			coords = [8][2]uint8{
				{x0, 0}, {x0, 1}, {x0, 2}, {x0, 3},
				{x0 + 1, 0}, {x0 + 1, 1}, {x0 + 1, 2}, {x0 + 1, 3},
			}
		} else {
			y0 := uint8(sub * 2)
			coords = [8][2]uint8{
				{0, y0}, {0, y0 + 1}, {1, y0}, {1, y0 + 1},
				{2, y0}, {2, y0 + 1}, {3, y0}, {3, y0 + 1},
			}
		}

		// Estimate luma deltas and pick best 2 candidate codewords from max |dy|.
		var dy [8]int
		maxAbs := 0
		for i, pt := range coords {
			p := pix[int(pt[1])*4+int(pt[0])]
			v := (int(p[0]) - base[0]) + (int(p[1]) - base[1]) + (int(p[2]) - base[2])
			dy[i] = v
			av := v
			if av < 0 {
				av = -av
			}
			if av > maxAbs {
				maxAbs = av
			}
		}
		est := maxAbs / 3
		cwEst := 0
		switch {
		case est <= 12:
			cwEst = 0
		case est <= 23:
			cwEst = 1
		case est <= 35:
			cwEst = 2
		case est <= 51:
			cwEst = 3
		case est <= 70:
			cwEst = 4
		case est <= 93:
			cwEst = 5
		case est <= 140:
			cwEst = 6
		default:
			cwEst = 7
		}

		bestErr = math.MaxInt
		loCW := max(0, cwEst-1)
		hiCW := min(7, cwEst+1)
		for cw := loCW; cw <= hiCW; cw++ {
			mods := etcModifierTable[cw]
			mid := (mods[0] + mods[1]) * 3 / 2 // threshold between small and large in 3x luma space
			var curMSB, curLSB uint32
			curErr := 0
			for i, pt := range coords {
				v := dy[i]
				var idx int
				if v >= 0 {
					if v > mid {
						idx = 1 // +large
					} else {
						idx = 0 // +small
					}
				} else {
					if -v > mid {
						idx = 3 // -large
					} else {
						idx = 2 // -small
					}
				}
				m := mods[idx]
				p := pix[int(pt[1])*4+int(pt[0])]
				er := int(p[0]) - int(clampByte(base[0]+m))
				eg := int(p[1]) - int(clampByte(base[1]+m))
				eb := int(p[2]) - int(clampByte(base[2]+m))
				curErr += er*er + eg*eg + eb*eb
				bit := uint(pt[0]*4 + pt[1])
				if idx&1 != 0 {
					curLSB |= 1 << bit
				}
				if idx&2 != 0 {
					curMSB |= 1 << bit
				}
			}
			if curErr < bestErr {
				bestErr = curErr
				bestCW = cw
				msb = curMSB
				lsb = curLSB
			}
		}
		return bestCW, msb, lsb, bestErr
	}

	cw1, msb1, lsb1, err1 := fitSub(0, base1)
	cw2, msb2, lsb2, err2 := fitSub(1, base2)
	word := header |
		(uint64(cw1) << 37) |
		(uint64(cw2) << 34) |
		(uint64(msb1|msb2) << 16) |
		uint64(lsb1|lsb2)
	return word, err1 + err2
}

func encodeETC2BlockFast(pix *[16][4]uint8) uint64 {
	// Evaluate pure-integer Planar and fast ETC1 and pick the lower-error block.
	// Only fall back to full T/H mode search on extreme high-contrast blocks (e.g. checkerboards).
	bestW, bestErr := encodeETC2PlanarFast(pix)
	if bestErr <= 64 {
		return bestW
	}
	if wE, errE := encodeETC1Fast(pix); errE < bestErr {
		bestW, bestErr = wE, errE
	}
	if bestErr > 8192 {
		if wTH, errTH := encodeETC2TH(pix); errTH < bestErr {
			bestW = wTH
		}
	}
	return bestW
}

// encodeEACAlphaFast encodes 16 alpha values to an 8-byte EAC block using the
// precomputed span LUT and O(1) sorted-palette lookup.
func encodeEACAlphaFast(dst []byte, pix *[16][4]uint8) {
	minA, maxA := 255, 0
	for i := range 16 {
		a := int(pix[i][3])
		if a < minA {
			minA = a
		}
		if a > maxA {
			maxA = a
		}
	}
	if minA == maxA {
		clear(dst[:8])
		dst[0] = uint8(minA)
		return
	}

	entry := eacSpanLUT[maxA-minA]
	tbl := int(entry[0])
	mul := int(entry[1])
	mods := eacModifierTable[tbl]
	base := ((minA - mods[3]*mul) + (maxA - mods[7]*mul)) / 2
	if base < 0 {
		base = 0
	} else if base > 255 {
		base = 255
	}

	// Sorted order of EAC indices: 3 (-max), 2, 1, 0 (-min), 4 (+min), 5, 6, 7 (+max).
	var sortedIdx = [8]uint64{3, 2, 1, 0, 4, 5, 6, 7}
	var pal [8]int
	for k := range 8 {
		pal[k] = int(clampByte(base + mods[sortedIdx[k]]*mul))
	}
	// Midpoints between consecutive sorted palette entries for 3-step binary search.
	m01 := (pal[0] + pal[1]) >> 1
	m12 := (pal[1] + pal[2]) >> 1
	m23 := (pal[2] + pal[3]) >> 1
	m34 := (pal[3] + pal[4]) >> 1
	m45 := (pal[4] + pal[5]) >> 1
	m56 := (pal[5] + pal[6]) >> 1
	m67 := (pal[6] + pal[7]) >> 1

	var bits48 uint64
	for x := range 4 {
		for y := range 4 {
			a := int(pix[y*4+x][3])
			var s int
			if a <= m34 {
				if a <= m12 {
					if a <= m01 {
						s = 0
					} else {
						s = 1
					}
				} else if a <= m23 {
					s = 2
				} else {
					s = 3
				}
			} else {
				if a <= m56 {
					if a <= m45 {
						s = 4
					} else {
						s = 5
					}
				} else if a <= m67 {
					s = 6
				} else {
					s = 7
				}
			}
			pi := x*4 + y
			bits48 |= sortedIdx[s] << uint(45-3*pi)
		}
	}

	dst[0] = uint8(base)
	dst[1] = uint8((mul << 4) | tbl)
	dst[2] = uint8(bits48 >> 40)
	dst[3] = uint8(bits48 >> 32)
	dst[4] = uint8(bits48 >> 24)
	dst[5] = uint8(bits48 >> 16)
	dst[6] = uint8(bits48 >> 8)
	dst[7] = uint8(bits48)
}

func transcodeUASTCBlockToETC2RGB(src, dst []byte, srgb bool) {
	var p uastcParsed
	if !parseUASTCBlockReady(src, &p) {
		binary.BigEndian.PutUint64(dst[0:8], encodeETC2SolidWord(255, 0, 255))
		return
	}
	if p.mode == 8 {
		binary.BigEndian.PutUint64(dst[0:8], encodeETC2SolidWord(p.solidRGBA[0], p.solidRGBA[1], p.solidRGBA[2]))
		return
	}
	var pix [16][4]uint8
	p.decodePixels(srgb, &pix)
	binary.BigEndian.PutUint64(dst[0:8], encodeETC2BlockFast(&pix))
}

func transcodeUASTCBlockToETC2RGBA(src, dst []byte, srgb bool) {
	var p uastcParsed
	if !parseUASTCBlockReady(src, &p) {
		clear(dst[0:8])
		dst[0] = 255
		binary.BigEndian.PutUint64(dst[8:16], encodeETC2SolidWord(255, 0, 255))
		return
	}
	if p.mode == 8 {
		clear(dst[0:8])
		dst[0] = p.solidRGBA[3]
		binary.BigEndian.PutUint64(dst[8:16], encodeETC2SolidWord(p.solidRGBA[0], p.solidRGBA[1], p.solidRGBA[2]))
		return
	}
	var pix [16][4]uint8
	p.decodePixels(srgb, &pix)
	if p.comps == 3 {
		clear(dst[0:8])
		dst[0] = 255
	} else {
		encodeEACAlphaFast(dst[0:8], &pix)
	}
	binary.BigEndian.PutUint64(dst[8:16], encodeETC2BlockFast(&pix))
}

// transcodeUASTCBlocksRange transcodes blocks [startBlock, endBlock) of a UASTC level
// directly into dst (allocated for the full level in target format).
func transcodeUASTCBlocksRange(src, dst []byte, target Format, startBlock, endBlock int, srgb, hasAlpha bool) {
	ensureUASTCTables()
	switch target {
	case FormatASTC4x4:
		for blk := startBlock; blk < endBlock; blk++ {
			off := blk * 16
			transcodeUASTCBlockToASTCReady(src[off:off+16], dst[off:off+16])
		}
	case FormatBC7:
		for blk := startBlock; blk < endBlock; blk++ {
			off := blk * 16
			transcodeUASTCBlockToBC7Ready(src[off:off+16], dst[off:off+16])
		}
	case FormatBC1:
		for blk := startBlock; blk < endBlock; blk++ {
			transcodeUASTCBlockToBC1(src[blk*16:blk*16+16], dst[blk*8:blk*8+8], hasAlpha, srgb)
		}
	case FormatBC3:
		for blk := startBlock; blk < endBlock; blk++ {
			off := blk * 16
			transcodeUASTCBlockToBC3(src[off:off+16], dst[off:off+16], srgb)
		}
	case FormatETC2:
		for blk := startBlock; blk < endBlock; blk++ {
			transcodeUASTCBlockToETC2RGB(src[blk*16:blk*16+16], dst[blk*8:blk*8+8], srgb)
		}
	case FormatETC2RGBA:
		for blk := startBlock; blk < endBlock; blk++ {
			off := blk * 16
			transcodeUASTCBlockToETC2RGBA(src[off:off+16], dst[off:off+16], srgb)
		}
	}
}

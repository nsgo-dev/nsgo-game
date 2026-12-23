package render3d

import "encoding/binary"

// Pure-Go BC6H decoder, following the BC6H format specification as Microsoft documents it (Direct3D 11 "BC6H Format": mode table, endpoint transform, unquantization and finish_unquantize). DDS keeps it here rather than in pkg/ktx2 because NSGo has no BC6H GPU format (https://github.com/nsgo-dev/nsgo/issues/5636), so BC6H only ever decodes to RGBA16F on the CPU.

// bc6hField names the header fields of a BC6H block: the red, green and blue components of endpoints w, x, y and z (index endpoint*3 + channel), then the 5-bit partition d.
const (
	bc6hRW = iota
	bc6hGW
	bc6hBW
	bc6hRX
	bc6hGX
	bc6hBX
	bc6hRY
	bc6hGY
	bc6hBY
	bc6hRZ
	bc6hGZ
	bc6hBZ
	bc6hD
)

// bc6hSeg stores n consecutive header bits into field f starting at bit lo, least significant bit first, or most significant bit first when rev is set (the high endpoint bits of modes 13 and 14).
type bc6hSeg struct {
	f, lo, n uint8
	rev      bool
}

func bc6hBits(f, lo, n uint8) bc6hSeg { return bc6hSeg{f: f, lo: lo, n: n} }

// bc6hModeInfo describes one of the 14 BC6H modes: its mode-bit count, header layout after the mode bits, region count, endpoint precision, per-channel delta precision of the other endpoints, and whether those endpoints are stored as deltas from endpoint w.
type bc6hModeInfo struct {
	modeBits    int
	segs        []bc6hSeg
	regions     int
	epb         uint8
	delta       [3]uint8
	transformed bool
}

var bc6hModes = [14]bc6hModeInfo{
	{ // mode 1 (00): 10.5.5.5
		modeBits: 2, regions: 2, epb: 10, delta: [3]uint8{5, 5, 5}, transformed: true,
		segs: []bc6hSeg{bc6hBits(bc6hGY, 4, 1), bc6hBits(bc6hBY, 4, 1), bc6hBits(bc6hBZ, 4, 1), bc6hBits(bc6hRW, 0, 10), bc6hBits(bc6hGW, 0, 10), bc6hBits(bc6hBW, 0, 10), bc6hBits(bc6hRX, 0, 5), bc6hBits(bc6hGZ, 4, 1), bc6hBits(bc6hGY, 0, 4), bc6hBits(bc6hGX, 0, 5), bc6hBits(bc6hBZ, 0, 1), bc6hBits(bc6hGZ, 0, 4), bc6hBits(bc6hBX, 0, 5), bc6hBits(bc6hBZ, 1, 1), bc6hBits(bc6hBY, 0, 4), bc6hBits(bc6hRY, 0, 5), bc6hBits(bc6hBZ, 2, 1), bc6hBits(bc6hRZ, 0, 5), bc6hBits(bc6hBZ, 3, 1), bc6hBits(bc6hD, 0, 5)},
	},
	{ // mode 2 (01): 7.6.6.6
		modeBits: 2, regions: 2, epb: 7, delta: [3]uint8{6, 6, 6}, transformed: true,
		segs: []bc6hSeg{bc6hBits(bc6hGY, 5, 1), bc6hBits(bc6hGZ, 4, 1), bc6hBits(bc6hGZ, 5, 1), bc6hBits(bc6hRW, 0, 7), bc6hBits(bc6hBZ, 0, 1), bc6hBits(bc6hBZ, 1, 1), bc6hBits(bc6hBY, 4, 1), bc6hBits(bc6hGW, 0, 7), bc6hBits(bc6hBY, 5, 1), bc6hBits(bc6hBZ, 2, 1), bc6hBits(bc6hGY, 4, 1), bc6hBits(bc6hBW, 0, 7), bc6hBits(bc6hBZ, 3, 1), bc6hBits(bc6hBZ, 5, 1), bc6hBits(bc6hBZ, 4, 1), bc6hBits(bc6hRX, 0, 6), bc6hBits(bc6hGY, 0, 4), bc6hBits(bc6hGX, 0, 6), bc6hBits(bc6hGZ, 0, 4), bc6hBits(bc6hBX, 0, 6), bc6hBits(bc6hBY, 0, 4), bc6hBits(bc6hRY, 0, 6), bc6hBits(bc6hRZ, 0, 6), bc6hBits(bc6hD, 0, 5)},
	},
	{ // mode 3 (00010): 11.5.4.4
		modeBits: 5, regions: 2, epb: 11, delta: [3]uint8{5, 4, 4}, transformed: true,
		segs: []bc6hSeg{bc6hBits(bc6hRW, 0, 10), bc6hBits(bc6hGW, 0, 10), bc6hBits(bc6hBW, 0, 10), bc6hBits(bc6hRX, 0, 5), bc6hBits(bc6hRW, 10, 1), bc6hBits(bc6hGY, 0, 4), bc6hBits(bc6hGX, 0, 4), bc6hBits(bc6hGW, 10, 1), bc6hBits(bc6hBZ, 0, 1), bc6hBits(bc6hGZ, 0, 4), bc6hBits(bc6hBX, 0, 4), bc6hBits(bc6hBW, 10, 1), bc6hBits(bc6hBZ, 1, 1), bc6hBits(bc6hBY, 0, 4), bc6hBits(bc6hRY, 0, 5), bc6hBits(bc6hBZ, 2, 1), bc6hBits(bc6hRZ, 0, 5), bc6hBits(bc6hBZ, 3, 1), bc6hBits(bc6hD, 0, 5)},
	},
	{ // mode 4 (00110): 11.4.5.4
		modeBits: 5, regions: 2, epb: 11, delta: [3]uint8{4, 5, 4}, transformed: true,
		segs: []bc6hSeg{bc6hBits(bc6hRW, 0, 10), bc6hBits(bc6hGW, 0, 10), bc6hBits(bc6hBW, 0, 10), bc6hBits(bc6hRX, 0, 4), bc6hBits(bc6hRW, 10, 1), bc6hBits(bc6hGZ, 4, 1), bc6hBits(bc6hGY, 0, 4), bc6hBits(bc6hGX, 0, 5), bc6hBits(bc6hGW, 10, 1), bc6hBits(bc6hGZ, 0, 4), bc6hBits(bc6hBX, 0, 4), bc6hBits(bc6hBW, 10, 1), bc6hBits(bc6hBZ, 1, 1), bc6hBits(bc6hBY, 0, 4), bc6hBits(bc6hRY, 0, 4), bc6hBits(bc6hBZ, 0, 1), bc6hBits(bc6hBZ, 2, 1), bc6hBits(bc6hRZ, 0, 4), bc6hBits(bc6hGY, 4, 1), bc6hBits(bc6hBZ, 3, 1), bc6hBits(bc6hD, 0, 5)},
	},
	{ // mode 5 (01010): 11.4.4.5
		modeBits: 5, regions: 2, epb: 11, delta: [3]uint8{4, 4, 5}, transformed: true,
		segs: []bc6hSeg{bc6hBits(bc6hRW, 0, 10), bc6hBits(bc6hGW, 0, 10), bc6hBits(bc6hBW, 0, 10), bc6hBits(bc6hRX, 0, 4), bc6hBits(bc6hRW, 10, 1), bc6hBits(bc6hBY, 4, 1), bc6hBits(bc6hGY, 0, 4), bc6hBits(bc6hGX, 0, 4), bc6hBits(bc6hGW, 10, 1), bc6hBits(bc6hBZ, 0, 1), bc6hBits(bc6hGZ, 0, 4), bc6hBits(bc6hBX, 0, 5), bc6hBits(bc6hBW, 10, 1), bc6hBits(bc6hBY, 0, 4), bc6hBits(bc6hRY, 0, 4), bc6hBits(bc6hBZ, 1, 1), bc6hBits(bc6hBZ, 2, 1), bc6hBits(bc6hRZ, 0, 4), bc6hBits(bc6hBZ, 4, 1), bc6hBits(bc6hBZ, 3, 1), bc6hBits(bc6hD, 0, 5)},
	},
	{ // mode 6 (01110): 9.5.5.5
		modeBits: 5, regions: 2, epb: 9, delta: [3]uint8{5, 5, 5}, transformed: true,
		segs: []bc6hSeg{bc6hBits(bc6hRW, 0, 9), bc6hBits(bc6hBY, 4, 1), bc6hBits(bc6hGW, 0, 9), bc6hBits(bc6hGY, 4, 1), bc6hBits(bc6hBW, 0, 9), bc6hBits(bc6hBZ, 4, 1), bc6hBits(bc6hRX, 0, 5), bc6hBits(bc6hGZ, 4, 1), bc6hBits(bc6hGY, 0, 4), bc6hBits(bc6hGX, 0, 5), bc6hBits(bc6hBZ, 0, 1), bc6hBits(bc6hGZ, 0, 4), bc6hBits(bc6hBX, 0, 5), bc6hBits(bc6hBZ, 1, 1), bc6hBits(bc6hBY, 0, 4), bc6hBits(bc6hRY, 0, 5), bc6hBits(bc6hBZ, 2, 1), bc6hBits(bc6hRZ, 0, 5), bc6hBits(bc6hBZ, 3, 1), bc6hBits(bc6hD, 0, 5)},
	},
	{ // mode 7 (10010): 8.6.5.5
		modeBits: 5, regions: 2, epb: 8, delta: [3]uint8{6, 5, 5}, transformed: true,
		segs: []bc6hSeg{bc6hBits(bc6hRW, 0, 8), bc6hBits(bc6hGZ, 4, 1), bc6hBits(bc6hBY, 4, 1), bc6hBits(bc6hGW, 0, 8), bc6hBits(bc6hBZ, 2, 1), bc6hBits(bc6hGY, 4, 1), bc6hBits(bc6hBW, 0, 8), bc6hBits(bc6hBZ, 3, 1), bc6hBits(bc6hBZ, 4, 1), bc6hBits(bc6hRX, 0, 6), bc6hBits(bc6hGY, 0, 4), bc6hBits(bc6hGX, 0, 5), bc6hBits(bc6hBZ, 0, 1), bc6hBits(bc6hGZ, 0, 4), bc6hBits(bc6hBX, 0, 5), bc6hBits(bc6hBZ, 1, 1), bc6hBits(bc6hBY, 0, 4), bc6hBits(bc6hRY, 0, 6), bc6hBits(bc6hRZ, 0, 6), bc6hBits(bc6hD, 0, 5)},
	},
	{ // mode 8 (10110): 8.5.6.5
		modeBits: 5, regions: 2, epb: 8, delta: [3]uint8{5, 6, 5}, transformed: true,
		segs: []bc6hSeg{bc6hBits(bc6hRW, 0, 8), bc6hBits(bc6hBZ, 0, 1), bc6hBits(bc6hBY, 4, 1), bc6hBits(bc6hGW, 0, 8), bc6hBits(bc6hGY, 5, 1), bc6hBits(bc6hGY, 4, 1), bc6hBits(bc6hBW, 0, 8), bc6hBits(bc6hGZ, 5, 1), bc6hBits(bc6hBZ, 4, 1), bc6hBits(bc6hRX, 0, 5), bc6hBits(bc6hGZ, 4, 1), bc6hBits(bc6hGY, 0, 4), bc6hBits(bc6hGX, 0, 6), bc6hBits(bc6hGZ, 0, 4), bc6hBits(bc6hBX, 0, 5), bc6hBits(bc6hBZ, 1, 1), bc6hBits(bc6hBY, 0, 4), bc6hBits(bc6hRY, 0, 5), bc6hBits(bc6hBZ, 2, 1), bc6hBits(bc6hRZ, 0, 5), bc6hBits(bc6hBZ, 3, 1), bc6hBits(bc6hD, 0, 5)},
	},
	{ // mode 9 (11010): 8.5.5.6
		modeBits: 5, regions: 2, epb: 8, delta: [3]uint8{5, 5, 6}, transformed: true,
		segs: []bc6hSeg{bc6hBits(bc6hRW, 0, 8), bc6hBits(bc6hBZ, 1, 1), bc6hBits(bc6hBY, 4, 1), bc6hBits(bc6hGW, 0, 8), bc6hBits(bc6hBY, 5, 1), bc6hBits(bc6hGY, 4, 1), bc6hBits(bc6hBW, 0, 8), bc6hBits(bc6hBZ, 5, 1), bc6hBits(bc6hBZ, 4, 1), bc6hBits(bc6hRX, 0, 5), bc6hBits(bc6hGZ, 4, 1), bc6hBits(bc6hGY, 0, 4), bc6hBits(bc6hGX, 0, 5), bc6hBits(bc6hBZ, 0, 1), bc6hBits(bc6hGZ, 0, 4), bc6hBits(bc6hBX, 0, 6), bc6hBits(bc6hBY, 0, 4), bc6hBits(bc6hRY, 0, 5), bc6hBits(bc6hBZ, 2, 1), bc6hBits(bc6hRZ, 0, 5), bc6hBits(bc6hBZ, 3, 1), bc6hBits(bc6hD, 0, 5)},
	},
	{ // mode 10 (11110): 6.6.6.6, endpoints stored directly
		modeBits: 5, regions: 2, epb: 6, delta: [3]uint8{6, 6, 6},
		segs: []bc6hSeg{bc6hBits(bc6hRW, 0, 6), bc6hBits(bc6hGZ, 4, 1), bc6hBits(bc6hBZ, 0, 1), bc6hBits(bc6hBZ, 1, 1), bc6hBits(bc6hBY, 4, 1), bc6hBits(bc6hGW, 0, 6), bc6hBits(bc6hGY, 5, 1), bc6hBits(bc6hBY, 5, 1), bc6hBits(bc6hBZ, 2, 1), bc6hBits(bc6hGY, 4, 1), bc6hBits(bc6hBW, 0, 6), bc6hBits(bc6hGZ, 5, 1), bc6hBits(bc6hBZ, 3, 1), bc6hBits(bc6hBZ, 5, 1), bc6hBits(bc6hBZ, 4, 1), bc6hBits(bc6hRX, 0, 6), bc6hBits(bc6hGY, 0, 4), bc6hBits(bc6hGX, 0, 6), bc6hBits(bc6hGZ, 0, 4), bc6hBits(bc6hBX, 0, 6), bc6hBits(bc6hBY, 0, 4), bc6hBits(bc6hRY, 0, 6), bc6hBits(bc6hRZ, 0, 6), bc6hBits(bc6hD, 0, 5)},
	},
	{ // mode 11 (00011): 10.10, endpoints stored directly
		modeBits: 5, regions: 1, epb: 10, delta: [3]uint8{10, 10, 10},
		segs: []bc6hSeg{bc6hBits(bc6hRW, 0, 10), bc6hBits(bc6hGW, 0, 10), bc6hBits(bc6hBW, 0, 10), bc6hBits(bc6hRX, 0, 10), bc6hBits(bc6hGX, 0, 10), bc6hBits(bc6hBX, 0, 10)},
	},
	{ // mode 12 (00111): 11.9
		modeBits: 5, regions: 1, epb: 11, delta: [3]uint8{9, 9, 9}, transformed: true,
		segs: []bc6hSeg{bc6hBits(bc6hRW, 0, 10), bc6hBits(bc6hGW, 0, 10), bc6hBits(bc6hBW, 0, 10), bc6hBits(bc6hRX, 0, 9), bc6hBits(bc6hRW, 10, 1), bc6hBits(bc6hGX, 0, 9), bc6hBits(bc6hGW, 10, 1), bc6hBits(bc6hBX, 0, 9), bc6hBits(bc6hBW, 10, 1)},
	},
	{ // mode 13 (01011): 12.8, endpoint bits 11 and 10 stored high bit first
		modeBits: 5, regions: 1, epb: 12, delta: [3]uint8{8, 8, 8}, transformed: true,
		segs: []bc6hSeg{bc6hBits(bc6hRW, 0, 10), bc6hBits(bc6hGW, 0, 10), bc6hBits(bc6hBW, 0, 10), bc6hBits(bc6hRX, 0, 8), {f: bc6hRW, lo: 10, n: 2, rev: true}, bc6hBits(bc6hGX, 0, 8), {f: bc6hGW, lo: 10, n: 2, rev: true}, bc6hBits(bc6hBX, 0, 8), {f: bc6hBW, lo: 10, n: 2, rev: true}},
	},
	{ // mode 14 (01111): 16.4, endpoint bits 15 to 10 stored high bit first
		modeBits: 5, regions: 1, epb: 16, delta: [3]uint8{4, 4, 4}, transformed: true,
		segs: []bc6hSeg{bc6hBits(bc6hRW, 0, 10), bc6hBits(bc6hGW, 0, 10), bc6hBits(bc6hBW, 0, 10), bc6hBits(bc6hRX, 0, 4), {f: bc6hRW, lo: 10, n: 6, rev: true}, bc6hBits(bc6hGX, 0, 4), {f: bc6hGW, lo: 10, n: 6, rev: true}, bc6hBits(bc6hBX, 0, 4), {f: bc6hBW, lo: 10, n: 6, rev: true}},
	},
}

// bc6hModeIndex maps the low 5 bits of a block whose low 2 bits are 10 or 11 to its index in bc6hModes, or -1 for the reserved codes 10011, 10111, 11011 and 11111.
var bc6hModeIndex = [32]int8{
	0x02: 2, 0x06: 3, 0x0A: 4, 0x0E: 5, 0x12: 6, 0x16: 7, 0x1A: 8, 0x1E: 9,
	0x03: 10, 0x07: 11, 0x0B: 12, 0x0F: 13,
	0x13: -1, 0x17: -1, 0x1B: -1, 0x1F: -1,
}

// bc6hPartition2 holds the 32 two-region BC6H partitions, the first 32 two-subset BC7 partitions, as masks whose bit i is the region of texel i.
var bc6hPartition2 = [32]uint16{
	0xCCCC, 0x8888, 0xEEEE, 0xECC8, 0xC880, 0xFEEC, 0xFEC8, 0xEC80,
	0xC800, 0xFFEC, 0xFE80, 0xE800, 0xFFE8, 0xFF00, 0xFFF0, 0xF000,
	0xF710, 0x008E, 0x7100, 0x08CE, 0x008C, 0x7310, 0x3100, 0x8CCE,
	0x088C, 0x3110, 0x6666, 0x366C, 0x17E8, 0x0FF0, 0x718E, 0x399C,
}

// bc6hAnchor2 is the anchor texel of the second region of each two-region partition.
var bc6hAnchor2 = [32]uint8{
	15, 15, 15, 15, 15, 15, 15, 15, 15, 15, 15, 15, 15, 15, 15, 15,
	15, 2, 8, 2, 2, 8, 8, 15, 2, 8, 2, 2, 8, 8, 2, 2,
}

var bc6hWeights3 = [8]int32{0, 9, 18, 27, 37, 46, 55, 64}
var bc6hWeights4 = [16]int32{0, 4, 9, 13, 17, 21, 26, 30, 34, 38, 43, 47, 51, 55, 60, 64}

func bc6hSignExtend(v int32, bits uint8) int32 {
	shift := 32 - uint(bits)
	return v << shift >> shift
}

func bc6hUnquantize(comp int32, epb uint8, signed bool) int32 {
	if !signed {
		switch {
		case epb >= 15, comp == 0:
			return comp
		case comp == 1<<epb-1:
			return 0xFFFF
		default:
			return (comp<<16 + 0x8000) >> epb
		}
	}
	if epb >= 16 {
		return comp
	}
	neg := comp < 0
	if neg {
		comp = -comp
	}
	var unq int32
	switch {
	case comp == 0:
	case comp >= 1<<(epb-1)-1:
		unq = 0x7FFF
	default:
		unq = (comp<<15 + 0x4000) >> (epb - 1)
	}
	if neg {
		unq = -unq
	}
	return unq
}

// bc6hFinish scales an interpolated value to the half-float bit pattern it stands for (finish_unquantize). A negative value whose magnitude scales to zero becomes +0, not -0, as the specification negates the scaled integer before converting it.
func bc6hFinish(v int32, signed bool) uint16 {
	if !signed {
		return uint16(v * 31 >> 6)
	}
	if v < 0 {
		if m := uint16(-v * 31 >> 5); m != 0 {
			return 0x8000 | m
		}
		return 0
	}
	return uint16(v * 31 >> 5)
}

// decodeBC6HBlock decodes one 16-byte BC6H block, unsigned (UF16) or signed (SF16), into the half-float R, G and B bit patterns of its 16 texels in raster order. A reserved mode decodes to zero, as the specification requires.
func decodeBC6HBlock(block []byte, signed bool, out *[16][3]uint16) {
	lo := binary.LittleEndian.Uint64(block[0:8])
	hi := binary.LittleEndian.Uint64(block[8:16])
	pos := 0
	read := func(n int) uint32 {
		var v uint32
		for i := range n {
			bit := pos + i
			var b uint64
			if bit < 64 {
				b = lo >> bit & 1
			} else {
				b = hi >> (bit - 64) & 1
			}
			v |= uint32(b) << i
		}
		pos += n
		return v
	}

	idx := int(lo & 3)
	if idx >= 2 {
		idx = int(bc6hModeIndex[lo&0x1F])
	}
	if idx < 0 {
		*out = [16][3]uint16{}
		return
	}
	m := &bc6hModes[idx]
	pos = m.modeBits

	var raw [4][3]uint32
	var partition uint32
	for _, s := range m.segs {
		v := read(int(s.n))
		if s.rev {
			var r uint32
			for i := range s.n {
				r |= (v >> i & 1) << (s.n - 1 - i)
			}
			v = r
		}
		if s.f == bc6hD {
			partition |= v << s.lo
		} else {
			raw[s.f/3][s.f%3] |= v << s.lo
		}
	}

	nEnd := m.regions * 2
	var ep [4][3]int32
	for ch := range 3 {
		ep[0][ch] = int32(raw[0][ch])
		if signed {
			ep[0][ch] = bc6hSignExtend(ep[0][ch], m.epb)
		}
		for e := 1; e < nEnd; e++ {
			ep[e][ch] = int32(raw[e][ch])
			if signed || m.transformed {
				ep[e][ch] = bc6hSignExtend(ep[e][ch], m.delta[ch])
			}
			if m.transformed {
				ep[e][ch] = (ep[e][ch] + ep[0][ch]) & (1<<m.epb - 1)
				if signed {
					ep[e][ch] = bc6hSignExtend(ep[e][ch], m.epb)
				}
			}
		}
		for e := range nEnd {
			ep[e][ch] = bc6hUnquantize(ep[e][ch], m.epb, signed)
		}
	}

	var shape uint16
	anchor2 := -1
	indexBits := 4
	if m.regions == 2 {
		shape = bc6hPartition2[partition]
		anchor2 = int(bc6hAnchor2[partition])
		indexBits = 3
	}
	for i := range 16 {
		n := indexBits
		if i == 0 || i == anchor2 {
			n--
		}
		index := read(n)
		w := bc6hWeights4[index&15]
		if indexBits == 3 {
			w = bc6hWeights3[index&7]
		}
		region := int(shape >> i & 1)
		a, b := ep[region*2], ep[region*2+1]
		for ch := range 3 {
			out[i][ch] = bc6hFinish((a[ch]*(64-w)+b[ch]*w+32)>>6, signed)
		}
	}
}

// decodeDDSBC6H decodes a width x height BC6H level into little-endian RGBA16F texels with alpha 1.0, cropping the partial blocks at the right and bottom edges.
func decodeDDSBC6H(raw []byte, width, height int, signed bool) []byte {
	out := make([]byte, width*height*8)
	bw := (width + 3) / 4
	bh := (height + 3) / 4
	var texels [16][3]uint16
	for by := range bh {
		for bx := range bw {
			off := (by*bw + bx) * 16
			if off+16 > len(raw) {
				break
			}
			decodeBC6HBlock(raw[off:off+16], signed, &texels)
			for dy := range 4 {
				py := by*4 + dy
				if py >= height {
					continue
				}
				for dx := range 4 {
					px := bx*4 + dx
					if px >= width {
						continue
					}
					c := texels[dy*4+dx]
					d := out[(py*width+px)*8:]
					binary.LittleEndian.PutUint16(d[0:], c[0])
					binary.LittleEndian.PutUint16(d[2:], c[1])
					binary.LittleEndian.PutUint16(d[4:], c[2])
					binary.LittleEndian.PutUint16(d[6:], 0x3C00)
				}
			}
		}
	}
	return out
}

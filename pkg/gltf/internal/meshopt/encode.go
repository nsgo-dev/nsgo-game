package meshopt

import (
	"encoding/binary"
	"math"
	"math/bits"
)

// The encoders below write streams the decoders in this package read back exactly. They follow meshoptimizer's scalar encoders (vertexcodec.cpp, indexcodec.cpp) but choose modes by measuring each candidate's encoded size, so their output is deterministic and can differ from meshoptimizer's in size, never in decoded content.

// EncodeVertexBuffer encodes count elements of size bytes (a multiple of 4, at most 256) from src with version 0 or 1 of the attribute codec.
func EncodeVertexBuffer(src []byte, count, size, version int) ([]byte, error) {
	if size <= 0 || size > 256 || size%4 != 0 || count < 0 || len(src) < count*size || version < 0 || version > maxVertexVersion {
		return nil, ErrLayout
	}
	out := []byte{vertexHeader | byte(version)}
	var first [256]byte
	if count > 0 {
		copy(first[:size], src[:size])
	}
	var channels []byte
	if version == 1 {
		channels = chooseChannels(src, count, size)
	}
	last := first
	blockSize := vertexBlockSize(size)
	for offset := 0; offset < count; offset += blockSize {
		n := min(blockSize, count-offset)
		block := src[offset*size : (offset+n)*size]
		out = encodeVertexBlock(out, block, n, size, &last, channels, version)
		copy(last[:size], block[(n-1)*size:])
	}
	tailSize := size
	tailMin := tailMinSizeV0
	if version == 1 {
		tailSize += size / 4
		tailMin = tailMinSizeV1
	}
	for i := tailSize; i < tailMin; i++ {
		out = append(out, 0)
	}
	out = append(out, first[:size]...)
	return append(out, channels...), nil
}

// chooseChannels picks, for each 4-byte column of the whole buffer, the delta transform (byte, 16-bit or rotated xor) whose encoding is smallest. Version 1 stores one transform per column for every block.
func chooseChannels(src []byte, count, size int) []byte {
	channels := make([]byte, size/4)
	if count == 0 {
		return channels
	}
	blockSize := vertexBlockSize(size)
	for k := 0; k < size; k += 4 {
		var mask uint32
		prev := binary.LittleEndian.Uint32(src[k:])
		for i := 1; i < count; i++ {
			cur := binary.LittleEndian.Uint32(src[i*size+k:])
			mask |= cur ^ prev
			prev = cur
		}
		candidates := [3]byte{0, 1, 2 | byte(xorRotation(mask))<<4}
		best, bestSize := byte(0), -1
		for _, channel := range candidates {
			total := 0
			var last [4]byte
			copy(last[:], src[k:k+4])
			for offset := 0; offset < count; offset += blockSize {
				n := min(blockSize, count-offset)
				var streams [4][blockMaxSize]byte
				transformColumn(&streams, src[offset*size:], n, size, k, last, channel)
				for j := 0; j < 4; j++ {
					total += 1 + bestControlSize(streams[j][:n])
				}
				copy(last[:], src[(offset+n-1)*size+k:])
			}
			if bestSize < 0 || total < bestSize {
				best, bestSize = channel, total
			}
		}
		channels[k/4] = best
	}
	return channels
}

// xorRotation returns the left rotation, 0 to 15 as the channel byte can hold, that leaves the most whole zero bytes in values whose changed bits are mask.
func xorRotation(mask uint32) int {
	best, bestZero := 0, -1
	for r := 0; r < 16; r++ {
		v := bits.RotateLeft32(mask, r)
		zero := 0
		for b := 0; b < 4; b++ {
			if v>>(8*b)&0xff == 0 {
				zero++
			}
		}
		if zero > bestZero {
			best, bestZero = r, zero
		}
	}
	return best
}

// transformColumn writes the four byte streams of the 4-byte column at offset k of n elements, applying the version 1 channel transform against last; version 0 uses channel 0.
func transformColumn(streams *[4][blockMaxSize]byte, block []byte, n, size, k int, last [4]byte, channel byte) {
	switch channel & 3 {
	case 0:
		for c := 0; c < 4; c++ {
			p := last[c]
			for i := 0; i < n; i++ {
				v := block[i*size+k+c]
				d := v - p
				streams[c][i] = d<<1 ^ byte(int8(d)>>7)
				p = v
			}
		}
	case 1:
		for c := 0; c < 4; c += 2 {
			p := uint16(last[c]) | uint16(last[c+1])<<8
			for i := 0; i < n; i++ {
				v := binary.LittleEndian.Uint16(block[i*size+k+c:])
				d := v - p
				z := d<<1 ^ uint16(int16(d)>>15)
				streams[c][i] = byte(z)
				streams[c+1][i] = byte(z >> 8)
				p = v
			}
		}
	default:
		r := int(channel >> 4)
		p := binary.LittleEndian.Uint32(last[:])
		for i := 0; i < n; i++ {
			v := binary.LittleEndian.Uint32(block[i*size+k:])
			z := bits.RotateLeft32(v^p, r)
			for c := 0; c < 4; c++ {
				streams[c][i] = byte(z >> (8 * c))
			}
			p = v
		}
	}
}

func encodeVertexBlock(out, block []byte, n, size int, last *[256]byte, channels []byte, version int) []byte {
	var streams [64][4][blockMaxSize]byte
	var controls [64]byte
	for k := 0; k < size; k += 4 {
		channel := byte(0)
		if version == 1 {
			channel = channels[k/4]
		}
		var base [4]byte
		copy(base[:], last[k:k+4])
		transformColumn(&streams[k/4], block, n, size, k, base, channel)
		if version == 1 {
			for j := 0; j < 4; j++ {
				controls[k/4] |= bestControl(streams[k/4][j][:n]) << (2 * j)
			}
		}
	}
	if version == 1 {
		out = append(out, controls[:size/4]...)
	}
	for k := 0; k < size; k += 4 {
		for j := 0; j < 4; j++ {
			stream := streams[k/4][j][:n]
			if version == 0 {
				out = encodeBytes(out, stream, bitsV0[:])
				continue
			}
			switch ctrl := int(controls[k/4]>>(2*j)) & 3; ctrl {
			case 3:
				out = append(out, stream...)
			case 2:
			default:
				out = encodeBytes(out, stream, bitsV1[ctrl:ctrl+4])
			}
		}
	}
	return out
}

// bestControl returns the version 1 control code with the smallest encoding of stream: 0 or 1 select a set of group widths, 2 an all-zero stream and 3 literal bytes.
func bestControl(stream []byte) byte {
	if allZero(stream) {
		return 2
	}
	best, bestSize := byte(3), len(stream)
	for ctrl := 0; ctrl < 2; ctrl++ {
		if s := bytesSize(stream, bitsV1[ctrl:ctrl+4]); s < bestSize {
			best, bestSize = byte(ctrl), s
		}
	}
	return best
}

func bestControlSize(stream []byte) int {
	switch ctrl := bestControl(stream); ctrl {
	case 2:
		return 0
	case 3:
		return len(stream)
	default:
		return bytesSize(stream, bitsV1[ctrl:ctrl+4])
	}
}

func allZero(b []byte) bool {
	for _, v := range b {
		if v != 0 {
			return false
		}
	}
	return true
}

// groupOf returns the 16-byte group g of stream, zero-padded past its end as the decoder's aligned buffer is.
func groupOf(stream []byte, g int) [byteGroupSize]byte {
	var group [byteGroupSize]byte
	if g*byteGroupSize < len(stream) {
		copy(group[:], stream[g*byteGroupSize:])
	}
	return group
}

// groupSize returns the encoded size of one group at the given width, or -1 when the width cannot hold it.
func groupSize(group *[byteGroupSize]byte, width int) int {
	switch width {
	case 0:
		for _, v := range group {
			if v != 0 {
				return -1
			}
		}
		return 0
	case 8:
		return byteGroupSize
	}
	sentinel := byte(1<<width - 1)
	size := byteGroupSize * width / 8
	for _, v := range group {
		if v >= sentinel {
			size++
		}
	}
	return size
}

// bestGroupMode returns the index into widths with the smallest encoding of group, preferring the narrower width on ties.
func bestGroupMode(group *[byteGroupSize]byte, widths []int) (int, int) {
	best, bestSize := -1, 0
	for m, w := range widths {
		if s := groupSize(group, w); s >= 0 && (best < 0 || s < bestSize) {
			best, bestSize = m, s
		}
	}
	return best, bestSize
}

func bytesSize(stream []byte, widths []int) int {
	groups := (len(stream) + byteGroupSize - 1) / byteGroupSize
	size := (groups + 3) / 4
	for g := 0; g < groups; g++ {
		group := groupOf(stream, g)
		_, s := bestGroupMode(&group, widths)
		size += s
	}
	return size
}

// encodeBytes appends stream as groups of 16 bytes, each in the width from widths that encodes it smallest.
func encodeBytes(out, stream []byte, widths []int) []byte {
	groups := (len(stream) + byteGroupSize - 1) / byteGroupSize
	headerAt := len(out)
	out = append(out, make([]byte, (groups+3)/4)...)
	for g := 0; g < groups; g++ {
		group := groupOf(stream, g)
		mode, _ := bestGroupMode(&group, widths)
		out[headerAt+g/4] |= byte(mode) << (2 * (g % 4))
		out = encodeBytesGroup(out, &group, widths[mode])
	}
	return out
}

func encodeBytesGroup(out []byte, group *[byteGroupSize]byte, width int) []byte {
	switch width {
	case 0:
		return out
	case 8:
		return append(out, group[:]...)
	}
	sentinel := byte(1<<width - 1)
	perByte := 8 / width
	headerAt := len(out)
	out = append(out, make([]byte, byteGroupSize/perByte)...)
	for i, v := range group {
		enc := min(v, sentinel)
		if width == 1 {
			out[headerAt+i/8] |= enc << (i % 8)
		} else {
			out[headerAt+i/perByte] |= enc << (8 - width*(i%perByte+1))
		}
	}
	for _, v := range group {
		if v >= sentinel {
			out = append(out, v)
		}
	}
	return out
}

func readIndex(src []byte, i, size int) uint32 {
	if size == 2 {
		return uint32(binary.LittleEndian.Uint16(src[2*i:]))
	}
	return binary.LittleEndian.Uint32(src[4*i:])
}

func appendVByte(out []byte, v uint32) []byte {
	for v >= 128 {
		out = append(out, byte(v)|128)
		v >>= 7
	}
	return append(out, byte(v))
}

func zigzag32(d uint32) uint32 { return d<<1 ^ uint32(int32(d)>>31) }

// codeAux is meshoptimizer's table of (feb, fec) pairs for triangles that start with a new vertex; the encoder writes it at the end of every triangle stream.
var codeAux = [16]byte{0x00, 0x76, 0x87, 0x56, 0x67, 0x78, 0xa9, 0x86, 0x65, 0x89, 0x68, 0x98, 0x01, 0x69, 0x00, 0x00}

// EncodeIndexBuffer encodes count triangle-list indices of size bytes (2 or 4) from src with version 1 of the triangle codec. Decoding returns the same triangles in the same order, each possibly rotated, which keeps its winding.
func EncodeIndexBuffer(src []byte, count, size int) ([]byte, error) {
	if count < 0 || count%3 != 0 || (size != 2 && size != 4) || len(src) < count*size {
		return nil, ErrLayout
	}
	const fecmax = 13
	var edgeFifo [16][2]uint32
	var vertexFifo [16]uint32
	for i := range edgeFifo {
		edgeFifo[i] = [2]uint32{math.MaxUint32, math.MaxUint32}
		vertexFifo[i] = math.MaxUint32
	}
	edgeOff, vertexOff := 0, 0
	pushEdge := func(a, b uint32) {
		edgeFifo[edgeOff] = [2]uint32{a, b}
		edgeOff = (edgeOff + 1) & 15
	}
	pushVertex := func(v uint32) {
		vertexFifo[vertexOff] = v
		vertexOff = (vertexOff + 1) & 15
	}
	// findVertex returns the 1-based age of v in the vertex FIFO, at most limit, or 0.
	findVertex := func(v uint32, skip, limit int) int {
		for f := 1; f <= limit; f++ {
			if vertexFifo[(vertexOff-skip-f)&15] == v {
				return f
			}
		}
		return 0
	}
	var next, last uint32
	codes := make([]byte, 0, count/3)
	var data []byte
	for i := 0; i < count; i += 3 {
		tri := [3]uint32{readIndex(src, i, size), readIndex(src, i+1, size), readIndex(src, i+2, size)}
		fe, rot := -1, 0
		for f := 0; f < 15 && fe < 0; f++ {
			e := edgeFifo[(edgeOff-1-f)&15]
			for r := 0; r < 3; r++ {
				if e[0] == tri[r] && e[1] == tri[(r+1)%3] {
					fe, rot = f, r
					break
				}
			}
		}
		if fe >= 0 {
			a, b, c := tri[rot], tri[(rot+1)%3], tri[(rot+2)%3]
			var fec int
			switch {
			case c == next:
				fec = 0
				next++
				pushVertex(c)
			default:
				// Ages 1 to 12 read vertexFifo[vertexOff-1-fec], skipping the newest entry.
				if f := findVertex(c, 1, fecmax-1); f > 0 {
					fec = f
				} else {
					switch c {
					case last - 1:
						fec = 13
					case last + 1:
						fec = 14
					default:
						fec = 15
						data = appendVByte(data, zigzag32(c-last))
					}
					last = c
					pushVertex(c)
				}
			}
			codes = append(codes, byte(fe<<4|fec))
			pushEdge(c, b)
			pushEdge(a, c)
			continue
		}
		for r := 0; r < 3; r++ {
			if tri[r] == next {
				rot = r
				break
			}
		}
		a, b, c := tri[rot], tri[(rot+1)%3], tri[(rot+2)%3]
		// A triangle (0, 1, 2) restarts the numbering, as where joined pieces meet: 0xfe with a zero aux byte sets the decoder's next vertex to 0. The decoder keeps its FIFOs, so they stay as they are here too, and vertices compare with next before the FIFO, so stale entries never hold next back.
		reset := a == 0 && b == 1 && c == 2 && next > 0
		if reset {
			next = 0
		}
		n := next
		fea := 15
		if a == n {
			fea = 0
			n++
		}
		feb := 15
		if b == n {
			feb = 0
			n++
		} else if f := findVertex(b, 0, 14); f > 0 {
			feb = f
		}
		fec := 15
		if c == n {
			fec = 0
			n++
		} else if f := findVertex(c, 0, 14); f > 0 {
			fec = f
		}
		aux := byte(feb<<4 | fec)
		if aux == 0 && fea == 15 {
			// A zero aux byte after 0xff resets the decoder's next vertex; send c as a delta instead.
			if c == n-1 {
				n--
			}
			fec = 15
			aux = 0x0f
		}
		table := -1
		if fea == 0 && feb != 15 && fec != 15 && !reset {
			for t := 0; t < 14; t++ {
				if codeAux[t] == aux {
					table = t
					break
				}
			}
		}
		next = n
		if table >= 0 {
			codes = append(codes, 0xf0|byte(table))
		} else {
			code := byte(0xfe)
			if fea == 15 {
				code = 0xff
			}
			codes = append(codes, code)
			data = append(data, aux)
			for _, v := range []struct {
				fe int
				x  uint32
			}{{fea, a}, {feb, b}, {fec, c}} {
				if v.fe == 15 {
					data = appendVByte(data, zigzag32(v.x-last))
					last = v.x
				}
			}
		}
		pushVertex(a)
		if feb == 0 || feb == 15 {
			pushVertex(b)
		}
		if fec == 0 || fec == 15 {
			pushVertex(c)
		}
		pushEdge(b, a)
		pushEdge(c, b)
		pushEdge(a, c)
	}
	out := make([]byte, 0, 1+len(codes)+len(data)+16)
	out = append(out, indexHeader|1)
	out = append(out, codes...)
	out = append(out, data...)
	return append(out, codeAux[:]...), nil
}

// EncodeIndexSequence encodes count indices of size bytes (2 or 4) from src with version 1 of the index sequence codec. It fails with ErrLayout when an index is more than 2^30 away from both indices it can be coded against.
func EncodeIndexSequence(src []byte, count, size int) ([]byte, error) {
	if count < 0 || (size != 2 && size != 4) || len(src) < count*size {
		return nil, ErrLayout
	}
	out := []byte{sequenceHeader | 1}
	var last [2]uint32
	for i := 0; i < count; i++ {
		index := readIndex(src, i, size)
		z0, z1 := zigzag32(index-last[0]), zigzag32(index-last[1])
		current, z := 0, z0
		if z1 < z0 {
			current, z = 1, z1
		}
		if z >= 1<<31 {
			return nil, ErrLayout
		}
		out = appendVByte(out, z<<1|uint32(current))
		last[current] = index
	}
	return append(out, 0, 0, 0, 0), nil
}

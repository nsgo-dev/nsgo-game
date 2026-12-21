package oggvorbis

// bitReader reads a Vorbis packet least significant bit first, as the specification packs it. Reading past the end sets eop, the specification's end-of-packet condition, and returns zeros from then on.
type bitReader struct {
	data  []byte
	pos   int    // next byte to move into cache
	cache uint64 // unread bits, the next one lowest
	n     uint   // valid bits in cache
	eop   bool
}

func newBitReader(data []byte) bitReader {
	return bitReader{data: data}
}

func (r *bitReader) fill() {
	for r.n <= 56 && r.pos < len(r.data) {
		r.cache |= uint64(r.data[r.pos]) << r.n
		r.pos++
		r.n += 8
	}
}

// read returns the next n bits (n <= 32) as an unsigned integer.
func (r *bitReader) read(n uint) uint32 {
	if n == 0 {
		return 0
	}
	if r.n < n {
		r.fill()
		if r.n < n {
			r.eop = true
			r.cache, r.n = 0, 0
			return 0
		}
	}
	v := uint32(r.cache & (1<<n - 1))
	r.cache >>= n
	r.n -= n
	return v
}

func (r *bitReader) flag() bool { return r.read(1) == 1 }

// peek returns up to the next n bits (n <= 32) without consuming them and how many bits are left in the packet, at most n's worth of them meaningful.
func (r *bitReader) peek(n uint) (uint32, uint) {
	if r.n < n {
		r.fill()
	}
	return uint32(r.cache & (1<<n - 1)), r.n
}

// skip consumes n bits already returned by peek.
func (r *bitReader) skip(n uint) {
	r.cache >>= n
	r.n -= n
}

// remaining returns the bits left in the packet.
func (r *bitReader) remaining() int {
	return int(r.n) + 8*(len(r.data)-r.pos)
}

// ilog returns the number of bits needed to represent x, 0 for x <= 0, as the specification defines it.
func ilog(x int) uint {
	var n uint
	for x > 0 {
		n++
		x >>= 1
	}
	return n
}

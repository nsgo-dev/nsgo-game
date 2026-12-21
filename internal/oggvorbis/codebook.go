package oggvorbis

import (
	"errors"
	"math"
)

const (
	codebookSync = 0x564342 // "BCV"
	// maxFastBits bounds the lookup table a codebook decodes its short codewords through.
	maxFastBits = 10
)

// fastEntry is what the next maxFastBits (or fewer) bits of a packet mean to a codebook: an entry and its codeword length, the tree node to continue from after all of them, or neither when no codeword starts with them.
type fastEntry struct {
	entry  int32 // -1 when the bits do not complete a codeword
	length uint8
	node   int32 // continuation node, 0 for none
}

// codebook is one of a setup header's codebooks: a Huffman code over its entries and, when it has a value mapping, each entry's vector of dims values.
type codebook struct {
	dims    int
	entries int
	// nodes is the Huffman tree: a child above 0 is an internal node, below 0 the leaf -(entry+1), and 0 nothing.
	nodes    [][2]int32
	fastBits uint
	fast     []fastEntry
	// values holds entries*dims values, nil when the codebook has no value mapping.
	values []float32
}

// setupBudget bounds what a setup header may make the decoder allocate, so a small malformed header cannot claim gigabytes.
type setupBudget struct {
	entries int
	values  int
}

const (
	maxSetupEntries = 1 << 22
	maxSetupValues  = 1 << 22
)

var errSetup = errors.New("oggvorbis: invalid setup header")

func (b *setupBudget) take(entries, values int) error {
	b.entries += entries
	b.values += values
	if b.entries > maxSetupEntries || b.values > maxSetupValues {
		return errors.New("oggvorbis: setup header codebooks are too large")
	}
	return nil
}

func (c *codebook) readFrom(r *bitReader, budget *setupBudget) error {
	if r.read(24) != codebookSync {
		return errSetup
	}
	c.dims = int(r.read(16))
	c.entries = int(r.read(24))
	if r.eop || c.entries == 0 {
		return errSetup
	}
	// libvorbis refuses the same: a codebook whose dims*entries cannot fit 24 bits is never produced by an encoder.
	if ilog(c.dims)+ilog(c.entries) > 24 {
		return errSetup
	}
	if err := budget.take(c.entries, 0); err != nil {
		return err
	}
	lengths := make([]uint8, c.entries)
	if r.flag() { // ordered
		length := r.read(5) + 1
		for cur := 0; cur < c.entries; {
			num := int(r.read(ilog(c.entries - cur)))
			if r.eop || cur+num > c.entries || (num > 0 && length > 32) {
				return errSetup
			}
			for i := cur; i < cur+num; i++ {
				lengths[i] = uint8(length)
			}
			cur += num
			length++
		}
	} else {
		sparse := r.flag()
		// Each entry takes at least one bit, so a header shorter than its entries is malformed; checking it first keeps the loop from spinning over a truncated packet.
		if r.remaining() < c.entries {
			return errSetup
		}
		for i := range lengths {
			if !sparse || r.flag() {
				lengths[i] = uint8(r.read(5) + 1)
			}
		}
	}
	if r.eop {
		return errSetup
	}
	if err := c.buildTree(lengths); err != nil {
		return err
	}

	lookup := r.read(4)
	switch lookup {
	case 0:
		return nil
	case 1, 2:
	default:
		return errSetup
	}
	if c.dims == 0 {
		return errSetup
	}
	minimum := float32Unpack(r.read(32))
	delta := float32Unpack(r.read(32))
	valueBits := uint(r.read(4) + 1)
	sequence := r.flag()
	lookupValues := c.entries * c.dims
	if lookup == 1 {
		lookupValues = lookup1Values(c.entries, c.dims)
	}
	if r.eop || r.remaining() < lookupValues*int(valueBits) {
		return errSetup
	}
	if err := budget.take(0, c.entries*c.dims+lookupValues); err != nil {
		return err
	}
	multiplicands := make([]float32, lookupValues)
	for i := range multiplicands {
		multiplicands[i] = float32(r.read(valueBits))
	}
	c.values = make([]float32, c.entries*c.dims)
	for entry := range c.entries {
		var last float32
		divisor := 1
		for i := range c.dims {
			var off int
			if lookup == 1 {
				off = (entry / divisor) % lookupValues
				divisor *= lookupValues
			} else {
				off = entry*c.dims + i
			}
			v := multiplicands[off]*delta + minimum + last
			if sequence {
				last = v
			}
			c.values[entry*c.dims+i] = v
		}
	}
	return nil
}

// buildTree assigns each used entry its codeword, as the specification orders them, and builds the decoding tree and lookup table. It refuses an overspecified code; an underpopulated one decodes and treats the missing codewords as the end of the packet.
func (c *codebook) buildTree(lengths []uint8) error {
	var marker [33]uint32
	c.nodes = make([][2]int32, 1, 2)
	maxLen := uint8(0)
	for i, length := range lengths {
		if length == 0 {
			continue
		}
		entry := marker[length]
		if length < 32 && entry>>length != 0 {
			return errSetup
		}
		if !c.insert(entry, length, int32(i)) {
			return errSetup
		}
		maxLen = max(maxLen, length)
		for j := length; j > 0; j-- {
			if marker[j]&1 != 0 {
				if j == 1 {
					marker[1]++
				} else {
					marker[j] = marker[j-1] << 1
				}
				break
			}
			marker[j]++
		}
		for j := length + 1; j < 33; j++ {
			if marker[j]>>1 != entry {
				break
			}
			entry = marker[j]
			marker[j] = marker[j-1] << 1
		}
	}
	c.fastBits = uint(min(maxLen, maxFastBits))
	c.fast = make([]fastEntry, 1<<c.fastBits)
	for bits := range c.fast {
		e := fastEntry{entry: -1}
		node := int32(0)
		for depth := uint(0); depth < c.fastBits; depth++ {
			child := c.nodes[node][(bits>>depth)&1]
			if child < 0 {
				e = fastEntry{entry: -child - 1, length: uint8(depth + 1)}
				break
			}
			node = child
			if child == 0 {
				break
			}
		}
		if e.entry < 0 && node > 0 {
			e.node = node
		}
		c.fast[bits] = e
	}
	return nil
}

// insert adds entry under codeword, read most significant bit first, and reports false when the codeword collides with one already added.
func (c *codebook) insert(codeword uint32, length uint8, entry int32) bool {
	node := int32(0)
	for d := int(length) - 1; d >= 0; d-- {
		bit := (codeword >> uint(d)) & 1
		next := c.nodes[node][bit]
		if d == 0 {
			if next != 0 {
				return false
			}
			c.nodes[node][bit] = -entry - 1
			return true
		}
		if next < 0 {
			return false
		}
		if next == 0 {
			c.nodes = append(c.nodes, [2]int32{})
			next = int32(len(c.nodes) - 1)
			c.nodes[node][bit] = next
		}
		node = next
	}
	return false
}

// decodeScalar reads one codeword and returns its entry, or -1 with the end-of-packet condition set when the packet ends first or holds no codeword of this codebook there.
func (c *codebook) decodeScalar(r *bitReader) int {
	if c.fastBits == 0 {
		r.eop = true
		return -1
	}
	bits, avail := r.peek(c.fastBits)
	e := c.fast[bits]
	if e.entry >= 0 {
		if uint(e.length) > avail {
			r.eop = true
			return -1
		}
		r.skip(uint(e.length))
		return int(e.entry)
	}
	if e.node == 0 || avail < c.fastBits {
		r.eop = true
		return -1
	}
	r.skip(c.fastBits)
	node := e.node
	for {
		bit := r.read(1)
		if r.eop {
			return -1
		}
		child := c.nodes[node][bit]
		if child < 0 {
			return int(-child - 1)
		}
		if child == 0 {
			r.eop = true
			return -1
		}
		node = child
	}
}

// decodeVector reads one codeword and returns its entry's values, or nil with the end-of-packet condition set as decodeScalar does.
func (c *codebook) decodeVector(r *bitReader) []float32 {
	entry := c.decodeScalar(r)
	if entry < 0 {
		return nil
	}
	return c.values[entry*c.dims : (entry+1)*c.dims]
}

// lookup1Values returns the largest integer whose dims-th power does not exceed entries.
func lookup1Values(entries, dims int) int {
	r := int(math.Floor(math.Pow(float64(entries), 1/float64(dims))))
	for powAtMost(r+1, dims, entries) {
		r++
	}
	for r > 1 && !powAtMost(r, dims, entries) {
		r--
	}
	return max(r, 1)
}

// powAtMost reports whether base**exp <= limit without overflowing.
func powAtMost(base, exp, limit int) bool {
	v := 1
	for range exp {
		if v > limit/base {
			return false
		}
		v *= base
	}
	return v <= limit
}

func float32Unpack(x uint32) float32 {
	mantissa := float64(x & 0x1fffff)
	if x&0x80000000 != 0 {
		mantissa = -mantissa
	}
	exponent := int((x & 0x7fe00000) >> 21)
	return float32(math.Ldexp(mantissa, exponent-788))
}

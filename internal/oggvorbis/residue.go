package oggvorbis

// residue is one of a setup header's residues: how a packet codes the fine spectral structure left after the floor, type 0, 1 or 2.
type residue struct {
	kind            int
	begin, end      int
	partSize        int
	classifications int
	classbook       int
	// books holds each classification's codebook for each of the eight passes, -1 for none.
	books [][8]int
}

func (x *residue) readFrom(r *bitReader, books []codebook) error {
	x.kind = int(r.read(16))
	if x.kind > 2 {
		return errSetup
	}
	x.begin = int(r.read(24))
	x.end = int(r.read(24))
	x.partSize = int(r.read(24)) + 1
	x.classifications = int(r.read(6)) + 1
	x.classbook = int(r.read(8))
	if x.classbook >= len(books) || books[x.classbook].dims == 0 {
		return errSetup
	}
	cascade := make([]int, x.classifications)
	for i := range cascade {
		low := int(r.read(3))
		high := 0
		if r.flag() {
			high = int(r.read(5))
		}
		cascade[i] = high<<3 | low
	}
	x.books = make([][8]int, x.classifications)
	for i := range x.books {
		for j := range 8 {
			x.books[i][j] = -1
			if cascade[i]&(1<<j) == 0 {
				continue
			}
			b := int(r.read(8))
			if b >= len(books) || books[b].values == nil {
				return errSetup
			}
			x.books[i][j] = b
		}
	}
	if r.eop {
		return errSetup
	}
	return nil
}

// decode adds a packet's residue to vecs, each the n spectral values of a channel, skipping the channels noDecode marks. It stops where the packet ends, keeping what it decoded, as the specification asks.
func (x *residue) decode(r *bitReader, books []codebook, vecs [][]float32, noDecode []bool, n int, scratch *[]int) {
	nv := len(vecs)
	size := n
	if x.kind == 2 {
		any := false
		for _, skip := range noDecode {
			any = any || !skip
		}
		if !any {
			return
		}
		size = n * nv
	}
	begin, end := min(x.begin, size), min(x.end, size)
	if end <= begin {
		return
	}
	partitions := (end - begin) / x.partSize
	if partitions == 0 {
		return
	}
	cb := &books[x.classbook]
	perWord := cb.dims
	coded := nv
	if x.kind == 2 {
		coded = 1
	}
	stride := partitions + perWord
	if cap(*scratch) < coded*stride {
		*scratch = make([]int, coded*stride)
	}
	classes := (*scratch)[:coded*stride]
	skip := func(j int) bool { return x.kind != 2 && noDecode[j] }
	for pass := range 8 {
		for p := 0; p < partitions; {
			if pass == 0 {
				for j := range coded {
					if skip(j) {
						continue
					}
					temp := cb.decodeScalar(r)
					if r.eop {
						return
					}
					for i := perWord - 1; i >= 0; i-- {
						classes[j*stride+p+i] = temp % x.classifications
						temp /= x.classifications
					}
				}
			}
			for i := 0; i < perWord && p < partitions; i++ {
				for j := range coded {
					if skip(j) {
						continue
					}
					b := x.books[classes[j*stride+p]][pass]
					if b < 0 {
						continue
					}
					off := begin + p*x.partSize
					book := &books[b]
					switch x.kind {
					case 0:
						decodePartition0(r, book, vecs[j][off:off+x.partSize])
					case 1:
						decodePartition1(r, book, vecs[j][off:off+x.partSize])
					default:
						decodePartition2(r, book, vecs, off, x.partSize)
					}
					if r.eop {
						return
					}
				}
				p++
			}
		}
	}
}

// decodePartition0 adds one partition coded with residue type 0, whose vectors interleave across the partition.
func decodePartition0(r *bitReader, book *codebook, out []float32) {
	step := len(out) / book.dims
	for i := range step {
		v := book.decodeVector(r)
		if v == nil {
			return
		}
		for k, val := range v {
			out[i+k*step] += val
		}
	}
}

// decodePartition1 adds one partition coded with residue type 1, whose vectors follow each other.
func decodePartition1(r *bitReader, book *codebook, out []float32) {
	for i := 0; i < len(out); {
		v := book.decodeVector(r)
		if v == nil {
			return
		}
		for _, val := range v {
			if i == len(out) {
				break
			}
			out[i] += val
			i++
		}
	}
}

// decodePartition2 adds one partition coded with residue type 2: type 1 over the channels interleaved into one vector, starting at off within it.
func decodePartition2(r *bitReader, book *codebook, vecs [][]float32, off, size int) {
	nv := len(vecs)
	ch, pos := off%nv, off/nv
	for i := 0; i < size; {
		v := book.decodeVector(r)
		if v == nil {
			return
		}
		for _, val := range v {
			if i == size {
				break
			}
			vecs[ch][pos] += val
			i++
			ch++
			if ch == nv {
				ch = 0
				pos++
			}
		}
	}
}

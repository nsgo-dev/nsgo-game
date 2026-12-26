package oggvorbis

import (
	"encoding/binary"
	"errors"
)

const (
	headerIdentification = 1
	headerComment        = 3
	headerSetup          = 5
)

var errNotVorbis = errors.New("oggvorbis: not a Vorbis stream")

type mapping struct {
	magnitude, angle []int
	mux              []int // each channel's submap
	submapFloor      []int
	submapResidue    []int
}

type mode struct {
	long    bool
	mapping int
}

// decoder decodes the packets of one Vorbis stream: the three headers, then audio packets into per-channel PCM.
type decoder struct {
	channels  int
	rate      int
	blocksize [2]int

	codebooks []codebook
	floors    []floor
	residues  []residue
	mappings  []mapping
	modes     []mode

	imdct  [2]imdctLookup
	slopes [2][]float32

	// prevN is the previous block's size, 0 before the first packet or after a reset; prev holds each channel's windowed right half of it.
	prevN int
	prev  [][]float32
	// spectrum and block are each channel's scratch for the spectral values and the inverse MDCT's output; out is each channel's PCM of the last packet.
	spectrum [][]float32
	block    [][]float32
	out      [][]float32

	floorStates []floorState
	noResidue   []bool
	subVecs     [][]float32
	subSkip     []bool
	classes     []int
}

func isVorbisHeader(p []byte, kind byte) bool {
	return len(p) >= 7 && p[0] == kind && string(p[1:7]) == "vorbis"
}

func (d *decoder) readIdentification(p []byte) error {
	if !isVorbisHeader(p, headerIdentification) {
		return errNotVorbis
	}
	if len(p) < 30 {
		return errors.New("oggvorbis: short identification header")
	}
	if binary.LittleEndian.Uint32(p[7:]) != 0 {
		return errors.New("oggvorbis: unsupported Vorbis version")
	}
	d.channels = int(p[11])
	d.rate = int(binary.LittleEndian.Uint32(p[12:]))
	b0, b1 := uint(p[28]&0x0f), uint(p[28]>>4)
	if d.channels == 0 || d.rate == 0 || int32(d.rate) <= 0 || b0 < 6 || b1 > 13 || b0 > b1 || p[29]&1 == 0 {
		return errors.New("oggvorbis: invalid identification header")
	}
	d.blocksize = [2]int{1 << b0, 1 << b1}
	return nil
}

func (d *decoder) readSetup(p []byte) error {
	if !isVorbisHeader(p, headerSetup) {
		return errors.New("oggvorbis: missing setup header")
	}
	r := newBitReader(p[7:])
	var budget setupBudget

	d.codebooks = make([]codebook, r.read(8)+1)
	for i := range d.codebooks {
		if err := d.codebooks[i].readFrom(&r, &budget); err != nil {
			return err
		}
	}

	for range r.read(6) + 1 {
		if r.read(16) != 0 {
			return errSetup
		}
	}

	d.floors = make([]floor, r.read(6)+1)
	for i := range d.floors {
		f := &d.floors[i]
		f.kind = int(r.read(16))
		var err error
		switch f.kind {
		case 0:
			err = f.f0.readFrom(&r, d.codebooks)
			if err == nil {
				f.f0.prepare(0, d.blocksize[0]/2)
				f.f0.prepare(1, d.blocksize[1]/2)
			}
		case 1:
			err = f.f1.readFrom(&r, d.codebooks)
		default:
			err = errSetup
		}
		if err != nil {
			return err
		}
	}

	d.residues = make([]residue, r.read(6)+1)
	for i := range d.residues {
		if err := d.residues[i].readFrom(&r, d.codebooks); err != nil {
			return err
		}
	}

	d.mappings = make([]mapping, r.read(6)+1)
	for i := range d.mappings {
		if err := d.readMapping(&r, &d.mappings[i]); err != nil {
			return err
		}
	}

	d.modes = make([]mode, r.read(6)+1)
	for i := range d.modes {
		m := &d.modes[i]
		m.long = r.flag()
		windowType, transformType := r.read(16), r.read(16)
		if windowType != 0 || transformType != 0 {
			return errSetup
		}
		m.mapping = int(r.read(8))
		if m.mapping >= len(d.mappings) {
			return errSetup
		}
	}
	if !r.flag() || r.eop {
		return errSetup
	}
	d.init()
	return nil
}

func (d *decoder) readMapping(r *bitReader, m *mapping) error {
	if r.read(16) != 0 {
		return errSetup
	}
	submaps := 1
	if r.flag() {
		submaps = int(r.read(4)) + 1
	}
	if r.flag() {
		steps := int(r.read(8)) + 1
		bits := ilog(d.channels - 1)
		m.magnitude = make([]int, steps)
		m.angle = make([]int, steps)
		for i := range steps {
			m.magnitude[i] = int(r.read(bits))
			m.angle[i] = int(r.read(bits))
			if m.magnitude[i] == m.angle[i] || m.magnitude[i] >= d.channels || m.angle[i] >= d.channels {
				return errSetup
			}
		}
	}
	if r.read(2) != 0 {
		return errSetup
	}
	m.mux = make([]int, d.channels)
	if submaps > 1 {
		for i := range m.mux {
			m.mux[i] = int(r.read(4))
			if m.mux[i] >= submaps {
				return errSetup
			}
		}
	}
	m.submapFloor = make([]int, submaps)
	m.submapResidue = make([]int, submaps)
	for i := range submaps {
		r.read(8)
		m.submapFloor[i] = int(r.read(8))
		m.submapResidue[i] = int(r.read(8))
		if m.submapFloor[i] >= len(d.floors) || m.submapResidue[i] >= len(d.residues) {
			return errSetup
		}
	}
	if r.eop {
		return errSetup
	}
	return nil
}

func (d *decoder) init() {
	for i, n := range d.blocksize {
		d.imdct[i] = newIMDCTLookup(n)
		d.slopes[i] = windowSlope(n)
	}
	long := d.blocksize[1]
	d.prev = make([][]float32, d.channels)
	d.spectrum = make([][]float32, d.channels)
	d.block = make([][]float32, d.channels)
	d.out = make([][]float32, d.channels)
	for ch := range d.channels {
		d.prev[ch] = make([]float32, long/2)
		d.spectrum[ch] = make([]float32, long/2)
		d.block[ch] = make([]float32, long)
		d.out[ch] = make([]float32, long)
	}
	d.floorStates = make([]floorState, d.channels)
	maxOrder := 0
	for i := range d.floors {
		if d.floors[i].kind == 0 {
			f := &d.floors[i].f0
			for _, b := range f.books {
				maxOrder = max(maxOrder, f.order+d.codebooks[b].dims)
			}
		}
	}
	for ch := range d.floorStates {
		d.floorStates[ch].coeffs = make([]float32, 0, maxOrder)
	}
	d.noResidue = make([]bool, d.channels)
	d.subVecs = make([][]float32, 0, d.channels)
	d.subSkip = make([]bool, 0, d.channels)
	d.prevN = 0
}

// reset forgets the previous block, so the next packet decodes as the first after a gap.
func (d *decoder) reset() { d.prevN = 0 }

// blockSize returns the block size an audio packet's mode selects, or 0 when p is no audio packet of this stream.
func (d *decoder) blockSize(p []byte) int {
	if len(p) == 0 || p[0]&1 != 0 {
		return 0
	}
	r := newBitReader(p)
	r.read(1)
	m := int(r.read(ilog(len(d.modes) - 1)))
	if r.eop || m >= len(d.modes) {
		return 0
	}
	if d.modes[m].long {
		return d.blocksize[1]
	}
	return d.blocksize[0]
}

var errPacket = errors.New("oggvorbis: invalid audio packet")

// decode decodes one audio packet and returns how many frames of PCM it completed into d.out, from the previous block's center to this one's. The first packet after the headers or a reset completes none. An empty packet decodes to nothing and leaves the state alone.
func (d *decoder) decode(p []byte) (int, error) {
	if len(p) == 0 {
		return 0, nil
	}
	r := newBitReader(p)
	if r.read(1) != 0 {
		return 0, errPacket
	}
	modeNumber := int(r.read(ilog(len(d.modes) - 1)))
	if r.eop || modeNumber >= len(d.modes) {
		return 0, errPacket
	}
	md := d.modes[modeNumber]
	flag := 0
	if md.long {
		flag = 1
	}
	n := d.blocksize[flag]
	leftN, rightN := n, n
	if md.long {
		if !r.flag() {
			leftN = d.blocksize[0]
		}
		if !r.flag() {
			rightN = d.blocksize[0]
		}
	}
	half := n / 2
	mp := &d.mappings[md.mapping]

	for ch := range d.channels {
		d.spectrum[ch] = d.spectrum[ch][:half]
		clear(d.spectrum[ch])
	}

	// Floors: an end of packet here silences the whole block, which still overlaps the next.
	silent := false
	for ch := range d.channels {
		st := &d.floorStates[ch]
		st.used = false
		f := &d.floors[mp.submapFloor[mp.mux[ch]]]
		if f.kind == 0 {
			f.f0.decode(&r, d.codebooks, st)
		} else {
			f.f1.decode(&r, d.codebooks, st)
		}
		if r.eop {
			silent = true
			break
		}
	}

	if !silent {
		for ch := range d.channels {
			d.noResidue[ch] = !d.floorStates[ch].used
		}
		for i := range mp.magnitude {
			mg, an := mp.magnitude[i], mp.angle[i]
			if !d.noResidue[mg] || !d.noResidue[an] {
				d.noResidue[mg], d.noResidue[an] = false, false
			}
		}
		for s := range mp.submapResidue {
			d.subVecs = d.subVecs[:0]
			d.subSkip = d.subSkip[:0]
			for ch := range d.channels {
				if mp.mux[ch] == s {
					d.subVecs = append(d.subVecs, d.spectrum[ch])
					d.subSkip = append(d.subSkip, d.noResidue[ch])
				}
			}
			if len(d.subVecs) == 0 {
				continue
			}
			d.residues[mp.submapResidue[s]].decode(&r, d.codebooks, d.subVecs, d.subSkip, half, &d.classes)
			if r.eop {
				break
			}
		}
		for i := len(mp.magnitude) - 1; i >= 0; i-- {
			mv, av := d.spectrum[mp.magnitude[i]], d.spectrum[mp.angle[i]]
			for j := range mv {
				m, a := mv[j], av[j]
				if m > 0 {
					if a > 0 {
						a = m - a
					} else {
						a, m = m, m+a
					}
				} else {
					if a > 0 {
						a = m + a
					} else {
						a, m = m, m-a
					}
				}
				mv[j], av[j] = m, a
			}
		}
		for ch := range d.channels {
			st := &d.floorStates[ch]
			if !st.used {
				clear(d.spectrum[ch])
				continue
			}
			f := &d.floors[mp.submapFloor[mp.mux[ch]]]
			if f.kind == 0 {
				f.f0.apply(flag, d.spectrum[ch], st)
			} else {
				f.f1.apply(d.spectrum[ch], st)
			}
		}
	} else {
		for ch := range d.channels {
			clear(d.spectrum[ch])
		}
	}

	// Inverse MDCT, window, and overlap with the previous block's right half: the output runs from the previous block's center to this one's, prevN/4 + n/4 frames.
	leftStart := n/4 - leftN/4
	leftSlope := d.slopes[0]
	if leftN == d.blocksize[1] {
		leftSlope = d.slopes[1]
	}
	rightStart := 3*n/4 - rightN/4
	rightSlope := d.slopes[0]
	if rightN == d.blocksize[1] {
		rightSlope = d.slopes[1]
	}
	frames := 0
	if d.prevN > 0 {
		frames = d.prevN/4 + n/4
	}
	for ch := range d.channels {
		blk := d.block[ch][:n]
		imdct(&d.imdct[flag], d.spectrum[ch], blk)
		clear(blk[:leftStart])
		for i, w := range leftSlope {
			blk[leftStart+i] *= w
		}
		for i := range rightSlope {
			blk[rightStart+i] *= rightSlope[len(rightSlope)-1-i]
		}
		clear(blk[rightStart+len(rightSlope):])

		if d.prevN > 0 {
			out := d.out[ch][:frames]
			prev := d.prev[ch][:d.prevN/2]
			start := n/4 - d.prevN/4 // where the previous block's center falls in this block
			for k := range out {
				var v float32
				if k < len(prev) {
					v = prev[k]
				}
				if p := start + k; p >= 0 {
					v += blk[p]
				}
				out[k] = v
			}
		}
		d.prev[ch] = d.prev[ch][:half]
		copy(d.prev[ch], blk[half:])
	}
	d.prevN = n
	return frames, nil
}

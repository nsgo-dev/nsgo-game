package oggvorbis

import (
	"math"
	"slices"
)

// maxFloor1Values is the specification's limit on a floor 1's X list.
const maxFloor1Values = 65

// floor is one of a setup header's floors, type 0 (line spectral pairs) or type 1 (piecewise linear).
type floor struct {
	kind int
	f0   floor0
	f1   floor1
}

// floorState is one channel's decoded floor for the packet being decoded.
type floorState struct {
	used bool
	// y holds a floor 1's decoded Y values.
	y [maxFloor1Values]int
	// amplitude and coeffs hold a floor 0's decoded amplitude and line spectral pair coefficients.
	amplitude uint32
	coeffs    []float32
}

type floor0 struct {
	order           int
	rate            int
	barkMapSize     int
	amplitudeBits   uint
	amplitudeOffset int
	books           []int
	// barkMap holds each block size's map from a spectral index to its Bark band, built once the block sizes are known.
	barkMap [2][]int
	// cosOmega holds cos(pi*k/barkMapSize) for each band k; cosCoeff is apply's scratch for the cosines of a packet's coefficients.
	cosOmega []float64
	cosCoeff []float64
}

func (f *floor0) readFrom(r *bitReader, books []codebook) error {
	f.order = int(r.read(8))
	f.rate = int(r.read(16))
	f.barkMapSize = int(r.read(16))
	f.amplitudeBits = uint(r.read(6))
	f.amplitudeOffset = int(r.read(8))
	f.books = make([]int, r.read(4)+1)
	for i := range f.books {
		b := int(r.read(8))
		if b >= len(books) || books[b].values == nil {
			return errSetup
		}
		f.books[i] = b
	}
	if r.eop || f.order == 0 || f.rate == 0 || f.barkMapSize == 0 {
		return errSetup
	}
	f.cosCoeff = make([]float64, f.order)
	f.cosOmega = make([]float64, f.barkMapSize)
	for k := range f.cosOmega {
		f.cosOmega[k] = math.Cos(math.Pi * float64(k) / float64(f.barkMapSize))
	}
	return nil
}

func bark(x float64) float64 {
	return 13.1*math.Atan(.00074*x) + 2.24*math.Atan(.0000000185*x*x) + .0001*x
}

// prepare builds the Bark map for a block of 2n samples, n spectral values.
func (f *floor0) prepare(flag, n int) {
	m := make([]int, n)
	scale := float64(f.barkMapSize) / bark(.5*float64(f.rate))
	for i := range m {
		v := int(math.Floor(bark(float64(f.rate)*float64(i)/(2*float64(n))) * scale))
		m[i] = min(v, f.barkMapSize-1)
	}
	f.barkMap[flag] = m
}

func (f *floor0) decode(r *bitReader, books []codebook, st *floorState) {
	st.amplitude = r.read(f.amplitudeBits)
	if r.eop || st.amplitude == 0 {
		return
	}
	bookNumber := int(r.read(ilog(len(f.books))))
	if r.eop || bookNumber >= len(f.books) {
		r.eop = true
		return
	}
	book := &books[f.books[bookNumber]]
	st.coeffs = st.coeffs[:0]
	var last float32
	for len(st.coeffs) < f.order {
		v := book.decodeVector(r)
		if v == nil {
			return
		}
		for _, x := range v {
			st.coeffs = append(st.coeffs, x+last)
		}
		last = st.coeffs[len(st.coeffs)-1]
	}
	st.used = true
}

// apply multiplies out, the n spectral values of a block, by the floor's curve.
func (f *floor0) apply(flag int, out []float32, st *floorState) {
	m := f.barkMap[flag]
	n := len(out)
	cosCoeff := f.cosCoeff
	for j := range cosCoeff {
		cosCoeff[j] = math.Cos(float64(st.coeffs[j]))
	}
	ampScale := float64(st.amplitude) * float64(f.amplitudeOffset) / float64(uint64(1)<<f.amplitudeBits-1)
	for i := 0; i < n; {
		band := m[i]
		cw := f.cosOmega[band]
		var p, q float64
		if f.order%2 == 1 {
			p = 1 - cw*cw
			for j := 0; j <= (f.order-3)/2; j++ {
				d := cosCoeff[2*j+1] - cw
				p *= 4 * d * d
			}
			q = 0.25
			for j := 0; j <= (f.order-1)/2; j++ {
				d := cosCoeff[2*j] - cw
				q *= 4 * d * d
			}
		} else {
			p = (1 - cw) / 2
			q = (1 + cw) / 2
			for j := 0; j <= (f.order-2)/2; j++ {
				d := cosCoeff[2*j+1] - cw
				p *= 4 * d * d
				d = cosCoeff[2*j] - cw
				q *= 4 * d * d
			}
		}
		gain := float32(math.Exp(.11512925 * (ampScale/math.Sqrt(p+q) - float64(f.amplitudeOffset))))
		for ; i < n && m[i] == band; i++ {
			out[i] *= gain
		}
	}
}

type floor1Class struct {
	dims       int
	subBits    uint
	masterbook int
	subBooks   []int // -1 for none
}

type floor1 struct {
	partitionClass []int
	classes        []floor1Class
	multiplier     int
	xs             []int
	// sorted lists the X list's indices in ascending X; low and high are each index's neighbors for the amplitude prediction.
	sorted    []int
	low, high []int
}

func (f *floor1) readFrom(r *bitReader, books []codebook) error {
	f.partitionClass = make([]int, r.read(5))
	maxClass := -1
	for i := range f.partitionClass {
		c := int(r.read(4))
		f.partitionClass[i] = c
		maxClass = max(maxClass, c)
	}
	f.classes = make([]floor1Class, maxClass+1)
	for i := range f.classes {
		c := &f.classes[i]
		c.dims = int(r.read(3)) + 1
		c.subBits = uint(r.read(2))
		c.masterbook = -1
		if c.subBits != 0 {
			c.masterbook = int(r.read(8))
			if c.masterbook >= len(books) {
				return errSetup
			}
		}
		c.subBooks = make([]int, 1<<c.subBits)
		for j := range c.subBooks {
			b := int(r.read(8)) - 1
			if b >= len(books) {
				return errSetup
			}
			c.subBooks[j] = b
		}
	}
	f.multiplier = int(r.read(2)) + 1
	rangeBits := uint(r.read(4))
	f.xs = append(f.xs[:0], 0, 1<<rangeBits)
	for _, c := range f.partitionClass {
		for range f.classes[c].dims {
			if len(f.xs) == maxFloor1Values {
				return errSetup
			}
			f.xs = append(f.xs, int(r.read(rangeBits)))
		}
	}
	if r.eop {
		return errSetup
	}
	f.sorted = make([]int, len(f.xs))
	for i := range f.sorted {
		f.sorted[i] = i
	}
	slices.SortStableFunc(f.sorted, func(a, b int) int { return f.xs[a] - f.xs[b] })
	for i := 1; i < len(f.sorted); i++ {
		if f.xs[f.sorted[i]] == f.xs[f.sorted[i-1]] {
			return errSetup
		}
	}
	f.low = make([]int, len(f.xs))
	f.high = make([]int, len(f.xs))
	for i := 2; i < len(f.xs); i++ {
		lo, hi := 0, 1
		for j := range i {
			if f.xs[j] < f.xs[i] && f.xs[j] > f.xs[lo] {
				lo = j
			}
			if f.xs[j] > f.xs[i] && f.xs[j] < f.xs[hi] {
				hi = j
			}
		}
		f.low[i], f.high[i] = lo, hi
	}
	return nil
}

var floor1Ranges = [4]int{256, 128, 86, 64}

func (f *floor1) decode(r *bitReader, books []codebook, st *floorState) {
	if !r.flag() {
		return
	}
	bitsY := ilog(floor1Ranges[f.multiplier-1] - 1)
	st.y[0] = int(r.read(bitsY))
	st.y[1] = int(r.read(bitsY))
	off := 2
	for _, ci := range f.partitionClass {
		c := &f.classes[ci]
		csub := 1<<c.subBits - 1
		cval := 0
		if c.subBits > 0 {
			cval = books[c.masterbook].decodeScalar(r)
		}
		for j := range c.dims {
			book := c.subBooks[cval&csub]
			cval >>= c.subBits
			st.y[off+j] = 0
			if book >= 0 {
				st.y[off+j] = books[book].decodeScalar(r)
			}
		}
		off += c.dims
	}
	st.used = !r.eop
}

// apply multiplies out, the n spectral values of a block, by the floor's curve. It clamps the curve to the inverse dB table, as libvorbis does, so a malformed packet cannot index past it.
func (f *floor1) apply(out []float32, st *floorState) {
	var finalY [maxFloor1Values]int
	var step2 [maxFloor1Values]bool
	rng := floor1Ranges[f.multiplier-1]
	finalY[0], finalY[1] = st.y[0], st.y[1]
	step2[0], step2[1] = true, true
	for i := 2; i < len(f.xs); i++ {
		lo, hi := f.low[i], f.high[i]
		predicted := renderPoint(f.xs[lo], finalY[lo], f.xs[hi], finalY[hi], f.xs[i])
		val := st.y[i]
		highRoom := rng - predicted
		lowRoom := predicted
		room := min(highRoom, lowRoom) * 2
		if val == 0 {
			finalY[i] = predicted
			continue
		}
		step2[lo], step2[hi], step2[i] = true, true, true
		switch {
		case val >= room && highRoom > lowRoom:
			finalY[i] = val - lowRoom + predicted
		case val >= room:
			finalY[i] = predicted - val + highRoom - 1
		case val%2 == 1:
			finalY[i] = predicted - (val+1)/2
		default:
			finalY[i] = predicted + val/2
		}
	}
	n := len(out)
	lx, ly := 0, finalY[0]*f.multiplier
	hx, hy := 0, 0
	for _, i := range f.sorted[1:] {
		if !step2[i] {
			continue
		}
		hx, hy = f.xs[i], finalY[i]*f.multiplier
		renderLine(lx, ly, hx, hy, out)
		lx, ly = hx, hy
	}
	if hx < n {
		g := inverseDBTable[clampDB(hy)]
		for i := hx; i < n; i++ {
			out[i] *= g
		}
	}
}

func clampDB(y int) int {
	return min(max(y, 0), len(inverseDBTable)-1)
}

func renderPoint(x0, y0, x1, y1, x int) int {
	dy := y1 - y0
	adx := x1 - x0
	ady := dy
	if ady < 0 {
		ady = -ady
	}
	off := ady * (x - x0) / adx
	if dy < 0 {
		return y0 - off
	}
	return y0 + off
}

// renderLine multiplies out from x0 up to x1, and never past its end, by the line from (x0, y0) to (x1, y1) through the inverse dB table.
func renderLine(x0, y0, x1, y1 int, out []float32) {
	if x0 >= len(out) {
		return
	}
	dy := y1 - y0
	adx := x1 - x0
	ady := dy
	if ady < 0 {
		ady = -ady
	}
	base := dy / adx
	sy := base + 1
	if dy < 0 {
		sy = base - 1
	}
	absBase := base
	if absBase < 0 {
		absBase = -absBase
	}
	ady -= absBase * adx
	y := y0
	errAcc := 0
	out[x0] *= inverseDBTable[clampDB(y)]
	end := min(x1, len(out))
	for x := x0 + 1; x < end; x++ {
		errAcc += ady
		if errAcc >= adx {
			errAcc -= adx
			y += sy
		} else {
			y += base
		}
		out[x] *= inverseDBTable[clampDB(y)]
	}
}

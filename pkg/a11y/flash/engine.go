package flash

import (
	"math"
	"slices"
)

// d65 is the D65 white point's u'v' chromaticity, which black, with no chromaticity of its own, takes.
var d65 = [2]float64{0.19784, 0.46832}

// eps absorbs the rounding of 16-bit samples at a threshold.
const eps = 1e-6

// cellState is what a frame shows in one cell.
type cellState struct {
	lum    float64
	u, v   float64
	excess float64
	redSat bool
}

// stateOf reads a cell's linear R, G and B, scaled to 0..65535.
func stateOf(r, g, b uint16) cellState {
	lr, lg, lb := float64(r)/65535, float64(g)/65535, float64(b)/65535
	s := cellState{lum: 0.2126*lr + 0.7152*lg + 0.0722*lb, excess: max(0, lr-lg-lb)}
	if sum := lr + lg + lb; sum > 0 {
		s.redSat = lr/sum >= RedRatio
	}
	// sRGB (D65) to CIE XYZ, then CIE 1976 UCS u'v'
	x := 0.4124564*lr + 0.3575761*lg + 0.1804375*lb
	y := 0.2126729*lr + 0.7151522*lg + 0.0721750*lb
	z := 0.0193339*lr + 0.1191920*lg + 0.9503041*lb
	if d := x + 15*y + 3*z; d > 0 {
		s.u, s.v = 4*x/d, 9*y/d
	} else {
		s.u, s.v = d65[0], d65[1]
	}
	return s
}

// zigzag segments one cell's luminance into alternating extremes at least GeneralDelta apart, and reports each transition between them on the frame it is first seen, once its darker end is known to be below DarkerLimit.
type zigzag struct {
	lo, hi, ext float64
	dir         int8
	// counted says the current transition has been reported.
	counted bool
}

// step takes the next luminance and reports whether a transition counts on this frame.
func (z *zigzag) step(v float64) bool {
	const d = GeneralDelta - eps
	switch z.dir {
	case 0:
		switch {
		case v-z.lo >= d:
			z.dir, z.ext, z.counted = 1, v, z.lo < DarkerLimit
			return z.counted
		case z.hi-v >= d:
			z.dir, z.ext, z.counted = -1, v, v < DarkerLimit
			return z.counted
		}
		z.lo, z.hi = min(z.lo, v), max(z.hi, v)
	case 1:
		switch {
		case v > z.ext:
			z.ext = v
		case z.ext-v >= d:
			z.dir, z.ext, z.counted = -1, v, v < DarkerLimit
			return z.counted
		}
	case -1:
		switch {
		case v < z.ext:
			// a falling transition's darker end is its valley, so it counts once the valley drops below the limit
			z.ext = v
			if !z.counted && v < DarkerLimit {
				z.counted = true
				return true
			}
		case v-z.ext >= d:
			z.dir, z.counted = 1, z.ext < DarkerLimit
			z.ext = v
			return z.counted
		}
	}
	return false
}

// chroma is a cell's last red flash state under RedWCAG22.
type chroma struct {
	u, v   float64
	redSat bool
}

// excessZig follows a cell's red excess under RedWCAG20: the last extreme, whether it was saturated red, and the direction towards it.
type excessZig struct {
	ext float64
	sat bool
	dir int8
}

// queued is a frame inside the current window: its index, start time and the cells whose transitions of each kind count on it.
type queued struct {
	frame int
	t     float64
	ev    [2][]int32
}

// engine runs the general and red flash tests over a stream of cell grids, judging each one-second window once the frame after it arrives.
type engine struct {
	cells int
	red   RedDefinition
	meter *areaMeter
	limit float64

	zig    []zigzag
	chroma []chroma
	excess []excessZig

	next  int
	t     float64
	queue []queued
	// cnt counts each cell's transitions in the window, hot the cells at minTransitions or more, and live all the window's transitions, for each kind.
	cnt  [2][]int32
	hot  [2]int
	live [2]int

	// lo and hi bound the window starts judged: [lo, hi), or every start from lo when hi is negative.
	lo, hi int
	open   [2]bool
	run    [2]Window
	out    [2][]Window
	sum    [2]Summary
	// areas holds each judged window's flashing share, by start - lo, when frame stats are kept.
	areas [2][]float64
	stats bool
}

func newEngine(cells int, o Options, meter *areaMeter, lo, hi int) *engine {
	e := &engine{cells: cells, red: o.Red, meter: meter, limit: o.Area, lo: lo, hi: hi, stats: o.FrameStats, zig: make([]zigzag, cells)}
	if o.Red == RedWCAG20 {
		e.excess = make([]excessZig, cells)
	} else {
		e.chroma = make([]chroma, cells)
	}
	for k := range e.cnt {
		e.cnt[k] = make([]int32, cells)
	}
	return e
}

// feed adds the next frame's cells, shown for dur seconds.
func (e *engine) feed(cells []uint16, dur float64) {
	i, t := e.next, e.t
	var ev [2][]int32
	for p := range e.cells {
		st := stateOf(cells[3*p], cells[3*p+1], cells[3*p+2])
		if i == 0 {
			e.zig[p] = zigzag{lo: st.lum, hi: st.lum}
			if e.excess != nil {
				e.excess[p] = excessZig{ext: st.excess, sat: st.redSat}
			} else {
				e.chroma[p] = chroma{u: st.u, v: st.v, redSat: st.redSat}
			}
			continue
		}
		if e.zig[p].step(st.lum) {
			ev[0] = append(ev[0], int32(p))
		}
		if e.redStep(p, st) {
			ev[1] = append(ev[1], int32(p))
		}
	}
	for len(e.queue) > 0 && t >= e.queue[0].t+1-timeEps {
		e.judge(e.queue[0], i-1, t)
		e.pop()
	}
	q := queued{frame: i, t: t, ev: ev}
	e.queue = append(e.queue, q)
	for k := range ev {
		for _, p := range q.ev[k] {
			e.cnt[k][p]++
			if e.cnt[k][p] == minTransitions {
				e.hot[k]++
			}
		}
		e.live[k] += len(q.ev[k])
	}
	e.next++
	e.t += dur
}

// redStep takes cell p's next state and reports whether a red flash transition counts on this frame.
func (e *engine) redStep(p int, st cellState) bool {
	if e.excess != nil {
		z := &e.excess[p]
		x := st.excess
		switch {
		case z.dir != 0 && (x-z.ext)*float64(z.dir) > 0:
			z.ext, z.sat = x, st.redSat
		case math.Abs(x-z.ext) > RedExcessDelta:
			counts := z.sat || st.redSat
			z.dir = 1
			if x < z.ext {
				z.dir = -1
			}
			z.ext, z.sat = x, st.redSat
			return counts
		}
		return false
	}
	c := &e.chroma[p]
	if math.Hypot(st.u-c.u, st.v-c.v) <= RedChromaDelta {
		return false
	}
	counts := c.redSat || st.redSat
	*c = chroma{u: st.u, v: st.v, redSat: st.redSat}
	return counts
}

// pop drops the window's first frame.
func (e *engine) pop() {
	q := e.queue[0]
	for k := range q.ev {
		for _, p := range q.ev[k] {
			if e.cnt[k][p] == minTransitions {
				e.hot[k]--
			}
			e.cnt[k][p]--
		}
		e.live[k] -= len(q.ev[k])
	}
	e.queue = e.queue[1:]
}

// judge measures the window starting at q, which ends with frame last at time end, and extends or closes each kind's failing run.
func (e *engine) judge(q queued, last int, end float64) {
	if q.frame < e.lo || (e.hi >= 0 && q.frame >= e.hi) {
		return
	}
	for k := range e.cnt {
		most, area := int32(0), 0.0
		if e.live[k] > 0 {
			most = slices.Max(e.cnt[k])
			if e.hot[k] > 0 {
				area = e.meter.measure(e.cnt[k])
			}
		}
		flashes := float64(most) / 2
		e.sum[k].MaxFlashes = max(e.sum[k].MaxFlashes, flashes)
		e.sum[k].MaxArea = max(e.sum[k].MaxArea, area)
		if e.stats {
			e.areas[k] = append(e.areas[k], area)
		}
		switch fail := area > e.limit; {
		case fail && !e.open[k]:
			e.open[k] = true
			e.run[k] = Window{FirstFrame: q.frame, Start: q.t}
			fallthrough
		case fail:
			r := &e.run[k]
			r.LastFrame, r.End = last, end
			r.Flashes, r.Area = max(r.Flashes, flashes), max(r.Area, area)
		case e.open[k]:
			e.out[k] = append(e.out[k], e.run[k])
			e.open[k] = false
		}
	}
}

// finish judges the windows still open at the end of the stream, each cut short by it, and closes the runs.
func (e *engine) finish() {
	for len(e.queue) > 0 {
		e.judge(e.queue[0], e.next-1, e.t)
		e.pop()
	}
	for k := range e.open {
		if e.open[k] {
			e.out[k] = append(e.out[k], e.run[k])
			e.open[k] = false
		}
	}
}

// snapshot returns a copy of e that finish may change without changing e; it shares the frames' events, which never change once queued.
func (e *engine) snapshot() *engine {
	c := *e
	c.zig, c.chroma, c.excess = nil, nil, nil
	c.queue = slices.Clone(e.queue)
	for k := range e.cnt {
		c.cnt[k] = slices.Clone(e.cnt[k])
		c.out[k] = slices.Clone(e.out[k])
		c.areas[k] = slices.Clone(e.areas[k])
	}
	return &c
}

// areaMeter measures shares of the grid, of the whole frame or of the fullest field.
type areaMeter struct {
	w, h, fw, fh int
	field        bool
	sat          []int32
}

func newAreaMeter(w, h int, v Viewing) *areaMeter {
	a := &areaMeter{w: w, h: h, fw: w, fh: h}
	if v == ViewingDesktop {
		// 341 x 256 of 1024 x 768 is a 10 degree field
		a.fw = min(w, max(1, int(math.Round(float64(w)*341/1024))))
		a.fh = min(h, max(1, int(math.Round(float64(h)*256/768))))
		a.field = true
		a.sat = make([]int32, (w+1)*(h+1))
	}
	return a
}

// measure returns the share of cells with more than MaxFlashes flashes in cnt, of the frame or of the fullest field.
func (a *areaMeter) measure(cnt []int32) float64 {
	if !a.field {
		n := 0
		for _, c := range cnt {
			if c >= minTransitions {
				n++
			}
		}
		return float64(n) / float64(len(cnt))
	}
	// summed-area table of the flashing cells, then the fullest field
	stride := a.w + 1
	for y := range a.h {
		row := int32(0)
		for x := range a.w {
			if cnt[y*a.w+x] >= minTransitions {
				row++
			}
			a.sat[(y+1)*stride+x+1] = a.sat[y*stride+x+1] + row
		}
	}
	best := int32(0)
	for y := 0; y+a.fh <= a.h; y++ {
		for x := 0; x+a.fw <= a.w; x++ {
			v := a.sat[(y+a.fh)*stride+x+a.fw] - a.sat[y*stride+x+a.fw] - a.sat[(y+a.fh)*stride+x] + a.sat[y*stride+x]
			best = max(best, v)
		}
	}
	return float64(best) / float64(a.fw*a.fh)
}

// measureShare returns the share of pixels counted in cnt, of the frame or of the fullest field, given each cell's pixels.
func (a *areaMeter) measureShare(cnt []int32, cellPix []float64) float64 {
	if !a.field {
		n, total := 0.0, 0.0
		for i, c := range cnt {
			n += float64(c)
			total += cellPix[i]
		}
		return n / total
	}
	stride := a.w + 1
	in := make([]float64, (a.w+1)*(a.h+1))
	all := make([]float64, (a.w+1)*(a.h+1))
	for y := range a.h {
		ri, ra := 0.0, 0.0
		for x := range a.w {
			ri += float64(cnt[y*a.w+x])
			ra += cellPix[y*a.w+x]
			in[(y+1)*stride+x+1] = in[y*stride+x+1] + ri
			all[(y+1)*stride+x+1] = all[y*stride+x+1] + ra
		}
	}
	box := func(t []float64, x, y int) float64 {
		return t[(y+a.fh)*stride+x+a.fw] - t[y*stride+x+a.fw] - t[(y+a.fh)*stride+x] + t[y*stride+x]
	}
	best := 0.0
	for y := 0; y+a.fh <= a.h; y++ {
		for x := 0; x+a.fw <= a.w; x++ {
			best = max(best, box(in, x, y)/box(all, x, y))
		}
	}
	return best
}

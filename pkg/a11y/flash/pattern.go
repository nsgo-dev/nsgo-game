package flash

// The pattern test follows ITU-R BT.1702-3 (11/2023), Annex 1, Guideline 2 and its Attachment 1, which repeat the Ofcom Guidance Note on Flashing Images and Regular Patterns in Television (Annex 1, paragraphs 5 and 5.1), and XAG 118's spatial pattern failure.
//
// BT.1702 and Ofcom: "Potentially harmful regular patterning may occur if an image contains more than five light and dark pairs of clearly discernible stripes in any orientation", parallel or radial, curved or straight, or "formed by rows of repetitive elements such as polka dots"; "the difference between the luminance of the darker and lighter bars of the pattern will be the same as the difference between the darker and brighter images of a potentially harmful flash", which is GeneralDelta and DarkerLimit in relative luminance. Stationary stripes are limited to 40% of the screen and stripes that "change direction, oscillate, flash, or reverse in contrast" to 25%, and patterns that "obviously flow smoothly across, into, or out of the screen in one direction" are exempt.
//
// XAG 118 fails alternating high-contrast bands over "approximately 20 percent or more" of the screen whether they move or not. Where the sources disagree the stricter rule wins: every pattern that does not flow smoothly in one direction, stationary or changing, is held to Options.Area, not to BT.1702's 40% for stationary stripes. The smooth-flow exemption, which XAG does not contradict, stays.
//
// Motion is judged per patternTile tile of samples: a tile drifts when it matches the frames before and after shifted the same way by under half the stripes' shortest period, as a larger shift cannot be told from a reversal; drifting tiles are left out of the area, and a tile mixing a drifting pattern with a still one is judged. A stripe may be a single sample wide. Regularity, which none of the sources quantifies, is a light-dark period within a factor of patternRegularity of the one before.

import (
	"math"
	"slices"
)

// Pattern thresholds.
const (
	// patternRegularity is how much a light-dark period may differ from the one before it and still continue a regular pattern.
	patternRegularity = 1.5
	// patternMatch is the mean luminance difference under which a frame's pattern matches the next frame's, still or shifted: half a pattern's least contrast.
	patternMatch = GeneralDelta / 2
	// maxPatternShift bounds the per-frame drift, in samples, that the smooth-flow test looks for.
	maxPatternShift = 8
	// patternTile is the side, in samples, of the tiles whose motion is judged on its own, so a still pattern beside a drifting one stays still.
	patternTile = 32
	// patternSamples bounds the pattern samples a tile's motion match compares.
	patternSamples = 128
)

// patFrame is one frame's pattern samples.
type patFrame struct {
	// lum is each sample's relative luminance, mask the samples inside a pattern (nil when none are).
	lum  []float32
	mask []bool
	// pairs is the most light-dark pairs of any run of stripes.
	pairs int
	// shift is the largest per-frame shift that cannot be mistaken for a reversal: under half the pattern's shortest light-dark period.
	shift int
}

// Kinds of pattern motion between two frames.
const (
	moveNone uint8 = iota // no neighbouring frame, or no pattern
	moveStill
	moveDrift
	moveChange
)

// move is how a frame's pattern moved to or from a neighbouring frame.
type move struct {
	kind   uint8
	dx, dy int8
}

// patResult is one frame's pattern verdict.
type patResult struct {
	frame      int
	start, end float64
	area       float64
	pairs      int
	motion     Motion
	drift      bool
	judged     bool
	fail       bool
}

// patternTracker runs the pattern test frame by frame. A frame's verdict needs its motion to the next frame, so the last frame stays pending until Report; a looping analysis also keeps the first frame pending, as its motion from the last frame crosses the seam.
type patternTracker struct {
	g       *geometry
	limit   float64
	viewing Viewing
	loop    bool
	stats   bool

	first    *patFrame
	firstDur float64
	firstOut []move

	prev    *patFrame
	prevIn  []move
	prevIdx int
	prevT   float64
	prevDur float64

	sum   PatternSummary
	fails []patResult
	// areas holds each judged frame's pattern share, by frame, when frame stats are kept.
	areas []float64

	cnt   []int32
	class []Motion
}

func newPatternTracker(g *geometry, o Options) *patternTracker {
	tw, th := tiles(g.patW, g.patH)
	return &patternTracker{g: g, limit: o.Area, viewing: o.Viewing, loop: o.Loop, stats: o.FrameStats, cnt: make([]int32, g.gw*g.gh), class: make([]Motion, tw*th)}
}

// add finds frame i's stripe patterns in its samples, shown from t for dur seconds, matches them against the frame before, and judges that frame.
func (tr *patternTracker) add(i int, t, dur float64, lum []float32) {
	g := tr.g
	cur := &patFrame{lum: lum}
	var period int
	cur.mask, cur.pairs, period = findPatterns(lum, g.patW, g.patH)
	if cur.mask != nil {
		cur.shift = (period+1)/2 - 1
	}
	var in []move
	if prev := tr.prev; prev != nil {
		in = motionOf(prev.lum, cur, g.patW, g.patH)
		out := reversedAll(motionOf(lum, prev, g.patW, g.patH))
		if tr.loop && tr.prevIdx == 0 {
			tr.firstOut = out
		} else {
			tr.commit(&tr.sum, &tr.fails, &tr.areas, tr.judge(tr.prevIdx, tr.prevT, tr.prevDur, prev, tr.prevIn, out))
		}
	} else if tr.loop {
		tr.first, tr.firstDur = cur, dur
	}
	tr.prev, tr.prevIn, tr.prevIdx, tr.prevT, tr.prevDur = cur, in, i, t, dur
}

// judge returns frame idx's verdict from its pattern and its tiles' motion from the frame before and to the frame after.
func (tr *patternTracker) judge(idx int, t, dur float64, f *patFrame, in, out []move) patResult {
	r := patResult{frame: idx, start: t, end: t + dur}
	if f.mask == nil {
		return r
	}
	g := tr.g
	r.pairs, r.motion = f.pairs, MotionStationary
	for k := range tr.class {
		tr.class[k] = motionClass(tileMove(in, k), tileMove(out, k))
		switch tr.class[k] {
		case MotionDrifting:
			r.drift = true
		case MotionChanging:
			r.motion = MotionChanging
		}
	}
	tw, _ := tiles(g.patW, g.patH)
	clear(tr.cnt)
	for y := range g.h {
		py := y / g.patK
		prow, trow, crow := py*g.patW, py/patternTile*tw, g.cellY[y]*g.gw
		for x := range g.w {
			px := x / g.patK
			if f.mask[prow+px] && tr.class[trow+px/patternTile] != MotionDrifting {
				tr.cnt[crow+g.cellX[x]]++
				r.judged = true
			}
		}
	}
	if r.judged {
		r.area = g.meter.measureShare(tr.cnt, g.cellPix)
		r.fail = r.area > tr.limit
	}
	return r
}

// commit records a frame's verdict in sum, fails and areas.
func (tr *patternTracker) commit(sum *PatternSummary, fails *[]patResult, areas *[]float64, r patResult) {
	sum.MaxPairs = max(sum.MaxPairs, r.pairs)
	if r.drift {
		sum.DriftFrames++
	}
	sum.MaxArea = max(sum.MaxArea, r.area)
	if tr.stats {
		if len(*areas) <= r.frame {
			*areas = append(*areas, make([]float64, r.frame+1-len(*areas))...)
		}
		(*areas)[r.frame] = r.area
	}
	if r.fail {
		*fails = append(*fails, r)
	}
}

// report judges the pending frames of an n-frame sequence lasting total seconds, without changing tr, and returns the summary, the failing runs and, when frame stats are kept, each frame's pattern share.
func (tr *patternTracker) report(n int, total float64) (PatternSummary, []Window, []float64) {
	sum := tr.sum
	fails := slices.Clone(tr.fails)
	areas := slices.Clone(tr.areas)
	g := tr.g
	last := tr.prev
	switch {
	case !tr.loop:
		tr.commit(&sum, &fails, &areas, tr.judge(tr.prevIdx, tr.prevT, tr.prevDur, last, tr.prevIn, nil))
	case n == 1:
		// the seam joins the only frame to itself
		tr.commit(&sum, &fails, &areas, tr.judge(0, 0, tr.firstDur, last, motionOf(last.lum, last, g.patW, g.patH), reversedAll(motionOf(last.lum, last, g.patW, g.patH))))
	default:
		// the seam joins the last frame to the first
		tr.commit(&sum, &fails, &areas, tr.judge(0, 0, tr.firstDur, tr.first, motionOf(last.lum, tr.first, g.patW, g.patH), tr.firstOut))
		tr.commit(&sum, &fails, &areas, tr.judge(tr.prevIdx, tr.prevT, tr.prevDur, last, tr.prevIn, reversedAll(motionOf(tr.first.lum, last, g.patW, g.patH))))
	}
	slices.SortFunc(fails, func(a, b patResult) int { return a.frame - b.frame })
	sum.Pass = len(fails) == 0

	var windows []Window
	for _, f := range fails {
		if k := len(windows) - 1; k >= 0 && windows[k].LastFrame == f.frame-1 {
			w := &windows[k]
			w.LastFrame, w.End = f.frame, f.end
			w.Area, w.Pairs = max(w.Area, f.area), max(w.Pairs, f.pairs)
			if f.motion == MotionChanging {
				w.Motion = MotionChanging
			}
			continue
		}
		windows = append(windows, Window{Kind: KindPattern, FirstFrame: f.frame, LastFrame: f.frame, Start: f.start, End: f.end, Area: f.area, Pairs: f.pairs, Motion: f.motion, Viewing: tr.viewing})
	}
	// a looping run across the seam continues into the run at the first frame
	if k := len(windows) - 1; tr.loop && k > 0 && windows[0].FirstFrame == 0 && windows[k].LastFrame == n-1 {
		w, head := windows[k], windows[0]
		w.LastFrame, w.End = head.LastFrame, head.End+total
		w.Area, w.Pairs = max(w.Area, head.Area), max(w.Pairs, head.Pairs)
		if head.Motion == MotionChanging {
			w.Motion = MotionChanging
		}
		windows = append(windows[1:k], w)
	}
	return sum, windows, areas
}

// extreme is a peak or valley along a line of samples, at the first sample of its plateau.
type extreme struct {
	pos int
	v   float32
}

// lineExtremes segments a line into alternating extremes at least GeneralDelta apart, as zigzag does over time.
func lineExtremes(vals []float32, out []extreme) []extreme {
	out = out[:0]
	if len(vals) == 0 {
		return out
	}
	const d = GeneralDelta - eps
	lo, hi := extreme{0, vals[0]}, extreme{0, vals[0]}
	var cur extreme
	dir := 0
	for i, v := range vals[1:] {
		i++
		switch dir {
		case 0:
			switch {
			case float64(v-lo.v) >= d:
				out, dir, cur = append(out, lo), 1, extreme{i, v}
			case float64(hi.v-v) >= d:
				out, dir, cur = append(out, hi), -1, extreme{i, v}
			default:
				if v < lo.v {
					lo = extreme{i, v}
				}
				if v > hi.v {
					hi = extreme{i, v}
				}
			}
		case 1:
			if v > cur.v {
				cur = extreme{i, v}
			} else if float64(cur.v-v) >= d {
				out, dir, cur = append(out, cur), -1, extreme{i, v}
			}
		case -1:
			if v < cur.v {
				cur = extreme{i, v}
			} else if float64(v-cur.v) >= d {
				out, dir, cur = append(out, cur), 1, extreme{i, v}
			}
		}
	}
	if dir != 0 {
		out = append(out, cur)
	}
	return out
}

// lineRuns calls mark for every run of regular stripes at a flash's contrast along a line of n samples with more than five light-dark pairs: the samples [a, b) it covers, its pairs and its shortest light-dark period.
func lineRuns(ex []extreme, n int, mark func(a, b, pairs, period int)) {
	start := 0
	flush := func(end int) { // the run of extremes [start, end]
		cnt := end - start + 1
		if cnt < 2*MinPatternPairs {
			return
		}
		period := math.MaxInt
		for k := start; k+2 <= end; k++ {
			period = min(period, ex[k+2].pos-ex[k].pos)
		}
		// the end stripes' outer edges are unknown: take them as wide as their neighbours
		a := max(ex[start].pos, ex[start+1].pos-(ex[start+2].pos-ex[start+1].pos))
		b := min(n, ex[end].pos+(ex[end].pos-ex[end-1].pos))
		mark(a, b, cnt/2, period)
	}
	for j := 1; j < len(ex); j++ {
		if float64(min(ex[j-1].v, ex[j].v)) >= DarkerLimit {
			flush(j - 1)
			start = j
			continue
		}
		if j-start >= 3 {
			p0, p1 := float64(ex[j-1].pos-ex[j-3].pos), float64(ex[j].pos-ex[j-2].pos)
			if p1 > patternRegularity*p0+eps || p0 > patternRegularity*p1+eps {
				flush(j - 1)
				start = j - 2
			}
		}
	}
	if len(ex) > 0 {
		flush(len(ex) - 1)
	}
}

// findPatterns marks the samples of a w x h frame inside regular stripe patterns, scanning every row and every column: stripes at any angle cross one or the other at no more than 1.4 times their width. It returns the mask (nil when nothing is marked), the most pairs and the shortest period found.
func findPatterns(lum []float32, w, h int) ([]bool, int, int) {
	var mask []bool
	pairs, period := 0, math.MaxInt
	line := make([]float32, max(w, h))
	var ex []extreme
	for y := range h {
		ex = lineExtremes(lum[y*w:(y+1)*w], ex)
		lineRuns(ex, w, func(a, b, p, per int) {
			if mask == nil {
				mask = make([]bool, w*h)
			}
			for x := a; x < b; x++ {
				mask[y*w+x] = true
			}
			pairs, period = max(pairs, p), min(period, per)
		})
	}
	for x := range w {
		for y := range h {
			line[y] = lum[y*w+x]
		}
		ex = lineExtremes(line[:h], ex)
		lineRuns(ex, h, func(a, b, p, per int) {
			if mask == nil {
				mask = make([]bool, w*h)
			}
			for y := a; y < b; y++ {
				mask[y*w+x] = true
			}
			pairs, period = max(pairs, p), min(period, per)
		})
	}
	return mask, pairs, period
}

// shiftDirs are the directions a drift is looked for in: across, down and both diagonals.
var shiftDirs = [4][2]int{{1, 0}, {0, 1}, {1, 1}, {1, -1}}

// tiles returns the number of tiles across and down a w x h frame of samples.
func tiles(w, h int) (int, int) {
	return (w + patternTile - 1) / patternTile, (h + patternTile - 1) / patternTile
}

// motionOf matches each tile of cur's pattern against ref, unmoved and shifted by up to cur.shift samples in each direction, and returns how each moved from ref to cur; nil when cur has no pattern.
func motionOf(ref []float32, cur *patFrame, w, h int) []move {
	if cur.mask == nil {
		return nil
	}
	tw, th := tiles(w, h)
	out := make([]move, tw*th)
	var idx []int
	for t := range out {
		x0, y0 := t%tw*patternTile, t/tw*patternTile
		idx = idx[:0]
		for y := y0; y < min(y0+patternTile, h); y++ {
			for x := x0; x < min(x0+patternTile, w); x++ {
				if cur.mask[y*w+x] {
					idx = append(idx, y*w+x)
				}
			}
		}
		if len(idx) > 0 {
			out[t] = matchShift(ref, cur, idx, w, h)
		}
	}
	return out
}

// matchShift finds how the samples idx of cur moved from ref.
func matchShift(ref []float32, cur *patFrame, idx []int, w, h int) move {
	if step := (len(idx) + patternSamples - 1) / patternSamples; step > 1 {
		// one sample from each run of step, at a hashed offset so the samples do not fall in step with the stripes
		k := 0
		for i := 0; i < len(idx); i += step {
			idx[k] = idx[min(len(idx)-1, i+int(uint32(k)*2654435761>>16)%step)]
			k++
		}
		idx = idx[:k]
	}
	diff := func(dx, dy int) float64 {
		sum, n := 0.0, 0
		for _, i := range idx {
			x, y := i%w-dx, i/w-dy
			if x < 0 || y < 0 || x >= w || y >= h {
				continue
			}
			sum += math.Abs(float64(cur.lum[i] - ref[y*w+x]))
			n++
		}
		if n*2 < len(idx) {
			return math.Inf(1)
		}
		return sum / float64(n)
	}
	// the closest match wins, unmoved on a tie, so a slow drift of wide stripes is not taken for still
	best, bx, by := diff(0, 0), 0, 0
	if best == 0 {
		return move{kind: moveStill}
	}
	for d := 1; d <= min(cur.shift, maxPatternShift); d++ {
		for _, dir := range shiftDirs {
			for _, s := range [2]int{d, -d} {
				if e := diff(dir[0]*s, dir[1]*s); e < best {
					best, bx, by = e, dir[0]*s, dir[1]*s
				}
			}
		}
	}
	switch {
	case best > patternMatch+eps:
		return move{kind: moveChange}
	case bx == 0 && by == 0:
		return move{kind: moveStill}
	}
	return move{kind: moveDrift, dx: int8(bx), dy: int8(by)}
}

// reversedAll reverses every move.
func reversedAll(ms []move) []move {
	for i := range ms {
		ms[i] = move{kind: ms[i].kind, dx: -ms[i].dx, dy: -ms[i].dy}
	}
	return ms
}

// tileMove is ms's move for tile t, or no move when there is none.
func tileMove(ms []move, t int) move {
	if ms == nil {
		return move{}
	}
	return ms[t]
}

// motionClass judges a tile of a frame's pattern by its motion from the frame before and to the frame after: drifting when every motion it has is a drift and both point the same way, stationary when every one is still, and changing otherwise.
func motionClass(in, out move) Motion {
	switch {
	case in.kind == moveNone && out.kind == moveNone:
		return MotionStationary
	case (in.kind == moveDrift || in.kind == moveNone) && (out.kind == moveDrift || out.kind == moveNone):
		if in.kind == moveNone || out.kind == moveNone || int(in.dx)*int(out.dx)+int(in.dy)*int(out.dy) > 0 {
			return MotionDrifting
		}
	case (in.kind == moveStill || in.kind == moveNone) && (out.kind == moveStill || out.kind == moveNone):
		return MotionStationary
	}
	return MotionChanging
}

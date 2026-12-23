package procgen

import (
	"fmt"
	"math"

	"github.com/nsgo-dev/nsgo-game/internal/detmath"
	"github.com/nsgo-dev/nsgo-game/pkg/random"
)

// poissonTileSpan is the side of a poisson tile in multiples of minDistance. Tiles are anchored at the world origin, so the tiling, and every point it holds, is the same whichever area or cell asks for it.
const poissonTileSpan = 4

// rect is a half-open area [minX, maxX) × [minY, maxY); its bounds may be infinite.
type rect struct {
	minX, minY, maxX, maxY float64
}

var everywhere = rect{math.Inf(-1), math.Inf(-1), math.Inf(1), math.Inf(1)}

func cellRect(c PlacementCell) rect { return rect{c.MinX, c.MinY, c.MaxX, c.MaxY} }

func (r rect) contains(x, y float64) bool {
	return x >= r.minX && x < r.maxX && y >= r.minY && y < r.maxY
}

func (r rect) empty() bool { return !(r.minX < r.maxX && r.minY < r.maxY) }

// grow widens r by m on every side, plus a sliver so a point at exactly m from r, which a distance filter's inclusive maxDistance still reaches, falls inside it.
func (r rect) grow(m float64) rect {
	if m <= 0 {
		return r
	}
	m += 1e-6 * max(1, m)
	return rect{r.minX - m, r.minY - m, r.maxX + m, r.maxY + m}
}

func (r rect) intersect(o rect) rect {
	return rect{max(r.minX, o.minX), max(r.minY, o.minY), min(r.maxX, o.maxX), min(r.maxY, o.maxY)}
}

// stepPlan is what run decides about a step before running it.
type stepPlan struct {
	// seamless is set when every point of the step is a function of the world alone: it is sampled at a world anchor that names it (its key) and draws its randomness from a stream forked by that key, so Points and every PointsForCell run agree on it. A sampler is seamless unless it is a shape sampler, a surface sampler with foliageSeed or keeps count points, and a filter is seamless when every step it reads (its input, and a distanceTo filter's to) is.
	seamless bool
	// anchored is set when the step's points come from a seamless sampler, which samples beyond the cell in a PointsForCell run, so a spawning step crops its points to the cell. It differs from seamless only for a distanceTo filter whose to step is not seamless.
	anchored bool
	// windowed is set when Points crops the step's points to its area: an anchored step whose points come from a grid or poisson sampler.
	windowed bool
	// margin is how far beyond the cell (or Points' area) the step's points must be right so the spawning steps' points inside it are: the reach of the distance filters downstream plus the jitter of the steps on the way, including the step's own.
	margin float64
}

// planPlacement decides each step's stepPlan. It walks the steps backward to grow each step's margin by what the steps reading it need: a filter needs its input right as far out as its own points after jitter, and a distanceTo filter needs its to set right a further max(minDistance, maxDistance).
func planPlacement(steps []PlacementStep) []stepPlan {
	plans := make([]stepPlan, len(steps))
	index := make(map[string]int, len(steps))
	for i := range steps {
		s := &steps[i]
		index[s.ID] = i
		switch {
		case s.Sampler == SamplerShape:
		case s.Sampler == SamplerSurface && s.FoliageSeed != nil:
			// world3d.FoliageCandidates names no anchor for its candidates, so a foliage surface step samples each cell on its own like a shape step.
		case s.Sampler != "":
			plans[i].seamless = s.Count == 0
			plans[i].anchored = plans[i].seamless
			plans[i].windowed = plans[i].seamless && (s.Sampler == SamplerGrid || s.Sampler == SamplerPoisson)
		default:
			in := plans[index[s.Input]]
			plans[i].seamless = in.seamless && (s.Filter != FilterDistanceTo || plans[index[s.To]].seamless)
			plans[i].anchored = in.anchored
			plans[i].windowed = in.windowed
		}
	}
	need := make([]float64, len(steps))
	for i := len(steps) - 1; i >= 0; i-- {
		s := &steps[i]
		m := need[i] + s.Jitter
		plans[i].margin = m
		if s.Filter == "" {
			continue
		}
		in := index[s.Input]
		need[in] = max(need[in], m)
		if s.Filter == FilterDistanceTo {
			to := index[s.To]
			need[to] = max(need[to], m+max(s.MinDistance, s.MaxDistance))
		}
	}
	return plans
}

// pointDraws hands out the stream a point draws a purpose's random numbers from: seq itself, in point order, for a point without a key, or a child of seq forked by the point's key, so a seamless point draws the same numbers in every run that holds it.
type pointDraws struct {
	seq *random.Stream
}

func (d pointDraws) of(pt *placed) *random.Stream {
	if pt.key == "" {
		return d.seq
	}
	return d.seq.Fork(pt.key)
}

// poissonTiler fills the plane, clipped to domain, with a Poisson disk pattern of spacing d built tile by tile on a world-anchored grid of square tiles, so any area asks for the same points.
//
// Tiles fall into four phases by the parity of their coordinates, and a tile is filled with Bridson's algorithm after its neighbours of lower phase, keeping clear of their points and growing from those near its border. Two tiles of one phase are a whole tile apart, at least poissonTileSpan × d, so they never constrain each other, and a tile depends on tiles at most three away.
type poissonTiler struct {
	stream *random.Stream
	d      float64
	size   float64
	domain rect
	tiles  map[[2]int][]placed
}

func newPoissonTiler(stream *random.Stream, d float64, domain rect) *poissonTiler {
	return &poissonTiler{stream: stream, d: d, size: d * poissonTileSpan, domain: domain, tiles: make(map[[2]int][]placed)}
}

// tileRange returns the tiles whose span holds part of [lo, hi).
func (t *poissonTiler) tileRange(lo, hi float64) (int, int) {
	return int(math.Floor(lo / t.size)), int(math.Floor(math.Nextafter(hi, math.Inf(-1)) / t.size))
}

// points returns the pattern's points inside r, ordered by Y and then X. r must be bounded.
func (t *poissonTiler) points(r rect) []placed {
	r = r.intersect(t.domain)
	if r.empty() {
		return nil
	}
	tx0, tx1 := t.tileRange(r.minX, r.maxX)
	ty0, ty1 := t.tileRange(r.minY, r.maxY)
	var pts []placed
	for ty := ty0; ty <= ty1; ty++ {
		for tx := tx0; tx <= tx1; tx++ {
			for _, pt := range t.tile(tx, ty) {
				if r.contains(pt.x, pt.y) {
					pts = append(pts, pt)
				}
			}
		}
	}
	sortPlaced(pts)
	return pts
}

func tilePhase(tx, ty int) int { return tx&1 | (ty&1)<<1 }

// tile returns the points of tile (tx, ty), keyed "tx,ty-k" in the order the tile placed them, filling it first when no earlier call has.
func (t *poissonTiler) tile(tx, ty int) []placed {
	k := [2]int{tx, ty}
	if pts, ok := t.tiles[k]; ok {
		return pts
	}
	b := rect{float64(tx) * t.size, float64(ty) * t.size, float64(tx+1) * t.size, float64(ty+1) * t.size}.intersect(t.domain)
	if b.empty() {
		t.tiles[k] = nil
		return nil
	}
	d := t.d
	grid := newPointHash(d)
	// bases holds the points candidates grow from: the tile's own points, and the lower-phase neighbours' points close enough to the tile to grow into it.
	var bases []placed
	near := b.grow(2 * d)
	phase := tilePhase(tx, ty)
	for dy := -1; dy <= 1; dy++ {
		for dx := -1; dx <= 1; dx++ {
			if (dx == 0 && dy == 0) || tilePhase(tx+dx, ty+dy) >= phase {
				continue
			}
			for _, q := range t.tile(tx+dx, ty+dy) {
				grid.add(q)
				if near.contains(q.x, q.y) {
					bases = append(bases, q)
				}
			}
		}
	}
	stream := t.stream.Fork(fmt.Sprintf("tile %d,%d", tx, ty))
	var pts []placed
	first := newPlaced(stream.Range(b.minX, b.maxX), stream.Range(b.minY, b.maxY))
	if !grid.within(first.x, first.y, d, false) {
		grid.add(first)
		pts = append(pts, first)
		bases = append([]placed{first}, bases...)
	}
	active := make([]int, len(bases))
	for i := range active {
		active[i] = i
	}
	for len(active) > 0 {
		ai := stream.Intn(len(active))
		base := bases[active[ai]]
		found := false
		for range poissonAttempts {
			ux, uy := stream.OnCircle()
			r := stream.Range(d, 2*d)
			x := detmath.MulAdd64(ux, r, base.x)
			y := detmath.MulAdd64(uy, r, base.y)
			if !b.contains(x, y) || grid.within(x, y, d, false) {
				continue
			}
			pt := newPlaced(x, y)
			grid.add(pt)
			pts = append(pts, pt)
			active = append(active, len(bases))
			bases = append(bases, pt)
			found = true
			break
		}
		if !found {
			active[ai] = active[len(active)-1]
			active = active[:len(active)-1]
		}
	}
	for i := range pts {
		pts[i].key = fmt.Sprintf("%d,%d-%d", tx, ty, i)
	}
	t.tiles[k] = pts
	return pts
}

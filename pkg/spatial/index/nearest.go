package index

import (
	"math"
	"sort"

	"github.com/nsgo-dev/nsgo-game/internal/detmath"
)

const (
	// minRingCell and maxRingCell keep float64(cell) exact (well below 2^53)
	// and far away from the clamped cell boundaries.
	minRingCell = -(1 << 50)
	maxRingCell = 1 << 50
)

type nearestCandidate struct {
	squared float64
	order   uint64
	index   int32
}

func (c nearestCandidate) precedes(other nearestCandidate) bool {
	return c.squared < other.squared || c.squared == other.squared && c.order < other.order
}

type nearestSearch[ID comparable] struct {
	x, y     float64
	limit    float64
	size     int
	accept   func(ID) bool
	hits     []nearestCandidate
	first    nearestCandidate
	hasFirst bool
}

func (s *nearestSearch[ID]) maxSquared() float64 {
	if s.hasFirst {
		return s.first.squared
	}
	if len(s.hits) == s.size {
		return s.hits[len(s.hits)-1].squared
	}
	return s.limit
}

func (s *nearestSearch[ID]) boundsDistanceSquared(b Bounds) float64 {
	dx := max(b.Origin.X-s.x, s.x-(b.Origin.X+b.Size.Width), 0)
	dy := max(b.Origin.Y-s.y, s.y-(b.Origin.Y+b.Size.Height), 0)
	return detmath.MulAdd64(dx, dx, float64(dy*dy))
}

func (s *nearestSearch[ID]) consider(index int32, order uint64, id ID, bounds Bounds) {
	candidate := nearestCandidate{s.boundsDistanceSquared(bounds), order, index}
	if candidate.squared > s.limit {
		return
	}
	if s.size == 1 {
		if (!s.hasFirst || candidate.precedes(s.first)) && (s.accept == nil || s.accept(id)) {
			s.first = candidate
			s.hasFirst = true
		}
		return
	}
	if len(s.hits) == s.size && !candidate.precedes(s.hits[len(s.hits)-1]) {
		return
	}
	if s.accept != nil && !s.accept(id) {
		return
	}
	i := sort.Search(len(s.hits), func(i int) bool { return candidate.precedes(s.hits[i]) })
	if len(s.hits) < s.size {
		s.hits = append(s.hits, nearestCandidate{})
	}
	copy(s.hits[i+1:], s.hits[i:])
	s.hits[i] = candidate
}

func validNearestQuery(p Point, maxDist float64, k, count int) bool {
	return k > 0 && count > 0 && maxDist >= 0 && isFinitePoint(p)
}

// Nearest returns the closest accepted ID and its distance to p, measured to
// the entry's bounds. Equal distances favor earlier insertions. A nil accept
// accepts every ID. maxDist is inclusive and may be +Inf. The second return
// value is zero when no entry matches. accept must not access this index.
func (sh *Hash[ID]) Nearest(p Point, maxDist float64, accept func(ID) bool) (ID, float64, bool) {
	if validNearestQuery(p, maxDist, 1, sh.count) {
		s := nearestSearch[ID]{x: p.X, y: p.Y, limit: maxDist * maxDist, size: 1, accept: accept}
		sh.searchNearest(&s)
		if s.hasFirst {
			return sh.entries[s.first.index].id, math.Sqrt(s.first.squared), true
		}
	}
	var zero ID
	return zero, 0, false
}

// KNearest appends up to k accepted IDs ordered by distance to p, with ties
// in insertion order. The distance and filter rules are those of Nearest.
// Reuse out and call with the same k to avoid allocations after warming up.
func (sh *Hash[ID]) KNearest(p Point, k int, maxDist float64, accept func(ID) bool, out []ID) []ID {
	if !validNearestQuery(p, maxDist, k, sh.count) {
		return out
	}
	s := nearestSearch[ID]{x: p.X, y: p.Y, limit: maxDist * maxDist, size: min(k, sh.count), accept: accept, hits: sh.nearestScratch[:0]}
	sh.searchNearest(&s)
	if s.hasFirst {
		return append(out, sh.entries[s.first.index].id)
	}
	sh.nearestScratch = s.hits[:0]
	for _, hit := range s.hits {
		out = append(out, sh.entries[hit.index].id)
	}
	return out
}

func (sh *Hash[ID]) searchNearest(s *nearestSearch[ID]) {
	cellSize := sh.cellSize
	x, y := math.Floor(s.x/cellSize), math.Floor(s.y/cellSize)
	gen := sh.nextQueryVisit()
	if x > minRingCell && x < maxRingCell && y > minRingCell && y < maxRingCell {
		cx, cy := int64(x), int64(y)
		sh.searchNearestCell(cx, cy, gen, s)
		for ring := int64(0); ; ring++ {
			left, right := cx-ring, cx+ring
			top, bottom := cy-ring, cy+ring
			edge := min(
				s.x-math.Nextafter(float64(float64(left)*cellSize), math.Inf(1)),
				math.Nextafter(float64(float64(right+1)*cellSize), math.Inf(-1))-s.x,
				s.y-math.Nextafter(float64(float64(top)*cellSize), math.Inf(1)),
				math.Nextafter(float64(float64(bottom+1)*cellSize), math.Inf(-1))-s.y,
			)
			edge = math.Nextafter(edge, 0)
			if edge > 0 && edge*edge > s.maxSquared() {
				return
			}
			// Once the next ring would cost more lookups than scanning the
			// entries, finish the query directly. Clamped boundary cells
			// also need a scan because they cover an unbounded area.
			nextSide := 2*ring + 3
			if nextSide*nextSide > int64(sh.count) || left-1 <= minRingCell || right+1 >= maxRingCell || top-1 <= minRingCell || bottom+1 >= maxRingCell {
				break
			}
			for x := left - 1; x <= right+1; x++ {
				sh.searchNearestCell(x, top-1, gen, s)
				sh.searchNearestCell(x, bottom+1, gen, s)
			}
			for y := top; y <= bottom; y++ {
				sh.searchNearestCell(left-1, y, gen, s)
				sh.searchNearestCell(right+1, y, gen, s)
			}
		}
	}
	for i := range sh.entries {
		e := &sh.entries[i]
		if e.alive && !e.empty && e.queryVisit != gen {
			s.consider(int32(i), e.order, e.id, e.bounds)
		}
	}
}

func (sh *Hash[ID]) searchNearestCell(x, y int64, gen uint64, s *nearestSearch[ID]) {
	if bucket, ok := sh.cellToBucket[cellKey{x, y}]; ok {
		for _, i := range sh.buckets[bucket] {
			e := &sh.entries[i]
			if e.queryVisit != gen {
				e.queryVisit = gen
				s.consider(i, e.order, e.id, e.bounds)
			}
		}
	}
}

// Nearest returns the closest accepted ID and its distance to p. Its bounds,
// tie-breaking, and filter rules are the same as Hash.Nearest.
func (qt *Quadtree[ID]) Nearest(p Point, maxDist float64, accept func(ID) bool) (ID, float64, bool) {
	if validNearestQuery(p, maxDist, 1, qt.count) {
		s := nearestSearch[ID]{x: p.X, y: p.Y, limit: maxDist * maxDist, size: 1, accept: accept}
		qt.searchNearestNode(0, &s)
		if s.hasFirst {
			return qt.entries[s.first.index].id, math.Sqrt(s.first.squared), true
		}
	}
	var zero ID
	return zero, 0, false
}

// KNearest appends up to k accepted IDs ordered by distance to p, with ties
// in insertion order. The distance and filter rules are those of Nearest.
// Reuse out and call with the same k to avoid allocations after warming up.
func (qt *Quadtree[ID]) KNearest(p Point, k int, maxDist float64, accept func(ID) bool, out []ID) []ID {
	if !validNearestQuery(p, maxDist, k, qt.count) {
		return out
	}
	s := nearestSearch[ID]{x: p.X, y: p.Y, limit: maxDist * maxDist, size: min(k, qt.count), accept: accept, hits: qt.nearestScratch[:0]}
	qt.searchNearestNode(0, &s)
	if s.hasFirst {
		return append(out, qt.entries[s.first.index].id)
	}
	qt.nearestScratch = s.hits[:0]
	for _, hit := range s.hits {
		out = append(out, qt.entries[hit.index].id)
	}
	return out
}

func (qt *Quadtree[ID]) searchNearestNode(nodeIdx int32, s *nearestSearch[ID]) {
	n := &qt.nodes[nodeIdx]
	// A root item may lie outside the world. Only descendants can be
	// excluded using a quadrant's bounds.
	for _, i := range n.items {
		e := &qt.entries[i]
		s.consider(i, e.order, e.id, e.bounds)
	}
	if !n.divided {
		return
	}
	var children [4]nearestCandidate
	for i, child := range n.children {
		c := nearestCandidate{squared: s.boundsDistanceSquared(qt.nodes[child].bounds), index: child}
		j := i
		for j > 0 && c.squared < children[j-1].squared {
			children[j] = children[j-1]
			j--
		}
		children[j] = c
	}
	for _, child := range children {
		if child.squared > s.maxSquared() {
			break
		}
		qt.searchNearestNode(child.index, s)
	}
}

package csg

import (
	"cmp"
	"fmt"
	"math"
	"slices"
)

// triangulateWithHoles triangulates the region inside the CCW outline pts and outside every CW hole in holes. It returns the points the triangles index, the outline's followed by each hole's in order. Without holes the result is triangulate2D's.
func triangulateWithHoles(pts []v2, holes [][]v2) ([]v2, [][3]int, error) {
	if len(holes) == 0 {
		tris, err := triangulate2D(pts)
		return pts, tris, err
	}
	all := slices.Clone(pts)
	starts := make([]int, len(holes))
	for h, ring := range holes {
		starts[h] = len(all)
		all = append(all, ring...)
	}
	seq := make([]int, len(pts))
	for i := range seq {
		seq[i] = i
	}
	// Each hole's rightmost vertex.
	right := make([]int, len(holes))
	for h, ring := range holes {
		best := 0
		for i, p := range ring {
			if p.x > ring[best].x || (p.x == ring[best].x && p.y < ring[best].y) {
				best = i
			}
		}
		right[h] = best
	}
	// Bridging the hole that reaches furthest right first keeps every later bridge from crossing an unmerged hole: the ray from a hole's rightmost vertex only meets edges already merged.
	order := make([]int, len(holes))
	for h := range order {
		order[h] = h
	}
	slices.SortStableFunc(order, func(a, b int) int {
		return cmp.Compare(holes[b][right[b]].x, holes[a][right[a]].x)
	})
	for _, h := range order {
		m := starts[h] + right[h]
		at, ok := bridgeVertex(all, seq, m)
		if !ok {
			return nil, nil, fmt.Errorf("%w: polygon hole %d cannot be joined to the outline", ErrInvalidInput, h)
		}
		ring := make([]int, 0, len(holes[h])+2)
		for i := range len(holes[h]) {
			ring = append(ring, starts[h]+(right[h]+i)%len(holes[h]))
		}
		ring = append(ring, m, seq[at])
		seq = slices.Insert(seq, at+1, ring...)
	}
	tris, err := earClip(all, seq)
	return all, tris, err
}

// bridgeVertex returns the position in seq, the merged CCW boundary, of a vertex that the hole vertex m can join with a segment crossing no boundary edge. It casts a ray from m along +X, takes the nearest boundary edge it meets, and picks that edge's right endpoint unless a reflex vertex inside the triangle between m, the hit point and that endpoint blocks the view, in which case it picks the reflex vertex closest in angle to the ray (Eberly, "Triangulation by Ear Clipping"). It reports false when the ray meets no edge, which only rounding can cause for a hole strictly inside the boundary.
func bridgeVertex(all []v2, seq []int, m int) (int, bool) {
	mp := all[m]
	n := len(seq)
	hitX := math.Inf(1)
	hitEdge := -1
	for k := range n {
		a, b := all[seq[k]], all[seq[(k+1)%n]]
		if a.y == b.y || mp.y < min(a.y, b.y) || mp.y > max(a.y, b.y) {
			continue
		}
		x := a.x + (mp.y-a.y)*(b.x-a.x)/(b.y-a.y)
		if x < mp.x || x >= hitX {
			continue
		}
		hitX, hitEdge = x, k
	}
	if hitEdge < 0 {
		return 0, false
	}
	a, b := all[seq[hitEdge]], all[seq[(hitEdge+1)%n]]
	var p int
	switch {
	case a.y == mp.y && a.x == hitX:
		return positionFacing(all, seq, seq[hitEdge], mp), true
	case b.y == mp.y && b.x == hitX:
		return positionFacing(all, seq, seq[(hitEdge+1)%n], mp), true
	case a.x > b.x:
		p = seq[hitEdge]
	default:
		p = seq[(hitEdge+1)%n]
	}
	hit := v2{hitX, mp.y}
	pp := all[p]
	best := p
	bestTan, bestDist := math.Inf(1), math.Inf(1)
	for k := range n {
		r := seq[k]
		if r == p {
			continue
		}
		rp := all[r]
		if cross2D(all[seq[(k+n-1)%n]], rp, all[seq[(k+1)%n]]) >= 0 || !inTriangle(rp, mp, hit, pp) {
			continue
		}
		dx, dy := rp.x-mp.x, math.Abs(rp.y-mp.y)
		if dx <= 0 {
			continue
		}
		tan := dy / dx
		dist := dx*dx + dy*dy
		if tan < bestTan || (tan == bestTan && dist < bestDist) {
			best, bestTan, bestDist = r, tan, dist
		}
	}
	return positionFacing(all, seq, best, mp), true
}

// positionFacing returns the position in seq of vertex v whose interior angle contains the direction to m. A vertex where an earlier bridge left appears in seq more than once, and only one of its positions can take a new bridge without crossing that one.
func positionFacing(all []v2, seq []int, v int, m v2) int {
	n := len(seq)
	first := -1
	for k, s := range seq {
		if s != v {
			continue
		}
		if first < 0 {
			first = k
		}
		prev, cur, next := all[seq[(k+n-1)%n]], all[s], all[seq[(k+1)%n]]
		var inside bool
		if cross2D(prev, cur, next) >= 0 {
			inside = cross2D(prev, cur, m) >= 0 && cross2D(cur, next, m) >= 0
		} else {
			inside = cross2D(prev, cur, m) >= 0 || cross2D(cur, next, m) >= 0
		}
		if inside {
			return k
		}
	}
	return first
}

// inTriangle reports whether p lies inside or on the triangle a, b, c of either winding.
func inTriangle(p, a, b, c v2) bool {
	d1, d2, d3 := cross2D(a, b, p), cross2D(b, c, p), cross2D(c, a, p)
	return !((d1 < 0 || d2 < 0 || d3 < 0) && (d1 > 0 || d2 > 0 || d3 > 0))
}

// loopPerimeters returns perimeterCoords for each loop.
func loopPerimeters(loops [][]v2) [][]float64 {
	out := make([][]float64, len(loops))
	for i, l := range loops {
		out[i] = perimeterCoords(l)
	}
	return out
}

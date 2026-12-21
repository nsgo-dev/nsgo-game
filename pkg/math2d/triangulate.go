package math2d

import (
	"cmp"
	"errors"
	"fmt"
	"math"
	"slices"
)

type triPt struct{ x, y float64 }

// TriangulatePolygon triangulates a simple 2D polygon outer with optional inner holes
// using rightmost-vertex visibility hole bridging and ear clipping.
//
// Input contours may have either winding order and may optionally repeat their first
// vertex at the end; outer is normalized counter-clockwise and each hole clockwise
// after dropping consecutive duplicates. The returned vertices slice holds the
// normalized outer vertices followed by each normalized hole's vertices, and every
// triangle [a, b, c] indexes vertices in counter-clockwise winding order.
//
// All intermediate arithmetic avoids fused multiply-add so results are deterministic
// across arm64 and amd64.
func TriangulatePolygon(outer []Vec2, holes [][]Vec2) (vertices []Vec2, triangles [][3]int, err error) {
	normOuter, err := normalizeContour(outer, true, "polygon")
	if err != nil {
		return nil, nil, err
	}
	if len(holes) == 0 {
		tris, err := triangulateSimple2D(normOuter)
		if err != nil {
			return nil, nil, err
		}
		return triPtsToVec2(normOuter), tris, nil
	}

	normHoles := make([][]triPt, 0, len(holes))
	total := len(normOuter)
	for i, h := range holes {
		nh, herr := normalizeContour(h, false, fmt.Sprintf("polygon hole %d", i))
		if herr != nil {
			return nil, nil, herr
		}
		if triPolygonsTouchOrCross(nh, normOuter) {
			return nil, nil, fmt.Errorf("math2d: polygon hole %d crosses or touches the outline", i)
		}
		if !triPointInPolygon(nh[0], normOuter) {
			return nil, nil, fmt.Errorf("math2d: polygon hole %d lies outside the outline", i)
		}
		for prevIdx, prev := range normHoles {
			if triPolygonsTouchOrCross(nh, prev) {
				return nil, nil, fmt.Errorf("math2d: polygon hole %d crosses or touches hole %d", i, prevIdx)
			}
			if triPointInPolygon(nh[0], prev) {
				return nil, nil, fmt.Errorf("math2d: polygon hole %d lies inside hole %d", i, prevIdx)
			}
			if triPointInPolygon(prev[0], nh) {
				return nil, nil, fmt.Errorf("math2d: polygon hole %d encloses hole %d", i, prevIdx)
			}
		}
		normHoles = append(normHoles, nh)
		total += len(nh)
	}

	allPts := make([]triPt, 0, total)
	allPts = append(allPts, normOuter...)

	type holeMeta struct {
		start  int
		length int
		mLocal int
		mPt    triPt
		order  int
	}
	metas := make([]holeMeta, len(normHoles))
	for hi, h := range normHoles {
		start := len(allPts)
		allPts = append(allPts, h...)
		mLocal := 0
		for i := 1; i < len(h); i++ {
			if h[i].x > h[mLocal].x || (h[i].x == h[mLocal].x && h[i].y > h[mLocal].y) {
				mLocal = i
			}
		}
		metas[hi] = holeMeta{
			start:  start,
			length: len(h),
			mLocal: mLocal,
			mPt:    h[mLocal],
			order:  hi,
		}
	}

	// Process holes from rightmost to leftmost so each bridge's +X ray never crosses an unprocessed hole.
	slices.SortFunc(metas, func(a, b holeMeta) int {
		if c := cmp.Compare(b.mPt.x, a.mPt.x); c != 0 {
			return c
		}
		if c := cmp.Compare(b.mPt.y, a.mPt.y); c != 0 {
			return c
		}
		return cmp.Compare(a.order, b.order)
	})

	ring := make([]int, len(normOuter))
	for i := range normOuter {
		ring[i] = i
	}
	for _, hm := range metas {
		bridgePos, ok := findHoleBridge2D(allPts, ring, hm.mPt)
		if !ok {
			return nil, nil, fmt.Errorf("math2d: polygon hole %d could not be bridged to outline", hm.order)
		}
		// Splice ... -> P -> M -> hole[(mLocal+1)%k] -> ... -> hole[(mLocal+k-1)%k] -> M -> P -> ...
		pIdx := ring[bridgePos]
		mIdx := hm.start + hm.mLocal
		splice := make([]int, 0, hm.length+2)
		splice = append(splice, mIdx)
		for step := 1; step < hm.length; step++ {
			splice = append(splice, hm.start+(hm.mLocal+step)%hm.length)
		}
		splice = append(splice, mIdx, pIdx)
		ring = slices.Insert(ring, bridgePos+1, splice...)
	}

	tris, err := triangulateBridgedRing2D(allPts, ring)
	if err != nil {
		return nil, nil, err
	}
	return triPtsToVec2(allPts), tris, nil
}

func triPtsToVec2(pts []triPt) []Vec2 {
	out := make([]Vec2, len(pts))
	for i, p := range pts {
		out[i] = Vec2{X: float32(p.x), Y: float32(p.y)}
	}
	return out
}

func normalizeContour(in []Vec2, wantCCW bool, label string) ([]triPt, error) {
	if len(in) < 3 {
		return nil, fmt.Errorf("math2d: %s requires at least 3 points", label)
	}
	pts := make([]triPt, 0, len(in))
	for i, v := range in {
		if !isFinite32(v.X) || !isFinite32(v.Y) {
			return nil, fmt.Errorf("math2d: %s point %d is not finite", label, i)
		}
		p := triPt{x: float64(v.X), y: float64(v.Y)}
		if len(pts) > 0 {
			dx := p.x - pts[len(pts)-1].x
			dy := p.y - pts[len(pts)-1].y
			if float64(dx*dx)+float64(dy*dy) <= 1e-12 {
				continue
			}
		}
		pts = append(pts, p)
	}
	for len(pts) >= 2 {
		dx := pts[0].x - pts[len(pts)-1].x
		dy := pts[0].y - pts[len(pts)-1].y
		if float64(dx*dx)+float64(dy*dy) <= 1e-12 {
			pts = pts[:len(pts)-1]
		} else {
			break
		}
	}
	if len(pts) < 3 {
		return nil, fmt.Errorf("math2d: %s has fewer than 3 distinct points", label)
	}
	var area2 float64
	for i := range pts {
		j := (i + 1) % len(pts)
		area2 += float64(pts[i].x*pts[j].y) - float64(pts[j].x*pts[i].y)
	}
	if math.IsNaN(area2) || math.IsInf(area2, 0) || math.Abs(area2) <= 1e-10 {
		return nil, fmt.Errorf("math2d: %s has zero area", label)
	}
	if (wantCCW && area2 < 0) || (!wantCCW && area2 > 0) {
		slices.Reverse(pts)
	}
	return pts, nil
}

func triCross2D(a, b, c triPt) float64 {
	return float64((b.x-a.x)*(c.y-a.y)) - float64((b.y-a.y)*(c.x-a.x))
}

const (
	triTouchEps   = 1e-9
	triTouchEpsSq = triTouchEps * triTouchEps
)

func triPointToSegmentDistSq(p, a, b triPt) float64 {
	dx := b.x - a.x
	dy := b.y - a.y
	lenSq := float64(dx*dx) + float64(dy*dy)
	if lenSq == 0 || math.IsNaN(lenSq) || math.IsInf(lenSq, 0) {
		ex := p.x - a.x
		ey := p.y - a.y
		return float64(ex*ex) + float64(ey*ey)
	}
	t := (float64((p.x-a.x)*dx) + float64((p.y-a.y)*dy)) / lenSq
	t = clamp64(t, 0, 1)
	px := a.x + float64(t*dx)
	py := a.y + float64(t*dy)
	ex := p.x - px
	ey := p.y - py
	return float64(ex*ex) + float64(ey*ey)
}

func triSegmentsTouchOrCross(a, b, c, d triPt) bool {
	if max(a.x, b.x) < min(c.x, d.x)-triTouchEps || max(c.x, d.x) < min(a.x, b.x)-triTouchEps ||
		max(a.y, b.y) < min(c.y, d.y)-triTouchEps || max(c.y, d.y) < min(a.y, b.y)-triTouchEps {
		return false
	}
	d1 := triCross2D(a, b, c)
	d2 := triCross2D(a, b, d)
	d3 := triCross2D(c, d, a)
	d4 := triCross2D(c, d, b)
	if ((d1 > 0 && d2 < 0) || (d1 < 0 && d2 > 0)) &&
		((d3 > 0 && d4 < 0) || (d3 < 0 && d4 > 0)) {
		return true
	}
	return triPointToSegmentDistSq(c, a, b) <= triTouchEpsSq ||
		triPointToSegmentDistSq(d, a, b) <= triTouchEpsSq ||
		triPointToSegmentDistSq(a, c, d) <= triTouchEpsSq ||
		triPointToSegmentDistSq(b, c, d) <= triTouchEpsSq
}

func triPolygonsTouchOrCross(a, b []triPt) bool {
	for i := range a {
		a0, a1 := a[i], a[(i+1)%len(a)]
		for j := range b {
			b0, b1 := b[j], b[(j+1)%len(b)]
			if triSegmentsTouchOrCross(a0, a1, b0, b1) {
				return true
			}
		}
	}
	return false
}

// triPointInPolygon reports whether p lies strictly inside the simple polygon poly
// (callers verify separately that polygons do not touch or cross).
func triPointInPolygon(p triPt, poly []triPt) bool {
	inside := false
	n := len(poly)
	for i := range n {
		a := poly[i]
		b := poly[(i+1)%n]
		if (a.y > p.y) != (b.y > p.y) {
			var xIntersect float64
			switch p.y {
			case a.y:
				xIntersect = a.x
			case b.y:
				xIntersect = b.x
			default:
				xIntersect = a.x + float64((p.y-a.y)*(b.x-a.x))/(b.y-a.y)
			}
			if p.x < xIntersect {
				inside = !inside
			}
		}
	}
	return inside
}

func triPointInTriEps(p, a, b, c triPt) bool {
	const eps = -1e-9
	return triCross2D(a, b, p) >= eps && triCross2D(b, c, p) >= eps && triCross2D(c, a, p) >= eps
}

func triPointInTriClosed(p, a, b, c triPt) bool {
	return triCross2D(a, b, p) >= 0 && triCross2D(b, c, p) >= 0 && triCross2D(c, a, p) >= 0
}

func triPointInTriStrict(p, a, b, c triPt) bool {
	return triCross2D(a, b, p) > 0 && triCross2D(b, c, p) > 0 && triCross2D(c, a, p) > 0
}

func triInCone(prev, curr, next, target triPt) bool {
	if triCross2D(prev, curr, next) >= 0 {
		return triCross2D(prev, curr, target) > 0 && triCross2D(curr, next, target) > 0
	}
	return triCross2D(prev, curr, target) > 0 || triCross2D(curr, next, target) > 0
}

func triangulateSimple2D(pts []triPt) ([][3]int, error) {
	n := len(pts)
	if n < 3 {
		return nil, errors.New("math2d: cannot triangulate fewer than 3 points")
	}
	if n == 3 {
		return [][3]int{{0, 1, 2}}, nil
	}
	idx := make([]int, n)
	for i := range n {
		idx[i] = i
	}
	tris := make([][3]int, 0, n-2)
	maxIter := n * n
	for len(idx) > 3 && maxIter > 0 {
		maxIter--
		m := len(idx)
		ear := -1
		for i := range m {
			ia := idx[(i+m-1)%m]
			ib := idx[i]
			ic := idx[(i+1)%m]
			a, b, c := pts[ia], pts[ib], pts[ic]
			if triCross2D(a, b, c) <= 1e-10 {
				continue
			}
			contains := false
			for j := range m {
				ij := idx[j]
				if ij == ia || ij == ib || ij == ic {
					continue
				}
				if triPointInTriEps(pts[ij], a, b, c) {
					contains = true
					break
				}
			}
			if !contains {
				ear = i
				break
			}
		}
		if ear >= 0 {
			tris = append(tris, [3]int{idx[(ear+m-1)%m], idx[ear], idx[(ear+1)%m]})
			idx = slices.Delete(idx, ear, ear+1)
			continue
		}
		collinear := false
		for i := range m {
			ia := idx[(i+m-1)%m]
			ib := idx[i]
			ic := idx[(i+1)%m]
			if math.Abs(triCross2D(pts[ia], pts[ib], pts[ic])) <= 1e-10 {
				idx = slices.Delete(idx, i, i+1)
				collinear = true
				break
			}
		}
		if !collinear {
			return nil, errors.New("math2d: polygon cannot be triangulated (possibly self-intersecting)")
		}
	}
	if len(idx) == 3 {
		if triCross2D(pts[idx[0]], pts[idx[1]], pts[idx[2]]) > 1e-12 {
			tris = append(tris, [3]int{idx[0], idx[1], idx[2]})
		}
	}
	if len(tris) == 0 {
		return nil, errors.New("math2d: polygon produced no triangles")
	}
	return tris, nil
}

func findHoleBridge2D(allPts []triPt, ring []int, mPt triPt) (int, bool) {
	m := len(ring)
	bestIx := math.Inf(1)
	bestIsVertex := false
	bestPos := -1

	for i := range m {
		prevPt := allPts[ring[(i+m-1)%m]]
		a := allPts[ring[i]]
		b := allPts[ring[(i+1)%m]]

		if a.y == mPt.y && a.x > mPt.x && triInCone(prevPt, a, b, mPt) {
			if a.x < bestIx-1e-12 || (math.Abs(a.x-bestIx) <= 1e-12 && !bestIsVertex) {
				bestIx = a.x
				bestIsVertex = true
				bestPos = i
			}
		}

		if a.y < mPt.y && b.y > mPt.y {
			ix := a.x + float64((mPt.y-a.y)*(b.x-a.x))/(b.y-a.y)
			if ix >= mPt.x-1e-12 && ix < bestIx-1e-12 {
				bestIx = ix
				bestIsVertex = false
				bestPos = i
			}
		}
	}
	if bestPos < 0 {
		return 0, false
	}
	if bestIsVertex {
		return bestPos, true
	}

	aPos := bestPos
	bPos := (bestPos + 1) % m
	aPt := allPts[ring[aPos]]
	bPt := allPts[ring[bPos]]
	candPos := bPos
	if aPt.x > bPt.x {
		candPos = aPos
	}
	pPt := allPts[ring[candPos]]
	hitPt := triPt{x: bestIx, y: mPt.y}

	ta, tb, tc := mPt, hitPt, pPt
	if triCross2D(ta, tb, tc) < 0 {
		tb, tc = tc, tb
	}

	bestReflex := -1
	bestTan := math.Inf(1)
	bestDistSq := math.Inf(1)
	candIdx := ring[candPos]
	for j := range m {
		rj := ring[j]
		if rj == candIdx {
			continue
		}
		rPt := allPts[rj]
		if rPt.x < mPt.x-1e-12 {
			continue
		}
		if !triPointInTriClosed(rPt, ta, tb, tc) {
			continue
		}
		prevPt := allPts[ring[(j+m-1)%m]]
		nextPt := allPts[ring[(j+1)%m]]
		if !triInCone(prevPt, rPt, nextPt, mPt) {
			continue
		}
		dx := rPt.x - mPt.x
		dy := math.Abs(rPt.y - mPt.y)
		distSq := float64(dx*dx) + float64(dy*dy)
		tanAngle := math.Inf(1)
		if dx > 0 {
			tanAngle = dy / dx
		}
		sameTan := (math.IsInf(tanAngle, 1) && math.IsInf(bestTan, 1)) || math.Abs(tanAngle-bestTan) <= 1e-12
		if tanAngle < bestTan-1e-12 || (sameTan && distSq < bestDistSq) {
			bestTan = tanAngle
			bestDistSq = distSq
			bestReflex = j
		}
	}
	if bestReflex >= 0 {
		return bestReflex, true
	}

	prevPt := allPts[ring[(candPos+m-1)%m]]
	nextPt := allPts[ring[(candPos+1)%m]]
	if !triInCone(prevPt, pPt, nextPt, mPt) {
		for j := range m {
			if ring[j] == candIdx && triInCone(allPts[ring[(j+m-1)%m]], pPt, allPts[ring[(j+1)%m]], mPt) {
				candPos = j
				break
			}
		}
	}
	return candPos, true
}

func triangulateBridgedRing2D(pts []triPt, ring []int) ([][3]int, error) {
	idx := slices.Clone(ring)
	clean := func() {
		for len(idx) >= 2 {
			removed := false
			for i := 0; i < len(idx); i++ {
				j := (i + 1) % len(idx)
				if idx[i] == idx[j] {
					idx = slices.Delete(idx, j, j+1)
					removed = true
					break
				}
			}
			if !removed {
				break
			}
		}
	}
	clean()
	if len(idx) < 3 {
		return nil, errors.New("math2d: cannot triangulate fewer than 3 points")
	}

	tris := make([][3]int, 0, len(idx))
	maxIter := len(idx) * len(idx)
	for len(idx) > 3 && maxIter > 0 {
		maxIter--
		earFound := false
		m := len(idx)
		for i := range m {
			ia := idx[(i+m-1)%m]
			ib := idx[i]
			ic := idx[(i+1)%m]
			if ia == ib || ib == ic || ia == ic {
				continue
			}
			a, b, c := pts[ia], pts[ib], pts[ic]
			if triCross2D(a, b, c) <= 1e-12 {
				continue
			}
			contains := false
			for j := range m {
				ij := idx[j]
				if ij == ia || ij == ib || ij == ic {
					continue
				}
				if triPointInTriClosed(pts[ij], a, b, c) {
					contains = true
					break
				}
			}
			if contains {
				continue
			}
			tris = append(tris, [3]int{ia, ib, ic})
			idx = slices.Delete(idx, i, i+1)
			clean()
			earFound = true
			break
		}
		if earFound {
			continue
		}
		collapsed := false
		for i := range m {
			ia := idx[(i+m-1)%m]
			ic := idx[(i+1)%m]
			if ia == ic {
				idx = slices.Delete(idx, i, i+1)
				clean()
				collapsed = true
				break
			}
		}
		if collapsed {
			continue
		}
		for i := range m {
			ia := idx[(i+m-1)%m]
			ib := idx[i]
			ic := idx[(i+1)%m]
			if math.Abs(triCross2D(pts[ia], pts[ib], pts[ic])) <= 1e-12 {
				idx = slices.Delete(idx, i, i+1)
				clean()
				collapsed = true
				break
			}
		}
		if collapsed {
			continue
		}
		for i := range m {
			ia := idx[(i+m-1)%m]
			ib := idx[i]
			ic := idx[(i+1)%m]
			if ia == ib || ib == ic || ia == ic {
				continue
			}
			a, b, c := pts[ia], pts[ib], pts[ic]
			if triCross2D(a, b, c) <= 0 {
				continue
			}
			contains := false
			for j := range m {
				ij := idx[j]
				if ij == ia || ij == ib || ij == ic {
					continue
				}
				if triPointInTriStrict(pts[ij], a, b, c) {
					contains = true
					break
				}
			}
			if contains {
				continue
			}
			tris = append(tris, [3]int{ia, ib, ic})
			idx = slices.Delete(idx, i, i+1)
			clean()
			earFound = true
			break
		}
		if !earFound {
			return nil, errors.New("math2d: polygon with holes cannot be triangulated")
		}
	}
	if len(idx) == 3 {
		if triCross2D(pts[idx[0]], pts[idx[1]], pts[idx[2]]) > 0 {
			tris = append(tris, [3]int{idx[0], idx[1], idx[2]})
		}
	}
	if len(tris) == 0 {
		return nil, errors.New("math2d: polygon produced no triangles")
	}
	return tris, nil
}

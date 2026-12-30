package gltf

import "math"

const (
	// fanTolerance is how far, relative to the face's extent, a triangle of the fan may turn back before the fan is given up. It is well above the rounding of the coordinates in a text file, so a convex face with corners along an edge keeps its fan.
	fanTolerance = 1e-5
	// earTolerance is the height, relative to the face's extent, below which three corners count as lying on one line.
	earTolerance = 1e-7
	// maxEarTests bounds the corner-in-triangle tests spent on one face, along with earTestsPerPair times the square of its corners. Clipping an outline that does not cross itself takes about half of that square, and more than twice of it for a long spiral, so faces of 10000 corners and more are within the bound.
	maxEarTests     = 1 << 28
	earTestsPerPair = 8
)

// fanFace is a face of more than three corners in an index list, where it takes 3*(corners-2) indices from first on.
type fanFace struct {
	first, corners int
}

// retriangulateFaces replaces the triangles of every face that a fan from its first corner does not cover, and leaves the others as they are. indices holds each face as a fan whose first triangle names corners 0, 1 and 2, and whose triangle t (from 0) names corner t+2 at offset newCorner for t > 0.
func retriangulateFaces[I int | uint32](indices []I, faces []fanFace, newCorner int, positions [][3]float32) {
	var clip polygonClipper
	var pts [][3]float64
	var corners []I
	for _, f := range faces {
		tris := indices[f.first : f.first+3*(f.corners-2)]
		corners = append(corners[:0], tris[0], tris[1], tris[2])
		for t := 1; t < f.corners-2; t++ {
			corners = append(corners, tris[3*t+newCorner])
		}
		pts = pts[:0]
		for _, c := range corners {
			p := positions[c]
			pts = append(pts, [3]float64{float64(p[0]), float64(p[1]), float64(p[2])})
		}
		if !clip.project(pts) || clip.fanCovers(nil) {
			continue
		}
		if out, ok := clip.clip(); !ok && !(clip.area(out) < clip.area(fanTriangulate(f.corners))) {
			// The face crosses itself, and clipping it gains nothing.
			continue
		}
		for t, tri := range clip.tris {
			for k, c := range tri {
				tris[3*t+k] = corners[c]
			}
		}
	}
}

// polygonClipper triangulates planar and nearly planar faces. Its buffers are reused from face to face.
//
// The triangles of any triangulation of a closed outline cover each point, counted with their orientation, as often as the outline winds around it. A set of triangles that all face the same way as the outline therefore covers the inside once and nothing else, so checking the orientation of each triangle is enough to know that a fan or a clipped face is right.
type polygonClipper struct {
	// pts are the corners projected along the largest component of the face's normal, counter-clockwise, relative to the first corner and divided by the face's extent.
	pts [][2]float64
	// noise is the rounding of 32-bit coordinates in the units of pts.
	noise      float64
	prev, next []int
	tris       [][3]int
}

// project prepares the face with the corners pts and reports whether it has a normal.
func (c *polygonClipper) project(pts [][3]float64) bool {
	origin := pts[0]
	extent, largest := 0.0, 0.0
	for _, p := range pts {
		for k := range 3 {
			extent = max(extent, math.Abs(p[k]-origin[k]))
			largest = max(largest, math.Abs(p[k]))
		}
	}
	if !(extent > 0) || math.IsInf(extent, 0) {
		return false
	}
	c.noise = largest / extent / (1 << 22)
	at := func(i int) [3]float64 {
		p := pts[i]
		return [3]float64{(p[0] - origin[0]) / extent, (p[1] - origin[1]) / extent, (p[2] - origin[2]) / extent}
	}
	// Newell's method: twice the area the face covers seen along each axis.
	var normal [3]float64
	a := at(len(pts) - 1)
	for i := range pts {
		b := at(i)
		normal[0] += float64((a[1] - b[1]) * (a[2] + b[2]))
		normal[1] += float64((a[2] - b[2]) * (a[0] + b[0]))
		normal[2] += float64((a[0] - b[0]) * (a[1] + b[1]))
		a = b
	}
	axis := 2
	if math.Abs(normal[1]) > math.Abs(normal[axis]) {
		axis = 1
	}
	if math.Abs(normal[0]) > math.Abs(normal[axis]) {
		axis = 0
	}
	if !(math.Abs(normal[axis]) > 0) {
		return false
	}
	u, v := (axis+1)%3, (axis+2)%3
	if normal[axis] < 0 {
		u, v = v, u
	}
	c.pts = c.pts[:0]
	for i := range pts {
		p := at(i)
		c.pts = append(c.pts, [2]float64{p[u], p[v]})
	}
	return true
}

// height returns the signed height of the triangle a, b, d over its longest side, positive when it is counter-clockwise.
func (c *polygonClipper) height(a, b, d int) float64 {
	pa, pb, pd := c.pts[a], c.pts[b], c.pts[d]
	longest := max(dist2(pa, pb), dist2(pb, pd), dist2(pd, pa))
	if longest == 0 {
		return 0
	}
	return cross2(pa, pb, pd) / math.Sqrt(longest)
}

// fanCovers reports whether the fan from the first corner of ring covers the outline ring; a nil ring is the whole face.
func (c *polygonClipper) fanCovers(ring []int) bool {
	n := len(ring)
	if ring == nil {
		n = len(c.pts)
	}
	corner := func(i int) int {
		if ring == nil {
			return i
		}
		return ring[i]
	}
	tol := max(fanTolerance, c.noise)
	for i := 1; i+1 < n; i++ {
		if !(c.height(corner(0), corner(i), corner(i+1)) >= -tol) {
			return false
		}
	}
	return true
}

// clip triangulates the face by clipping ears into len(pts)-2 triangles, and reports whether they cover its outline. They do not when the outline crosses itself, which narrow parts of a face can do by the rounding of their coordinates alone, or when the budget runs out: then corners are clipped whatever lies in their triangle, so the parts away from the crossing still come out right. The result is valid until the next call.
func (c *polygonClipper) clip() ([][3]int, bool) {
	n := len(c.pts)
	c.prev, c.next, c.tris = c.prev[:0], c.next[:0], c.tris[:0]
	for i := range n {
		c.prev = append(c.prev, (i+n-1)%n)
		c.next = append(c.next, (i+1)%n)
	}
	tol := max(earTolerance, c.noise)
	budget := min(maxEarTests, earTestsPerPair*int64(n)*int64(n))
	covered := true
	// Each pass goes once around the outline without finding an ear before the next one, which accepts more, begins: first ears that touch no other corner, then ears with corners on their sides, then corners that lie on one line with their neighbours, whose triangles are flat. What is left after those crosses itself, and the last two passes take any corner that turns the right way, or any corner at all.
	const (
		clearEars = iota
		touchedEars
		flatEars
		blockedEars
		anyCorner
	)
	i, left, misses, pass := 0, n, 0, clearEars
	for left > 3 {
		a, b := c.prev[i], c.next[i]
		h := c.height(a, i, b)
		if budget <= 0 {
			pass = max(pass, blockedEars)
		}
		var ear bool
		switch pass {
		case clearEars:
			ear = h > tol && c.earIsClear(a, i, b, tol, &budget)
		case touchedEars:
			ear = h > tol && c.earIsClear(a, i, b, -tol, &budget)
		case flatEars:
			ear = math.Abs(h) <= tol
		case blockedEars:
			ear = h > 0
		default:
			ear = true
		}
		if !ear {
			i = b
			if misses++; misses == left {
				misses = 0
				pass++
			}
			continue
		}
		covered = covered && pass < blockedEars
		c.tris = append(c.tris, [3]int{a, i, b})
		c.next[a], c.prev[b] = b, a
		left--
		misses, pass = 0, clearEars
		// Going on after the next corner keeps the triangles from all meeting in one corner as slivers.
		i = c.next[b]
	}
	a, b := c.prev[i], c.next[i]
	c.tris = append(c.tris, [3]int{a, i, b})
	return c.tris, covered && c.height(a, i, b) >= -tol
}

// area returns twice the sum of the areas of tris. Among triangulations of one outline the smallest has the least that faces the other way or lies outside.
func (c *polygonClipper) area(tris [][3]int) float64 {
	sum := 0.0
	for _, t := range tris {
		sum += math.Abs(cross2(c.pts[t[0]], c.pts[t[1]], c.pts[t[2]]))
	}
	return sum
}

// earIsClear reports whether no other corner of the remaining outline lies in the triangle a, b, d grown by margin on every side. A corner at the same place as one of the triangle's own, as where a hole is joined to the outline by an edge walked twice, is in the way only when one of its edges leads into the triangle.
func (c *polygonClipper) earIsClear(a, b, d int, margin float64, budget *int64) bool {
	pa, pb, pd := c.pts[a], c.pts[b], c.pts[d]
	lab, lbd, lda := math.Sqrt(dist2(pa, pb)), math.Sqrt(dist2(pb, pd)), math.Sqrt(dist2(pd, pa))
	if lda == 0 {
		return false
	}
	lowX, highX := min(pa[0], pb[0], pd[0])-margin, max(pa[0], pb[0], pd[0])+margin
	lowY, highY := min(pa[1], pb[1], pd[1])-margin, max(pa[1], pb[1], pd[1])+margin
	for i := c.next[d]; i != a; i = c.next[i] {
		*budget--
		p := c.pts[i]
		if p[0] < lowX || p[0] > highX || p[1] < lowY || p[1] > highY {
			continue
		}
		if p == pa || p == pb || p == pd {
			for _, j := range [2]int{c.prev[i], c.next[i]} {
				q := c.pts[j]
				inAB, inBD, inDA := cross2(pa, pb, q) > 0, cross2(pb, pd, q) > 0, cross2(pd, pa, q) > 0
				if p == pa && inAB && inDA || p == pb && inAB && inBD || p == pd && inBD && inDA {
					return false
				}
			}
			continue
		}
		if cross2(pa, pb, p) >= -margin*lab && cross2(pb, pd, p) >= -margin*lbd && cross2(pd, pa, p) >= -margin*lda {
			return false
		}
	}
	return true
}

// cross2 returns twice the signed area of the triangle a, b, c. Its products are rounded on their own so that every architecture gives the same result.
func cross2(a, b, c [2]float64) float64 {
	return float64((b[0]-a[0])*(c[1]-a[1])) - float64((b[1]-a[1])*(c[0]-a[0]))
}

func dist2(a, b [2]float64) float64 {
	dx, dy := b[0]-a[0], b[1]-a[1]
	return float64(dx*dx) + float64(dy*dy)
}

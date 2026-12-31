package render3d

import (
	"math"
	"slices"
)

const (
	// simplifyUVFloor is the part of the texture below which the whole mesh would have to spread for a triangle's picture to be of one color: about a texel of a 1024 texture. Below that density a triangle has no picture that could slide.
	simplifyUVFloor = 1.0 / 1024
	// simplifySlideFloor is the slide, as a fraction of the bounding diagonal, that costs nothing. It is far below a texel and above what rounding leaves of a mapping that is affine across the surface.
	simplifySlideFloor = 1e-5
	// simplifySlideWorth is how many times the surface error the slide has to be before other placements than the best for the surface are worth a look.
	simplifySlideWorth = 16.0
	// simplifyChartSlackSq is the square of how many times MaxError the border between two charts may move. Where it moves, one of them shows what its texture holds beyond the chart; holding it to MaxError itself takes the triangles for it from the shape.
	simplifyChartSlackSq = 4.0
	// simplifyUVSliver is the height of a triangle in the texture, as a fraction of its longest side, below which its corners lie on a line.
	simplifyUVSliver = 1e-4
	// simplifyLargeSides is the number of attribute sides at a vertex above which uvMoves indexes them.
	simplifyLargeSides = 8
)

// uvQuadric measures how far the picture on the triangles around one attribute side of a vertex slides across the surface when the vertex goes to a position p with a texture coordinate t: the sum over those triangles of area * |J*(G*p + d - t)|^2, where G*p + d is the UV the triangle's own mapping gives p and J takes a UV difference to the object-space distance it spans there. It is zero wherever the mapping is affine, and like the face quadric it keeps what the collapses so far took in.
type uvQuadric struct {
	// The coefficients of p*A*p + 2*b*p + c - 2*t*(C*p + d) + t*M*t.
	a00, a01, a02, a11, a12, a22 float64
	b0, b1, b2                   float64
	cu, cv                       vec3d
	du, dv                       float64
	muu, muv, mvv                float64
	c                            float64
	area                         float64
}

func (q *uvQuadric) add(o *uvQuadric) {
	q.a00 += o.a00
	q.a01 += o.a01
	q.a02 += o.a02
	q.a11 += o.a11
	q.a12 += o.a12
	q.a22 += o.a22
	q.b0 += o.b0
	q.b1 += o.b1
	q.b2 += o.b2
	q.cu = q.cu.add(o.cu)
	q.cv = q.cv.add(o.cv)
	q.du += o.du
	q.dv += o.dv
	q.muu += o.muu
	q.muv += o.muv
	q.mvv += o.mvv
	q.c += o.c
	q.area += o.area
}

// triangleSlide returns the quadric of the triangle with the corner a, the edges e1 and e2 from it, the unit normal n, twice the area area2 and the UVs ta, tb and tc. floorSq is the square of the UV gradient under which it shows no picture.
func triangleSlide(a, e1, e2, n vec3d, area2 float64, ta, tb, tc [2]float64, floorSq float64) uvQuadric {
	h1, h2 := e2.cross(n).scale(1/area2), n.cross(e1).scale(1/area2)
	gu := h1.scale(tb[0] - ta[0]).add(h2.scale(tc[0] - ta[0]))
	gv := h1.scale(tb[1] - ta[1]).add(h2.scale(tc[1] - ta[1]))
	du, dv := ta[0]-gu.dot(a), ta[1]-gv.dot(a)
	// J is the pseudoinverse of the gradients, so J^T*J is the inverse of their Gram matrix. The floor keeps it finite where the UVs stand still along a direction.
	suu, suv, svv := gu.lenSq()+floorSq, gu.dot(gv), gv.lenSq()+floorSq
	area := 0.5 * area2
	w := area / (suu*svv - suv*suv)
	muu, muv, mvv := w*svv, -w*suv, w*suu
	cu := gu.scale(muu).add(gv.scale(muv))
	cv := gu.scale(muv).add(gv.scale(mvv))
	mdu, mdv := muu*du+muv*dv, muv*du+mvv*dv
	return uvQuadric{
		a00: gu.x*cu.x + gv.x*cv.x,
		a01: gu.x*cu.y + gv.x*cv.y,
		a02: gu.x*cu.z + gv.x*cv.z,
		a11: gu.y*cu.y + gv.y*cv.y,
		a12: gu.y*cu.z + gv.y*cv.z,
		a22: gu.z*cu.z + gv.z*cv.z,
		b0:  gu.x*mdu + gv.x*mdv,
		b1:  gu.y*mdu + gv.y*mdv,
		b2:  gu.z*mdu + gv.z*mdv,
		cu:  cu, cv: cv,
		du: mdu, dv: mdv,
		muu: muu, muv: muv, mvv: mvv,
		c:    du*mdu + dv*mdv,
		area: area,
	}
}

// eval returns the area-weighted squared slide with the vertex at p and the UV t.
func (q *uvQuadric) eval(p vec3d, t [2]float64) float64 {
	return p.x*(q.a00*p.x+2*(q.a01*p.y+q.a02*p.z+q.b0)) +
		p.y*(q.a11*p.y+2*(q.a12*p.z+q.b1)) +
		p.z*(q.a22*p.z+2*q.b2) + q.c +
		t[0]*(q.muu*t[0]+2*(q.muv*t[1]-q.cu.dot(p)-q.du)) +
		t[1]*(q.mvv*t[1]-2*(q.cv.dot(p)+q.dv))
}

// settle returns the UV that slides least with the vertex at p, and what eval gives for it.
func (q *uvQuadric) settle(p vec3d) (uv [2]float64, slide float64, ok bool) {
	det := q.muu*q.mvv - q.muv*q.muv
	if !(det > 1e-12*q.muu*q.mvv) {
		return uv, 0, false
	}
	ru, rv := q.cu.dot(p)+q.du, q.cv.dot(p)+q.dv
	uv = [2]float64{(q.mvv*ru - q.muv*rv) / det, (q.muu*rv - q.muv*ru) / det}
	return uv, p.x*(q.a00*p.x+2*(q.a01*p.y+q.a02*p.z+q.b0)) +
		p.y*(q.a11*p.y+2*(q.a12*p.z+q.b1)) +
		p.z*(q.a22*p.z+2*q.b2) + q.c - uv[0]*ru - uv[1]*rv, true
}

// uvMove is an attribute side that a collapse takes to the vertex that stays, though that has no counterpart to it, and the UV it has there.
type uvMove struct {
	w  int32
	uv [2]float64
}

// uvMoves are the sides one collapse carries along.
type uvMoves struct {
	list []uvMove
	// slot[w] is where the side w is in list, if it is there at all. Only vertices with more than simplifyLargeSides sides use it.
	slot []int32
}

func (m *uvMoves) find(w int32) int {
	if len(m.list) <= simplifyLargeSides {
		for i := range m.list {
			if m.list[i].w == w {
				return i
			}
		}
		return -1
	}
	if i := int(m.slot[w]); i < len(m.list) && m.list[i].w == w {
		return i
	}
	return -1
}

func (m *uvMoves) add(w int32, uv [2]float64, wedges int) {
	m.list = append(m.list, uvMove{w, uv})
	switch n := len(m.list); {
	case n <= simplifyLargeSides:
	case n == simplifyLargeSides+1:
		if m.slot == nil {
			m.slot = make([]int32, wedges)
		}
		for i := range m.list {
			m.slot[m.list[i].w] = int32(i)
		}
	default:
		m.slot[w] = int32(n - 1)
	}
}

// uvFloorSq returns the square of the UV gradient under which a triangle shows no picture.
func (s *simplifyMeshState) uvFloorSq() float64 {
	return simplifyUVFloor * simplifyUVFloor / s.diagSq
}

// accumulateSlides sets uvQ from the triangles of s.
func (s *simplifyMeshState) accumulateSlides() {
	if !s.flags.hasUVs {
		return
	}
	s.uvQ = make([]uvQuadric, len(s.wedges))
	for i := range s.tris {
		if q, ok := s.slideOf(int32(i)); ok {
			for _, w := range s.tris[i].w {
				s.uvQ[w].add(&q)
			}
		}
	}
}

// accumulateSlidesAt is accumulateSlides for the sides of the vertex p alone. uvQ has to be there.
func (s *simplifyMeshState) accumulateSlidesAt(p int32) {
	for _, ti := range s.posTris[p] {
		if q, ok := s.slideOf(ti); ok {
			t := &s.tris[ti]
			s.uvQ[t.w[slices.Index(t.p[:], p)]].add(&q)
		}
	}
}

// slideOf returns the quadric of triangle ti, if it has an area.
func (s *simplifyMeshState) slideOf(ti int32) (uvQuadric, bool) {
	t := &s.tris[ti]
	if t.dead {
		return uvQuadric{}, false
	}
	a := s.positions[t.p[0]]
	e1, e2 := s.positions[t.p[1]].sub(a), s.positions[t.p[2]].sub(a)
	n := e1.cross(e2)
	area2 := math.Sqrt(n.lenSq())
	if area2 <= 1e-20 {
		return uvQuadric{}, false
	}
	return triangleSlide(a, e1, e2, n.scale(1/area2), area2, s.wedges[t.w[0]].uv, s.wedges[t.w[1]].uv, s.wedges[t.w[2]].uv, s.uvFloorSq()), true
}

// slideOver returns what a quadric's slide costs beyond the slide that costs nothing.
func (s *simplifyMeshState) slideOver(slide, area float64) float64 {
	return max(0, slide-simplifySlideFloor*simplifySlideFloor*s.diagSq*area)
}

// prepareSlide sets up es for slideAt with the collapse of u to v, whose sides es.mapPairs holds. A side carried along keeps its own UV, or takes that of a side which was at the same UV and does have a counterpart, when that slides less: across a hard edge inside a chart the picture goes on.
func (s *simplifyMeshState) prepareSlide(u, v int32, carry bool, es *evalScratch) {
	es.pairQ = es.pairQ[:0]
	for i, mp := range es.mapPairs {
		es.pairQ = append(es.pairQ, s.uvQ[mp.wu])
		es.pairQ[i].add(&s.uvQ[mp.wv])
	}
	es.moves.list = es.moves.list[:0]
	es.splits = len(es.mapPairs) > 1 && s.wedges[es.mapPairs[0].wu].uv != s.wedges[es.mapPairs[1].wu].uv
	es.carrySlide, es.carryWithin = 0, true
	if !carry {
		return
	}
	pv := s.positions[v]
	for _, ti := range s.posTris[u] {
		t := &s.tris[ti]
		if t.dead {
			continue
		}
		var w int32
		switch u {
		case t.p[0]:
			w = t.w[0]
		case t.p[1]:
			w = t.w[1]
		default:
			w = t.w[2]
		}
		if es.pairOf(w) >= 0 || es.moves.find(w) >= 0 {
			continue
		}
		if s.wedges[w].uv != s.wedges[es.mapPairs[0].wu].uv {
			es.splits = true
		}
		q := &s.uvQ[w]
		uv := s.wedges[w].uv
		slide := s.slideOver(q.eval(pv, uv), q.area)
		for _, mp := range es.mapPairs {
			if slide == 0 || s.wedges[mp.wu].uv != s.wedges[w].uv {
				continue
			}
			if there := s.wedges[mp.wv].uv; there != uv {
				if c := s.slideOver(q.eval(pv, there), q.area); c < slide {
					slide, uv = c, there
				}
			}
		}
		es.moves.add(w, uv, len(s.wedges))
		es.carrySlide += slide
		if s.maxError > 0 && slide > s.maxErrSq*q.area {
			es.carryWithin = false
		}
	}
}

// pairOf returns the index of the side w of the removed vertex in mapPairs, or -1.
func (es *evalScratch) pairOf(w int32) int {
	for i := range es.mapPairs {
		if es.mapPairs[i].wu == w {
			return i
		}
	}
	return -1
}

// slideAt sets the UVs the sides in es.mapPairs get when the collapse of u to v leaves the vertex at p, and returns what the slide costs there and whether every side keeps it within MaxError. On the edge a UV follows p from one end to the other. free lets it leave that line where another one slides less, which only the inside of a chart may; loose says that p itself lies off the edge.
func (s *simplifyMeshState) slideAt(u, v int32, p vec3d, free, loose bool, es *evalScratch) (slide float64, within bool) {
	t := edgeParam(p, s.positions[u], s.positions[v])
	free = free && (loose || t > 0 && t < 1)
	slide, within = es.carrySlide, es.carryWithin
	for i := range es.mapPairs {
		mp, q := &es.mapPairs[i], &es.pairQ[i]
		uv, cost, ok := [2]float64{}, 0.0, false
		if free {
			uv, cost, ok = q.settle(p)
		}
		if !ok {
			uv = mixUV(s.wedges[mp.wu].uv, s.wedges[mp.wv].uv, t)
			cost = q.eval(p, uv)
		}
		cost = s.slideOver(cost, q.area)
		mp.uv = uv
		slide += cost
		if s.maxError > 0 && cost > s.maxErrSq*q.area {
			within = false
		}
	}
	return slide, within
}

// cheapestOnEdge returns the point of the edge from u to v where the surface error of q and the slide are least together.
func (s *simplifyMeshState) cheapestOnEdge(q *symQuadric, u, v int32, es *evalScratch) vec3d {
	pu, pv := s.positions[u], s.positions[v]
	// Along the edge the sum is a parabola.
	var at [3]float64
	for k := range at {
		t := 0.5 * float64(k)
		p := pu.add(pv.sub(pu).scale(t))
		at[k] = q.eval(p)
		for i, mp := range es.mapPairs {
			at[k] += es.pairQ[i].eval(p, mixUV(s.wedges[mp.wu].uv, s.wedges[mp.wv].uv, t))
		}
	}
	a, b := 2*(at[0]+at[2]-2*at[1]), 4*at[1]-3*at[0]-at[2]
	switch {
	case a > 0 && b < 0 && -b < 2*a:
		return pu.add(pv.sub(pu).scale(-b / (2 * a)))
	case at[0] < at[2]:
		return pu
	}
	return pv
}

// placeTextured finds the cheapest placement for the collapse of u to v, two vertices inside a chart or two on a seam, by the surface error of q and the slide together. check is evaluateDirection's checkGeometry.
func (s *simplifyMeshState) placeTextured(u, v int32, q *symQuadric, es *evalScratch, check func(vec3d, float64) (bool, float64)) (bool, float64, vec3d) {
	pu, pv := s.positions[u], s.positions[v]
	interior := s.kinds[u] == vtxInterior
	// What is best for the surface alone is taken as it is unless the picture slides much more there than the surface errs.
	var first, segP vec3d
	var surface, segE float64
	loose := false
	if interior {
		if solved, ok := q.solve(); ok && solved.sub(pu.add(pv).scale(0.5)).lenSq() <= 4.0*pv.sub(pu).lenSq()+1e-18 {
			first, surface, loose = solved, q.eval(solved), true
		}
	}
	if !loose {
		segP, segE = q.optimizeSegment(pu, pv)
		first, surface = segP, segE
	}
	slide, within := s.slideAt(u, v, first, interior, loose, es)
	if within && slide <= simplifySlideWorth*surface {
		if ok, cost := check(first, surface+slide); ok {
			return true, cost, first
		}
		within = false
	}
	type placement struct {
		pos   vec3d
		loose bool
		cost  float64
	}
	var tries [4]placement
	n := 0
	add := func(pos vec3d, loose bool, cost float64) {
		at := n
		for ; at > 0 && cost < tries[at-1].cost; at-- {
			tries[at] = tries[at-1]
		}
		tries[at] = placement{pos, loose, cost}
		n++
	}
	if within {
		add(first, loose, surface+slide)
	}
	onEdge := func(pos vec3d, surface float64) {
		if pos != first {
			if slide, within := s.slideAt(u, v, pos, interior, false, es); within {
				add(pos, false, surface+slide)
			}
		}
	}
	if slide > 0 {
		segP = s.cheapestOnEdge(q, u, v, es)
		segE = q.eval(segP)
	} else if loose {
		segP, segE = q.optimizeSegment(pu, pv)
	}
	onEdge(segP, segE)
	if pv != segP {
		onEdge(pv, q.eval(pv))
	}
	if !interior && pu != segP {
		onEdge(pu, q.eval(pu))
	}
	for _, try := range tries[:n] {
		// The check looks at the UVs this sets.
		s.slideAt(u, v, try.pos, interior, try.loose, es)
		if ok, cost := check(try.pos, try.cost); ok {
			return true, cost, try.pos
		}
	}
	return false, 0, vec3d{}
}

// mixUV returns the UV at t on the way from a to b, exact at both ends and wherever they agree.
func mixUV(a, b [2]float64, t float64) [2]float64 {
	if t >= 1 {
		return b
	}
	for k := range b {
		if a[k] != b[k] {
			b[k] = (1-t)*a[k] + t*b[k]
		}
	}
	return b
}

// turnsOver reports whether the collapse of removed, which es describes, turns a triangle around center over in the texture that does not go with other.
func (s *simplifyMeshState) turnsOver(center, other, removed int32, es *evalScratch) bool {
	for _, ti := range s.posTris[center] {
		t := &s.tris[ti]
		if t.dead || t.p[0] == other || t.p[1] == other || t.p[2] == other {
			continue
		}
		k := 0
		for t.p[k] != center {
			k++
		}
		old := [3][2]float64{s.wedges[t.w[0]].uv, s.wedges[t.w[1]].uv, s.wedges[t.w[2]].uv}
		now := old
		now[k] = es.movedUV(t.w[k], center == removed, old[k])
		a, b := uvCross(&old), uvCross(&now)
		if a*b >= 0 {
			continue
		}
		// Rounding alone turns over the triangles that show no picture, and those whose corners lie on a line.
		if min(math.Abs(a), math.Abs(b)) > s.uvFloorSq()*2*s.triangleArea(ti) && math.Abs(a) > simplifyUVSliver*uvLongest(&old) && math.Abs(b) > simplifyUVSliver*uvLongest(&now) {
			return true
		}
	}
	return false
}

// movedUV returns the UV the side w of a vertex has after the collapse es describes. removed tells whether that vertex goes, and uv is what it has now.
func (es *evalScratch) movedUV(w int32, removed bool, uv [2]float64) [2]float64 {
	for i := range es.mapPairs {
		if mp := &es.mapPairs[i]; removed && mp.wu == w || !removed && mp.wv == w {
			return mp.uv
		}
	}
	if removed {
		if i := es.moves.find(w); i >= 0 {
			return es.moves.list[i].uv
		}
	}
	return uv
}

// uvCross returns twice the signed UV area of a triangle.
func uvCross(t *[3][2]float64) float64 {
	return (t[1][0]-t[0][0])*(t[2][1]-t[0][1]) - (t[1][1]-t[0][1])*(t[2][0]-t[0][0])
}

// uvLongest returns the squared length of a triangle's longest side in the texture.
func uvLongest(t *[3][2]float64) (longest float64) {
	for k, a := range t {
		b := t[(k+1)%3]
		longest = max(longest, (b[0]-a[0])*(b[0]-a[0])+(b[1]-a[1])*(b[1]-a[1]))
	}
	return longest
}

// triangleArea returns the area of triangle ti.
func (s *simplifyMeshState) triangleArea(ti int32) float64 {
	tp := s.tris[ti].p
	a := s.positions[tp[0]]
	return 0.5 * math.Sqrt(s.positions[tp[1]].sub(a).cross(s.positions[tp[2]].sub(a)).lenSq())
}

// edgeParam returns where p projects to on the edge from pu to pv, as a fraction of it.
func edgeParam(p, pu, pv vec3d) float64 {
	switch p {
	case pv:
		return 1
	case pu:
		return 0
	}
	d := pv.sub(pu)
	lSq := d.lenSq()
	if lSq <= 1e-24 {
		return 0.5
	}
	return max(0, min(1, p.sub(pu).dot(d)/lSq))
}

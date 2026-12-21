package mesh3d

import (
	"fmt"
	"math"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
)

// ConvexMesh builds a watertight, outward-facing convex hull Mesh from points using an unbounded
// deterministic pure-Go 3D quickhull (with no vertex cap, unlike collision hulls). Each face receives
// its exact unit outward normal and box-projected UVs in [0, 1].
//
// Returns an error wrapping [ErrInvalidMesh] if points has fewer than 4 points, contains any non-finite
// coordinate, or is degenerate (coincident, collinear, or coplanar).
func ConvexMesh(points []math3d.Vec3) (Mesh, error) {
	if len(points) < 4 {
		return Mesh{}, fmt.Errorf("%w: convex hull requires at least 4 points, got %d", ErrInvalidMesh, len(points))
	}
	lo := vec3d{math.Inf(1), math.Inf(1), math.Inf(1)}
	hi := vec3d{math.Inf(-1), math.Inf(-1), math.Inf(-1)}
	for i, p := range points {
		if !finite3(p) {
			return Mesh{}, fmt.Errorf("%w: convex hull point %d is not finite", ErrInvalidMesh, i)
		}
		d := vec3ToD(p)
		lo = vec3d{min(lo.x, d.x), min(lo.y, d.y), min(lo.z, d.z)}
		hi = vec3d{max(hi.x, d.x), max(hi.y, d.y), max(hi.z, d.z)}
	}

	ext := hi.sub(lo)
	scale := max(ext.x, ext.y, ext.z)
	if scale <= 0 {
		return Mesh{}, fmt.Errorf("%w: convex hull points all coincide", ErrInvalidMesh)
	}
	// Translate coordinates to the bounding-box center in float64 so quickhull predicates and
	// tolerance scale purely with hull extent rather than absolute world offset.
	origin := vec3d{
		x: (lo.x + hi.x) * 0.5,
		y: (lo.y + hi.y) * 0.5,
		z: (lo.z + hi.z) * 0.5,
	}
	pts := make([]vec3d, len(points))
	for i, p := range points {
		pts[i] = vec3ToD(p).sub(origin)
	}
	tol := 1e-6 * scale

	// Pick initial tetrahedron from the 6 axis extremes.
	var ext6 [6]int
	for i, p := range pts {
		if p.x < pts[ext6[0]].x {
			ext6[0] = i
		}
		if p.x > pts[ext6[1]].x {
			ext6[1] = i
		}
		if p.y < pts[ext6[2]].y {
			ext6[2] = i
		}
		if p.y > pts[ext6[3]].y {
			ext6[3] = i
		}
		if p.z < pts[ext6[4]].z {
			ext6[4] = i
		}
		if p.z > pts[ext6[5]].z {
			ext6[5] = i
		}
	}
	i0, i1, best := 0, 0, -1.0
	for a := range 6 {
		for b := a + 1; b < 6; b++ {
			if d := pts[ext6[a]].sub(pts[ext6[b]]).lenSq(); d > best {
				i0, i1, best = ext6[a], ext6[b], d
			}
		}
	}
	line, ok := unitVec3d(pts[i1].sub(pts[i0]))
	if !ok {
		return Mesh{}, fmt.Errorf("%w: convex hull points coincide", ErrInvalidMesh)
	}
	i2, best := -1, tol
	for i, p := range pts {
		if d := line.cross(p.sub(pts[i0])).len(); d > best {
			i2, best = i, d
		}
	}
	if i2 < 0 {
		return Mesh{}, fmt.Errorf("%w: convex hull points are collinear", ErrInvalidMesh)
	}
	pn, ok := unitVec3d(pts[i1].sub(pts[i0]).cross(pts[i2].sub(pts[i0])))
	if !ok {
		return Mesh{}, fmt.Errorf("%w: convex hull points are collinear", ErrInvalidMesh)
	}
	i3, best := -1, tol
	for i, p := range pts {
		if d := math.Abs(dotNoFMA(pn, p.sub(pts[i0]))); d > best {
			i3, best = i, d
		}
	}
	if i3 < 0 {
		return Mesh{}, fmt.Errorf("%w: convex hull points are coplanar", ErrInvalidMesh)
	}

	interior := vec3d{
		x: (pts[i0].x + pts[i1].x + pts[i2].x + pts[i3].x) * 0.25,
		y: (pts[i0].y + pts[i1].y + pts[i2].y + pts[i3].y) * 0.25,
		z: (pts[i0].z + pts[i1].z + pts[i2].z + pts[i3].z) * 0.25,
	}
	qh := newMeshQuickhull(pts, points, interior, tol)
	if dotNoFMA(pn, pts[i3].sub(pts[i0])) > 0 {
		i1, i2 = i2, i1
	}
	if !qh.addFace(i0, i1, i2) || !qh.addFace(i0, i3, i1) || !qh.addFace(i1, i3, i2) || !qh.addFace(i2, i3, i0) {
		return Mesh{}, fmt.Errorf("%w: initial tetrahedron is degenerate", ErrInvalidMesh)
	}
	qh.isVert[i0] = true
	qh.isVert[i1] = true
	qh.isVert[i2] = true
	qh.isVert[i3] = true

	free := make([]int, 0, len(pts)-4)
	for i := range pts {
		if !qh.isVert[i] {
			free = append(free, i)
		}
	}
	qh.assign(free, 0)

	// Run unbounded quickhull with knife-edge rescan passes. Before each rescan, clear every
	// alive face's outside list so ptNext never forms self-cycles, and retire any point whose
	// horizon cannot be added cleanly.
	knifePasses := 0
	for {
		retiredAny := false
		for {
			fi, eye := qh.furthest()
			if eye < 0 {
				break
			}
			if !qh.addPoint(fi, eye) {
				qh.retired[eye] = true
				retiredAny = true
				break
			}
			qh.isVert[eye] = true
		}
		if !retiredAny {
			knifePasses++
			if knifePasses > 8 {
				break
			}
		}
		qh.resetOutsideLists()
		missed := qh.orphans[:0]
		for i := range pts {
			if !qh.isVert[i] && !qh.retired[i] {
				missed = append(missed, i)
			}
		}
		qh.orphans = missed
		qh.assign(missed, 0)
		if qh.outsideCount == 0 {
			break
		}
	}

	return qh.buildMesh(lo, ext)
}

// dotNoFMA avoids fused multiply-add contraction so quickhull predicates match bit-for-bit across arm64 and amd64.
func dotNoFMA(a, b vec3d) float64 {
	return (float64(a.x*b.x) + float64(a.y*b.y)) + float64(a.z*b.z)
}

func crossNoFMA(a, b vec3d) vec3d {
	return vec3d{
		x: float64(a.y*b.z) - float64(a.z*b.y),
		y: float64(a.z*b.x) - float64(a.x*b.z),
		z: float64(a.x*b.y) - float64(a.y*b.x),
	}
}

type qhFace struct {
	v       [3]int
	n       vec3d
	d       float64
	head    int
	tail    int
	maxPt   int
	maxDist float64
	alive   bool
}

type meshQuickhull struct {
	pts          []vec3d
	origPts      []math3d.Vec3
	interior     vec3d
	tol          float64
	faces        []qhFace
	aliveFaces   []int
	edge         map[[2]int]int
	isVert       []bool
	retired      []bool
	ptNext       []int
	outsideCount int

	visible  []int
	faceSeen []uint32
	seenGen  uint32
	horizon  [][2]int
	orphans  []int
}

func newMeshQuickhull(pts []vec3d, origPts []math3d.Vec3, interior vec3d, tol float64) *meshQuickhull {
	n := len(pts)
	return &meshQuickhull{
		pts:        pts,
		origPts:    origPts,
		interior:   interior,
		tol:        tol,
		faces:      make([]qhFace, 0, max(n*2, 16)),
		aliveFaces: make([]int, 0, max(n, 16)),
		edge:       make(map[[2]int]int, max(n*4, 32)),
		isVert:     make([]bool, n),
		retired:    make([]bool, n),
		ptNext:     make([]int, n),
		visible:    make([]int, 0, 64),
		horizon:    make([][2]int, 0, 64),
		orphans:    make([]int, 0, n),
	}
}

func (q *meshQuickhull) resetOutsideLists() {
	for _, fi := range q.aliveFaces {
		f := &q.faces[fi]
		f.head = -1
		f.tail = -1
		f.maxPt = -1
		f.maxDist = 0
	}
	q.outsideCount = 0
}

func (q *meshQuickhull) faceNormal(a, b, c int) (vec3d, bool) {
	cr := crossNoFMA(q.pts[b].sub(q.pts[a]), q.pts[c].sub(q.pts[a]))
	n, ok := unitVec3d(cr)
	if !ok {
		return vec3d{}, false
	}
	// Every valid convex hull face must orient strictly outward from the interior point.
	if dotNoFMA(n, q.pts[a].sub(q.interior)) <= 0 {
		return vec3d{}, false
	}
	return n, true
}

func (q *meshQuickhull) addFace(a, b, c int) bool {
	n, ok := q.faceNormal(a, b, c)
	if !ok {
		return false
	}
	fi := len(q.faces)
	q.faces = append(q.faces, qhFace{
		v:     [3]int{a, b, c},
		n:     n,
		d:     dotNoFMA(n, q.pts[a]),
		head:  -1,
		tail:  -1,
		maxPt: -1,
		alive: true,
	})
	q.aliveFaces = append(q.aliveFaces, fi)
	q.edge[[2]int{a, b}] = fi
	q.edge[[2]int{b, c}] = fi
	q.edge[[2]int{c, a}] = fi
	return true
}

func (q *meshQuickhull) assign(points []int, from int) {
	faces := q.faces
	pts := q.pts
	tol := q.tol
	ptNext := q.ptNext

	write := 0
	split := -1
	for _, fi := range q.aliveFaces {
		if !faces[fi].alive {
			continue
		}
		if split < 0 && fi >= from {
			split = write
		}
		q.aliveFaces[write] = fi
		write++
	}
	q.aliveFaces = q.aliveFaces[:write]
	if write == 0 {
		return
	}
	if split < 0 {
		split = 0
	}
	alive := q.aliveFaces

	assignRange := func(p int, pt vec3d, lo, hi int) bool {
		for k := lo; k < hi; k++ {
			fi := alive[k]
			f := &faces[fi]
			d := dotNoFMA(f.n, pt) - f.d
			if d > tol {
				ptNext[p] = -1
				if f.head < 0 {
					f.head = p
					f.tail = p
				} else {
					ptNext[f.tail] = p
					f.tail = p
				}
				if d > f.maxDist || (d == f.maxDist && (f.maxPt < 0 || p < f.maxPt)) {
					f.maxDist = d
					f.maxPt = p
				}
				q.outsideCount++
				return true
			}
		}
		return false
	}

	for _, p := range points {
		pt := pts[p]
		if !assignRange(p, pt, split, write) {
			assignRange(p, pt, 0, split)
		}
	}
}

func (q *meshQuickhull) furthest() (int, int) {
	bf, bp, bd := -1, -1, 0.0
	faces := q.faces
	for _, fi := range q.aliveFaces {
		f := &faces[fi]
		if !f.alive || f.maxPt < 0 {
			continue
		}
		d := f.maxDist
		p := f.maxPt
		if d > bd || (d == bd && bp >= 0 && p < bp) {
			bf, bp, bd = fi, p, d
		}
	}
	return bf, bp
}

func (q *meshQuickhull) addPoint(fi, eye int) bool {
	if cap(q.faceSeen) < len(q.faces) {
		q.faceSeen = make([]uint32, max(len(q.faces)*2, 64))
		q.seenGen = 0
	} else if len(q.faceSeen) < len(q.faces) {
		q.faceSeen = q.faceSeen[:len(q.faces)]
	}
	q.seenGen++
	if q.seenGen == 0 {
		clear(q.faceSeen)
		q.seenGen = 1
	}
	gen := q.seenGen
	faceSeen := q.faceSeen

	visible := append(q.visible[:0], fi)
	faceSeen[fi] = gen
	eyePt := q.pts[eye]
	negEps := -q.tol * 1e-6

	// Flood-fill all faces visible from or coplanar with eye.
	for i := 0; i < len(visible); i++ {
		f := q.faces[visible[i]]
		for e := range 3 {
			a, b := f.v[e], f.v[(e+1)%3]
			nb, ok := q.edge[[2]int{b, a}]
			if !ok || faceSeen[nb] == gen {
				continue
			}
			nf := &q.faces[nb]
			if !nf.alive {
				continue
			}
			if dotNoFMA(nf.n, eyePt)-nf.d > negEps {
				faceSeen[nb] = gen
				visible = append(visible, nb)
			}
		}
	}

	// Iteratively extract the horizon boundary and validate that:
	// (1) no vertex has out-degree > 1 (no pinches),
	// (2) every candidate cone face (a, b, eye) is non-degenerate and strictly outward from interior,
	// (3) walking the directed edges visits all horizon edges in one single closed cycle.
	// If (1) or (2) fails on an edge, absorb the adjacent kept face into visible and retry.
	// No hull state is mutated until all checks pass.
	horizon := q.horizon[:0]
	var ordered [][2]int
	for {
		horizon = horizon[:0]
		outDeg := make(map[int]int, len(visible)*2)
		nextMap := make(map[int]int, len(visible)*2)
		pinched := false
		for _, vi := range visible {
			f := q.faces[vi]
			for e := range 3 {
				a, b := f.v[e], f.v[(e+1)%3]
				nb, ok := q.edge[[2]int{b, a}]
				if ok && faceSeen[nb] == gen {
					continue
				}
				horizon = append(horizon, [2]int{a, b})
				outDeg[a]++
				if outDeg[a] > 1 {
					pinched = true
				} else {
					nextMap[a] = b
				}
			}
		}
		if len(horizon) < 3 {
			return false
		}

		expanded := false
		if pinched {
			for _, h := range horizon {
				if outDeg[h[0]] <= 1 && outDeg[h[1]] <= 1 {
					continue
				}
				if nb, ok := q.edge[[2]int{h[1], h[0]}]; ok && faceSeen[nb] != gen && q.faces[nb].alive {
					faceSeen[nb] = gen
					visible = append(visible, nb)
					expanded = true
				}
			}
			if !expanded {
				return false
			}
			continue
		}

		// Check single connected closed cycle starting from horizon[0][0].
		ordered = ordered[:0]
		cur := horizon[0][0]
		start := cur
		validCycle := true
		for step := range len(horizon) {
			if step > 0 && cur == start {
				validCycle = false
				break
			}
			nxt, ok := nextMap[cur]
			if !ok {
				validCycle = false
				break
			}
			ordered = append(ordered, [2]int{cur, nxt})
			cur = nxt
		}
		if !validCycle || cur != start || len(ordered) != len(horizon) {
			// Disconnected island horizon: refuse to corrupt hull topology.
			return false
		}

		// Verify every cone face (a, b, eye) has a valid unit outward normal.
		badFace := false
		for _, h := range ordered {
			if _, ok := q.faceNormal(h[0], h[1], eye); !ok {
				badFace = true
				if nb, ok := q.edge[[2]int{h[1], h[0]}]; ok && faceSeen[nb] != gen && q.faces[nb].alive {
					faceSeen[nb] = gen
					visible = append(visible, nb)
					expanded = true
				}
			}
		}
		if badFace {
			if !expanded {
				return false
			}
			continue
		}
		break
	}

	q.visible = visible
	q.horizon = append(q.horizon[:0], ordered...)

	orphans := q.orphans[:0]
	ptNext := q.ptNext
	for _, vi := range visible {
		f := &q.faces[vi]
		f.alive = false
		for p := f.head; p >= 0; p = ptNext[p] {
			q.outsideCount--
			if p != eye {
				orphans = append(orphans, p)
			}
		}
		f.head = -1
		f.tail = -1
		f.maxPt = -1
		f.maxDist = 0
		for e := range 3 {
			k := [2]int{f.v[e], f.v[(e+1)%3]}
			if q.edge[k] == vi {
				delete(q.edge, k)
			}
		}
	}
	q.orphans = orphans

	first := len(q.faces)
	for _, e := range q.horizon {
		q.addFace(e[0], e[1], eye)
	}
	q.assign(orphans, first)
	return true
}

func (q *meshQuickhull) buildMesh(lo, ext vec3d) (Mesh, error) {
	liveCount := 0
	for i := range q.faces {
		if q.faces[i].alive {
			liveCount++
		}
	}
	if liveCount < 4 {
		return Mesh{}, fmt.Errorf("%w: convex hull produced degenerate surface", ErrInvalidMesh)
	}

	var invX, invY, invZ float64
	if ext.x > 1e-12 {
		invX = 1.0 / ext.x
	}
	if ext.y > 1e-12 {
		invY = 1.0 / ext.y
	}
	if ext.z > 1e-12 {
		invZ = 1.0 / ext.z
	}

	// Box-project UVs along the dominant axis of each face's outward normal, normalized to [0, 1].
	projectUV := func(p math3d.Vec3, n vec3d) math3d.Vec2 {
		ax, ay, az := math.Abs(n.x), math.Abs(n.y), math.Abs(n.z)
		var u, v float64
		switch {
		case ax >= ay && ax >= az:
			u = (float64(p.Z) - lo.z) * invZ
			v = 1 - (float64(p.Y)-lo.y)*invY
			if n.x > 0 {
				u = 1 - u
			}
		case ay >= az:
			u = (float64(p.X) - lo.x) * invX
			v = (float64(p.Z) - lo.z) * invZ
			if n.y < 0 {
				v = 1 - v
			}
		default:
			u = (float64(p.X) - lo.x) * invX
			v = 1 - (float64(p.Y)-lo.y)*invY
			if n.z < 0 {
				u = 1 - u
			}
		}
		return math3d.Vec2{X: float32(u), Y: float32(v)}
	}

	b := newMeshBuilder(liveCount*3, liveCount*3)
	for i := range q.faces {
		f := &q.faces[i]
		if !f.alive {
			continue
		}
		n32 := f.n.toCleanVec3()
		pa, pb, pc := q.origPts[f.v[0]], q.origPts[f.v[1]], q.origPts[f.v[2]]
		ia := b.vertex(pa, n32, projectUV(pa, f.n))
		ib := b.vertex(pb, n32, projectUV(pb, f.n))
		ic := b.vertex(pc, n32, projectUV(pc, f.n))
		b.tri(ia, ib, ic)
	}
	return b.m, nil
}

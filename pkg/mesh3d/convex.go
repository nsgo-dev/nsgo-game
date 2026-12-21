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
	pts := make([]vec3d, len(points))
	lo := vec3d{math.Inf(1), math.Inf(1), math.Inf(1)}
	hi := vec3d{math.Inf(-1), math.Inf(-1), math.Inf(-1)}
	maxAbs := 0.0
	for i, p := range points {
		if !finite3(p) {
			return Mesh{}, fmt.Errorf("%w: convex hull point %d is not finite", ErrInvalidMesh, i)
		}
		d := vec3ToD(p)
		pts[i] = d
		lo = vec3d{min(lo.x, d.x), min(lo.y, d.y), min(lo.z, d.z)}
		hi = vec3d{max(hi.x, d.x), max(hi.y, d.y), max(hi.z, d.z)}
		maxAbs = max(maxAbs, math.Abs(d.x), math.Abs(d.y), math.Abs(d.z))
	}

	ext := hi.sub(lo)
	scale := max(ext.x, ext.y, ext.z)
	if scale <= 0 {
		return Mesh{}, fmt.Errorf("%w: convex hull points all coincide", ErrInvalidMesh)
	}
	tol := 1e-6 * (scale + maxAbs)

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

	qh := newMeshQuickhull(pts, tol)
	if dotNoFMA(pn, pts[i3].sub(pts[i0])) > 0 {
		i1, i2 = i2, i1
	}
	qh.addFace(i0, i1, i2)
	qh.addFace(i0, i3, i1)
	qh.addFace(i1, i3, i2)
	qh.addFace(i2, i3, i0)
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

	// Run unbounded quickhull, with rescan passes for knife-edge points.
	for range 8 {
		for {
			fi, eye := qh.furthest()
			if eye < 0 {
				break
			}
			if !qh.addPoint(fi, eye) {
				break
			}
			qh.isVert[eye] = true
		}
		missed := qh.orphans[:0]
		for i := range pts {
			if !qh.isVert[i] {
				missed = append(missed, i)
			}
		}
		qh.orphans = missed
		before := qh.outsideCount
		qh.assign(missed, 0)
		if qh.outsideCount == before {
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
	tol          float64
	faces        []qhFace
	aliveFaces   []int
	edge         map[[2]int]int
	isVert       []bool
	ptNext       []int
	outsideCount int

	visible  []int
	faceSeen []uint32
	seenGen  uint32
	horizon  [][2]int
	orphans  []int
}

func newMeshQuickhull(pts []vec3d, tol float64) *meshQuickhull {
	n := len(pts)
	return &meshQuickhull{
		pts:        pts,
		tol:        tol,
		faces:      make([]qhFace, 0, max(n*2, 16)),
		aliveFaces: make([]int, 0, max(n, 16)),
		edge:       make(map[[2]int]int, max(n*4, 32)),
		isVert:     make([]bool, n),
		ptNext:     make([]int, n),
		visible:    make([]int, 0, 64),
		horizon:    make([][2]int, 0, 64),
		orphans:    make([]int, 0, n),
	}
}

func (q *meshQuickhull) addFace(a, b, c int) int {
	cr := crossNoFMA(q.pts[b].sub(q.pts[a]), q.pts[c].sub(q.pts[a]))
	n, _ := unitVec3d(cr)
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
	return fi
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

	// Collect horizon edges strictly after the visible set is complete so no internal edge leaks into horizon.
	// Also guard against pinched horizon vertices (where a vertex appears more than once on the boundary)
	// by absorbing the unvisited face causing the pinch so the hull stays strictly manifold.
	horizon := q.horizon[:0]
	for {
		horizon = horizon[:0]
		outDeg := make(map[int]int, len(visible)*2)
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
				}
			}
		}
		if !pinched {
			break
		}
		// Absorb any non-visible face incident to a pinched vertex that shares an edge with the visible patch.
		expanded := false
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
		if !expanded || len(horizon) == 0 {
			break
		}
	}

	if len(horizon) < 3 {
		return false
	}
	q.visible = visible
	q.horizon = horizon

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
	for _, e := range horizon {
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
	projectUV := func(p, n vec3d) math3d.Vec2 {
		ax, ay, az := math.Abs(n.x), math.Abs(n.y), math.Abs(n.z)
		var u, v float64
		switch {
		case ax >= ay && ax >= az:
			u = (p.z - lo.z) * invZ
			v = 1 - (p.y-lo.y)*invY
			if n.x > 0 {
				u = 1 - u
			}
		case ay >= az:
			u = (p.x - lo.x) * invX
			v = (p.z - lo.z) * invZ
			if n.y < 0 {
				v = 1 - v
			}
		default:
			u = (p.x - lo.x) * invX
			v = 1 - (p.y-lo.y)*invY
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
		pa, pb, pc := q.pts[f.v[0]], q.pts[f.v[1]], q.pts[f.v[2]]
		ia := b.vertex(pa.toCleanVec3(), n32, projectUV(pa, f.n))
		ib := b.vertex(pb.toCleanVec3(), n32, projectUV(pb, f.n))
		ic := b.vertex(pc.toCleanVec3(), n32, projectUV(pc, f.n))
		b.tri(ia, ib, ic)
	}
	return b.m, nil
}

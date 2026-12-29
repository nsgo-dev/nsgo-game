package csg

import (
	"errors"
	"fmt"
	"math"
	"math/bits"
	"slices"
	"sync"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/mesh3d"
	"github.com/nsgo-dev/nsgo-game/pkg/physics3d"
)

// Op identifies a boolean constructive-solid-geometry operation.
type Op int

const (
	// OpUnion combines the volume of two solids (A ∪ B).
	OpUnion Op = iota
	// OpIntersection keeps only the volume shared by two solids (A ∩ B).
	OpIntersection
	// OpSubtract removes the volume of the second solid from the first (A \ B).
	OpSubtract
)

// String returns the canonical scene-file spelling of op.
func (op Op) String() string {
	switch op {
	case OpUnion:
		return "union"
	case OpIntersection:
		return "intersection"
	case OpSubtract:
		return "subtract"
	default:
		return fmt.Sprintf("Op(%d)", int(op))
	}
}

// ParseOp parses a scene-file CSG operation name ("union", "intersection", "subtract").
func ParseOp(s string) (Op, error) {
	switch s {
	case "union":
		return OpUnion, nil
	case "intersection":
		return OpIntersection, nil
	case "subtract":
		return OpSubtract, nil
	default:
		return 0, fmt.Errorf("%w: unknown operation %q", ErrInvalidInput, s)
	}
}

var (
	// ErrComplexityLimit is returned when a CSG operation exceeds internal BSP
	// depth or polygon budgets, protecting callers from stack overflow or OOM.
	ErrComplexityLimit = errors.New("csg: complexity limit exceeded")
	// ErrInvalidInput is returned when a shape parameter or mesh input is invalid.
	ErrInvalidInput = errors.New("csg: invalid input")

	errDepthLimit    = fmt.Errorf("%w: BSP depth exceeded %d levels", ErrComplexityLimit, maxBSPDepth)
	errPolygonBudget = fmt.Errorf("%w: boolean exceeded %d polygon operations; lower the segments or rings of high-resolution primitives", ErrComplexityLimit, maxPolygonBudget)
)

const (
	planeEps       = 1e-5
	vertexMergeEps = 1e-7
	minTriAreaSq   = 1e-12
	tJunctionEps   = 1e-4
	tJunctionParam = 1e-4
	// maxBSPDepth is a finite recursion guard set above the face count of every built-in primitive (the largest, a maximum-resolution capsule, has about 33,000 faces), so a convex primitive, which builds one BSP level per face, never fails on depth; in practice maxPolygonBudget stops any input long before this depth.
	maxBSPDepth = 1 << 16
	// maxPolygonBudget bounds the polygon classifications of one boolean. Building and clipping a convex run of n faces charges about n*n/2, so default-resolution primitives (a 24 x 12 sphere) fit, while primitives above roughly 1,400 faces exceed it and return errPolygonBudget.
	maxPolygonBudget = 1000000
	maxTJunctionFix  = 50000
	pivotSampleCount = 16
)

// float64 internal math types for numerically robust BSP splitting.
type v3 struct{ x, y, z float64 }

func v3From32(p math3d.Vec3) v3 { return v3{float64(p.X), float64(p.Y), float64(p.Z)} }
func (a v3) to32() math3d.Vec3  { return math3d.Vec3{X: float32(a.x), Y: float32(a.y), Z: float32(a.z)} }
func (a v3) add(b v3) v3        { return v3{a.x + b.x, a.y + b.y, a.z + b.z} }
func (a v3) sub(b v3) v3        { return v3{a.x - b.x, a.y - b.y, a.z - b.z} }
func (a v3) scale(s float64) v3 { return v3{a.x * s, a.y * s, a.z * s} }
func (a v3) neg() v3            { return v3{-a.x, -a.y, -a.z} }
func (a v3) dot(b v3) float64   { return a.x*b.x + a.y*b.y + a.z*b.z }
func (a v3) cross(b v3) v3 {
	return v3{
		a.y*b.z - a.z*b.y,
		a.z*b.x - a.x*b.z,
		a.x*b.y - a.y*b.x,
	}
}
func (a v3) lenSq() float64 { return a.x*a.x + a.y*a.y + a.z*a.z }
func (a v3) norm() (v3, bool) {
	l := math.Sqrt(a.lenSq())
	if l <= 1e-12 || math.IsNaN(l) || math.IsInf(l, 0) {
		return v3{}, false
	}
	inv := 1.0 / l
	return v3{a.x * inv, a.y * inv, a.z * inv}, true
}
func (a v3) lerp(b v3, t float64) v3 {
	return v3{
		a.x + (b.x-a.x)*t,
		a.y + (b.y-a.y)*t,
		a.z + (b.z-a.z)*t,
	}
}
func (a v3) finite() bool {
	return isFinite64(a.x) && isFinite64(a.y) && isFinite64(a.z)
}
func v3Less(a, b v3) bool {
	if a.x != b.x {
		return a.x < b.x
	}
	if a.y != b.y {
		return a.y < b.y
	}
	return a.z < b.z
}

type v2 struct{ x, y float64 }

func v2From32(p math3d.Vec2) v2 { return v2{float64(p.X), float64(p.Y)} }
func (a v2) to32() math3d.Vec2  { return math3d.Vec2{X: float32(a.x), Y: float32(a.y)} }
func (a v2) lerp(b v2, t float64) v2 {
	return v2{a.x + (b.x-a.x)*t, a.y + (b.y-a.y)*t}
}
func (a v2) finite() bool { return isFinite64(a.x) && isFinite64(a.y) }

func isFinite64(v float64) bool { return !math.IsNaN(v) && !math.IsInf(v, 0) }
func isFinite32(v float32) bool { return isFinite64(float64(v)) }

type vertex struct {
	pos v3
	nrm v3
	uv  v2
	// tint is one minus the vertex's linear RGBA color, so the zero value is opaque white and geometry made without colors carries none.
	tint tint
}

// tint is one minus a linear RGBA vertex color.
type tint [4]float32

func tintFromColor(c math3d.Vec4) tint {
	return tint{1 - c.X, 1 - c.Y, 1 - c.Z, 1 - c.W}
}

func (t tint) color() math3d.Vec4 {
	return math3d.Vec4{X: 1 - t[0], Y: 1 - t[1], Z: 1 - t[2], W: 1 - t[3]}
}

func (t tint) lerp(o tint, f float64) tint {
	if t == o {
		return t
	}
	var out tint
	for i := range t {
		out[i] = float32(float64(t[i]) + (float64(o[i])-float64(t[i]))*f)
	}
	return out
}

func (v vertex) flip() vertex {
	return vertex{pos: v.pos, nrm: v.nrm.neg(), uv: v.uv, tint: v.tint}
}

func (v vertex) interpolate(other vertex, t float64) vertex {
	n := v.nrm.lerp(other.nrm, t)
	if nn, ok := n.norm(); ok {
		n = nn
	} else {
		n = v.nrm
	}
	return vertex{
		pos:  v.pos.lerp(other.pos, t),
		nrm:  n,
		uv:   v.uv.lerp(other.uv, t),
		tint: v.tint.lerp(other.tint, t),
	}
}

// plane is a 3D plane defined by normal · p = w.
type plane struct {
	normal v3
	w      float64
}

func planeFromPoints(a, b, c v3) (plane, bool) {
	n, ok := b.sub(a).cross(c.sub(a)).norm()
	if !ok {
		return plane{}, false
	}
	return plane{normal: n, w: n.dot(a)}, true
}

func (p plane) flip() plane {
	return plane{normal: p.normal.neg(), w: -p.w}
}

// poly is a convex polygon with a material ID and supporting plane.
type poly struct {
	verts []vertex
	plane plane
	matID int
}

func newPoly(verts []vertex, matID int) (*poly, bool) {
	if len(verts) < 3 {
		return nil, false
	}
	// Remove consecutive duplicate vertices.
	cleaned := make([]vertex, 0, len(verts))
	for i := range verts {
		cur := verts[i]
		if !cur.pos.finite() {
			return nil, false
		}
		if len(cleaned) > 0 && cur.pos.sub(cleaned[len(cleaned)-1].pos).lenSq() <= vertexMergeEps*vertexMergeEps {
			continue
		}
		cleaned = append(cleaned, cur)
	}
	for len(cleaned) >= 2 && cleaned[0].pos.sub(cleaned[len(cleaned)-1].pos).lenSq() <= vertexMergeEps*vertexMergeEps {
		cleaned = cleaned[:len(cleaned)-1]
	}
	if len(cleaned) < 3 {
		return nil, false
	}
	// Compute Newell-like best-area normal across vertices so collinear leading vertices do not fail.
	var areaVec v3
	p0 := cleaned[0].pos
	for i := 1; i+1 < len(cleaned); i++ {
		areaVec = areaVec.add(cleaned[i].pos.sub(p0).cross(cleaned[i+1].pos.sub(p0)))
	}
	if areaVec.lenSq() <= minTriAreaSq {
		return nil, false
	}
	n, ok := areaVec.norm()
	if !ok {
		return nil, false
	}
	// Average w across vertices for better numerical centering.
	var wSum float64
	for _, v := range cleaned {
		wSum += n.dot(v.pos)
	}
	w := wSum / float64(len(cleaned))
	for i := range cleaned {
		if !cleaned[i].nrm.finite() {
			cleaned[i].nrm = n
		} else if nn, ok := cleaned[i].nrm.norm(); ok {
			cleaned[i].nrm = nn
		} else {
			cleaned[i].nrm = n
		}
		if !cleaned[i].uv.finite() {
			cleaned[i].uv = v2{}
		}
	}
	return &poly{
		verts: cleaned,
		plane: plane{normal: n, w: w},
		matID: matID,
	}, true
}

func (p *poly) clone() *poly {
	cp := make([]vertex, len(p.verts))
	copy(cp, p.verts)
	return &poly{verts: cp, plane: p.plane, matID: p.matID}
}

func (p *poly) flip() {
	slices.Reverse(p.verts)
	for i := range p.verts {
		p.verts[i] = p.verts[i].flip()
	}
	p.plane = p.plane.flip()
}

// plane classification flags.
const (
	clsCoplanar = 0
	clsFront    = 1
	clsBack     = 2
	clsSpanning = 3
)

func (pl plane) classifyPoly(p *poly) int {
	polyType := clsCoplanar
	for _, v := range p.verts {
		d := pl.normal.dot(v.pos) - pl.w
		if d < -planeEps {
			polyType |= clsBack
		} else if d > planeEps {
			polyType |= clsFront
		}
		if polyType == clsSpanning {
			return clsSpanning
		}
	}
	return polyType
}

// splitEdge computes the intersection vertex of edge (vi, vj) with plane pl
// using canonical endpoint ordering so adjacent polygons compute bit-identical
// split positions.
func (pl plane) splitEdge(vi, vj vertex) vertex {
	if v3Less(vj.pos, vi.pos) {
		di := pl.normal.dot(vj.pos) - pl.w
		dj := pl.normal.dot(vi.pos) - pl.w
		denom := dj - di
		var t float64
		if math.Abs(denom) > 1e-15 {
			t = -di / denom
		}
		if t < 0 {
			t = 0
		} else if t > 1 {
			t = 1
		}
		return vj.interpolate(vi, t)
	}
	di := pl.normal.dot(vi.pos) - pl.w
	dj := pl.normal.dot(vj.pos) - pl.w
	denom := dj - di
	var t float64
	if math.Abs(denom) > 1e-15 {
		t = -di / denom
	}
	if t < 0 {
		t = 0
	} else if t > 1 {
		t = 1
	}
	return vi.interpolate(vj, t)
}

// splitPoly splits p against pl, returning its classification and any front/back
// pieces when spanning (either may be nil if degenerate).
func (pl plane) splitPoly(p *poly) (cls int, frontPoly, backPoly *poly) {
	n := len(p.verts)
	var typesBuf [16]int
	var types []int
	if n <= len(typesBuf) {
		types = typesBuf[:n]
	} else {
		types = make([]int, n)
	}
	polyType := clsCoplanar
	for i, v := range p.verts {
		d := pl.normal.dot(v.pos) - pl.w
		t := clsCoplanar
		if d < -planeEps {
			t = clsBack
		} else if d > planeEps {
			t = clsFront
		}
		polyType |= t
		types[i] = t
	}
	if polyType != clsSpanning {
		return polyType, nil, nil
	}
	var fBuf, bBuf [17]vertex
	var fVerts, bVerts []vertex
	if n+1 <= len(fBuf) {
		fVerts = fBuf[:0]
		bVerts = bBuf[:0]
	} else {
		fVerts = make([]vertex, 0, n+1)
		bVerts = make([]vertex, 0, n+1)
	}
	for i := range n {
		j := i + 1
		if j == n {
			j = 0
		}
		ti, tj := types[i], types[j]
		vi, vj := p.verts[i], p.verts[j]
		if ti != clsBack {
			fVerts = append(fVerts, vi)
		}
		if ti != clsFront {
			bVerts = append(bVerts, vi)
		}
		if (ti | tj) == clsSpanning {
			mid := pl.splitEdge(vi, vj)
			fVerts = append(fVerts, mid)
			bVerts = append(bVerts, mid)
		}
	}
	fp, okF := newPoly(fVerts, p.matID)
	bp, okB := newPoly(bVerts, p.matID)
	if !okF && !okB {
		return clsCoplanar, nil, nil
	}
	if !okF {
		return clsBack, nil, bp
	}
	if !okB {
		return clsFront, fp, nil
	}
	return clsSpanning, fp, bp
}

type budget struct {
	ops int
	err error
}

func (b *budget) charge(n int) bool {
	if b.err != nil {
		return false
	}
	b.ops += n
	if b.ops > maxPolygonBudget {
		b.err = errPolygonBudget
		return false
	}
	return true
}

type bspNode struct {
	plane    plane
	hasPlane bool
	front    *bspNode
	back     *bspNode
	polygons []*poly
}

func buildBSP(polys []*poly, b *budget) (*bspNode, error) {
	if len(polys) == 0 {
		return &bspNode{}, nil
	}
	root := &bspNode{}
	root.build(polys, 0, b)
	if b.err != nil {
		return nil, b.err
	}
	return root, nil
}

// choosePivot selects a deterministic splitting plane from up to pivotSampleCount
// evenly spaced candidate polygons, minimizing splits and imbalance.
func choosePivot(polys []*poly) plane {
	n := len(polys)
	if n <= 3 {
		return polys[0].plane
	}
	samples := min(n, pivotSampleCount)
	bestPlane := polys[0].plane
	bestScore := math.MaxInt
	for s := range samples {
		idx := s * n / samples
		cand := polys[idx].plane
		var front, back, spanning int
		// Evaluate against a bounded deterministic sample when n is large.
		evalStep := 1
		if n > 256 {
			evalStep = n / 128
		}
		for i := 0; i < n; i += evalStep {
			switch cand.classifyPoly(polys[i]) {
			case clsFront:
				front++
			case clsBack:
				back++
			case clsSpanning:
				spanning++
			}
		}
		diff := front - back
		if diff < 0 {
			diff = -diff
		}
		score := spanning*3 + diff
		if score < bestScore {
			bestScore = score
			bestPlane = cand
			if score == 0 {
				break
			}
		}
	}
	return bestPlane
}

func (n *bspNode) build(polys []*poly, depth int, b *budget) {
	if len(polys) == 0 || b.err != nil {
		return
	}
	if depth >= maxBSPDepth {
		b.err = errDepthLimit
		return
	}
	if !b.charge(len(polys)) {
		return
	}
	if !n.hasPlane {
		n.plane = choosePivot(polys)
		n.hasPlane = true
	}
	var front, back []*poly
	for _, p := range polys {
		cls, fp, bp := n.plane.splitPoly(p)
		switch cls {
		case clsCoplanar:
			n.polygons = append(n.polygons, p)
		case clsFront:
			if fp != nil {
				front = append(front, fp)
			} else {
				front = append(front, p)
			}
		case clsBack:
			if bp != nil {
				back = append(back, bp)
			} else {
				back = append(back, p)
			}
		case clsSpanning:
			if fp != nil {
				front = append(front, fp)
			}
			if bp != nil {
				back = append(back, bp)
			}
		}
	}
	if len(front) > 0 {
		if n.front == nil {
			n.front = &bspNode{}
		}
		n.front.build(front, depth+1, b)
	}
	if len(back) > 0 {
		if n.back == nil {
			n.back = &bspNode{}
		}
		n.back.build(back, depth+1, b)
	}
}

func (n *bspNode) invert() {
	if n == nil {
		return
	}
	for _, p := range n.polygons {
		p.flip()
	}
	if n.hasPlane {
		n.plane = n.plane.flip()
	}
	n.front, n.back = n.back, n.front
	n.front.invert()
	n.back.invert()
}

// clipPolygons removes all polygons (or sub-polygons) inside the solid represented by n.
// When a spanning polygon's front and back halves both survive completely unclipped,
// the original unsplit polygon is returned to avoid spurious splits and T-junctions.
func (n *bspNode) clipPolygons(polys []*poly, depth int, b *budget) []*poly {
	if len(polys) == 0 || b.err != nil {
		return nil
	}
	if !n.hasPlane {
		return polys
	}
	if depth >= maxBSPDepth {
		b.err = errDepthLimit
		return nil
	}
	if !b.charge(len(polys)) {
		return nil
	}
	out := make([]*poly, 0, len(polys))
	for _, p := range polys {
		out = n.clipSingleInNode(p, depth, b, out)
		if b.err != nil {
			return nil
		}
	}
	return out
}

func (n *bspNode) clipPolygon(p *poly, depth int, b *budget, out []*poly) []*poly {
	if b.err != nil {
		return out
	}
	if !n.hasPlane {
		return append(out, p)
	}
	if depth >= maxBSPDepth {
		b.err = errDepthLimit
		return out
	}
	if !b.charge(1) {
		return out
	}
	return n.clipSingleInNode(p, depth, b, out)
}

func (n *bspNode) clipSingleInNode(p *poly, depth int, b *budget, out []*poly) []*poly {
	cls, fp, bp := n.plane.splitPoly(p)
	switch cls {
	case clsCoplanar:
		if n.plane.normal.dot(p.plane.normal) > 0 {
			if n.front != nil {
				return n.front.clipPolygon(p, depth+1, b, out)
			}
			return append(out, p)
		}
		if n.back != nil {
			return n.back.clipPolygon(p, depth+1, b, out)
		}
		return out
	case clsFront:
		q := p
		if fp != nil {
			q = fp
		}
		if n.front != nil {
			return n.front.clipPolygon(q, depth+1, b, out)
		}
		return append(out, q)
	case clsBack:
		q := p
		if bp != nil {
			q = bp
		}
		if n.back != nil {
			return n.back.clipPolygon(q, depth+1, b, out)
		}
		return out
	case clsSpanning:
		mark := len(out)
		if fp != nil {
			if n.front != nil {
				out = n.front.clipPolygon(fp, depth+1, b, out)
			} else {
				out = append(out, fp)
			}
		}
		mid := len(out)
		if bp != nil && n.back != nil && b.err == nil {
			out = n.back.clipPolygon(bp, depth+1, b, out)
		}
		// Recombine when both halves survived completely unmodified.
		if b.err == nil && fp != nil && bp != nil &&
			mid == mark+1 && out[mark] == fp &&
			len(out) == mid+1 && out[mid] == bp {
			out[mark] = p
			out = out[:mark+1]
		}
		return out
	}
	return out
}

func (n *bspNode) clipTo(other *bspNode, b *budget) {
	if n == nil || other == nil || b.err != nil {
		return
	}
	n.polygons = other.clipPolygons(n.polygons, 0, b)
	if n.front != nil {
		n.front.clipTo(other, b)
	}
	if n.back != nil {
		n.back.clipTo(other, b)
	}
}

func (n *bspNode) allPolygons(dst []*poly) []*poly {
	if n == nil {
		return dst
	}
	dst = append(dst, n.polygons...)
	dst = n.front.allPolygons(dst)
	dst = n.back.allPolygons(dst)
	return dst
}

// Solid is an immutable closed 3D geometry built from polygons carrying
// normals, UVs, and per-face material IDs.
type Solid struct {
	polys []*poly
}

// Empty returns an empty Solid containing no faces.
func Empty() *Solid {
	return &Solid{}
}

// IsEmpty reports whether s contains no geometry.
func (s *Solid) IsEmpty() bool {
	return s == nil || len(s.polys) == 0
}

// Clone returns a deep copy of s.
func (s *Solid) Clone() *Solid {
	if s == nil || len(s.polys) == 0 {
		return &Solid{}
	}
	cp := make([]*poly, len(s.polys))
	for i, p := range s.polys {
		cp[i] = p.clone()
	}
	return &Solid{polys: cp}
}

// WithMaterial returns a copy of s with every face assigned material ID matID.
func (s *Solid) WithMaterial(matID int) *Solid {
	cp := s.Clone()
	for _, p := range cp.polys {
		p.matID = matID
	}
	return cp
}

// Transform returns a copy of s transformed by the 4x4 affine matrix m.
// Normals are transformed by the cofactor matrix of m's upper 3x3 block and
// re-normalized; if m has a negative 3x3 determinant (mirroring), face winding
// is reversed so outward normals are preserved.
func (s *Solid) Transform(m math3d.Mat4) *Solid {
	if s == nil || len(s.polys) == 0 {
		return &Solid{}
	}
	// Column-major 3x3 entries in float64.
	a00, a10, a20 := float64(m[0]), float64(m[1]), float64(m[2])
	a01, a11, a21 := float64(m[4]), float64(m[5]), float64(m[6])
	a02, a12, a22 := float64(m[8]), float64(m[9]), float64(m[10])
	tx, ty, tz := float64(m[12]), float64(m[13]), float64(m[14])

	// Cofactor matrix (proportional to inverse transpose, det * M^-T).
	c00 := a11*a22 - a12*a21
	c10 := -(a01*a22 - a02*a21)
	c20 := a01*a12 - a02*a11

	c01 := -(a10*a22 - a12*a20)
	c11 := a00*a22 - a02*a20
	c21 := -(a00*a12 - a02*a10)

	c02 := a10*a21 - a11*a20
	c12 := -(a00*a21 - a01*a20)
	c22 := a00*a11 - a01*a10

	det := a00*c00 + a01*c01 + a02*c02
	if math.Abs(det) <= 1e-12 || !isFinite64(det) {
		return &Solid{}
	}
	negDet := det < 0
	sign := 1.0
	if negDet {
		sign = -1.0
	}

	out := make([]*poly, 0, len(s.polys))
	for _, p := range s.polys {
		verts := make([]vertex, len(p.verts))
		for i, v := range p.verts {
			px := a00*v.pos.x + a01*v.pos.y + a02*v.pos.z + tx
			py := a10*v.pos.x + a11*v.pos.y + a12*v.pos.z + ty
			pz := a20*v.pos.x + a21*v.pos.y + a22*v.pos.z + tz
			nx := sign * (c00*v.nrm.x + c01*v.nrm.y + c02*v.nrm.z)
			ny := sign * (c10*v.nrm.x + c11*v.nrm.y + c12*v.nrm.z)
			nz := sign * (c20*v.nrm.x + c21*v.nrm.y + c22*v.nrm.z)
			nrm, _ := (v3{nx, ny, nz}).norm()
			verts[i] = vertex{pos: v3{px, py, pz}, nrm: nrm, uv: v.uv, tint: v.tint}
		}
		if negDet {
			slices.Reverse(verts)
		}
		if np, ok := newPoly(verts, p.matID); ok {
			out = append(out, np)
		}
	}
	return &Solid{polys: out}
}

type aabb64 struct {
	min, max v3
	valid    bool
}

func (s *Solid) bounds64() aabb64 {
	if s == nil || len(s.polys) == 0 {
		return aabb64{}
	}
	first := s.polys[0].verts[0].pos
	b := aabb64{min: first, max: first, valid: true}
	for _, p := range s.polys {
		for _, v := range p.verts {
			if v.pos.x < b.min.x {
				b.min.x = v.pos.x
			}
			if v.pos.y < b.min.y {
				b.min.y = v.pos.y
			}
			if v.pos.z < b.min.z {
				b.min.z = v.pos.z
			}
			if v.pos.x > b.max.x {
				b.max.x = v.pos.x
			}
			if v.pos.y > b.max.y {
				b.max.y = v.pos.y
			}
			if v.pos.z > b.max.z {
				b.max.z = v.pos.z
			}
		}
	}
	return b
}

func (a aabb64) overlaps(b aabb64, eps float64) bool {
	if !a.valid || !b.valid {
		return false
	}
	return a.min.x <= b.max.x+eps && a.max.x+eps >= b.min.x &&
		a.min.y <= b.max.y+eps && a.max.y+eps >= b.min.y &&
		a.min.z <= b.max.z+eps && a.max.z+eps >= b.min.z
}

// Apply evaluates the boolean operation op on solids a and b.
func Apply(op Op, a, b *Solid) (*Solid, error) {
	switch op {
	case OpUnion:
		return a.Union(b)
	case OpIntersection:
		return a.Intersect(b)
	case OpSubtract:
		return a.Subtract(b)
	default:
		return nil, fmt.Errorf("%w: unknown op %v", ErrInvalidInput, op)
	}
}

// Union returns a new Solid representing a ∪ b.
func (s *Solid) Union(other *Solid) (*Solid, error) {
	if s.IsEmpty() {
		return other.Clone(), nil
	}
	if other.IsEmpty() {
		return s.Clone(), nil
	}
	if !s.bounds64().overlaps(other.bounds64(), planeEps*2) {
		if len(s.polys)+len(other.polys) > maxPolygonBudget {
			return nil, ErrComplexityLimit
		}
		a := s.Clone()
		b := other.Clone()
		return &Solid{polys: append(a.polys, b.polys...)}, nil
	}
	var bud budget
	a, err := buildBSP(s.Clone().polys, &bud)
	if err != nil {
		return nil, err
	}
	b, err := buildBSP(other.Clone().polys, &bud)
	if err != nil {
		return nil, err
	}
	a.clipTo(b, &bud)
	b.clipTo(a, &bud)
	b.invert()
	b.clipTo(a, &bud)
	b.invert()
	if bud.err != nil {
		return nil, bud.err
	}
	out := a.allPolygons(nil)
	out = b.allPolygons(out)
	return &Solid{polys: out}, nil
}

// Subtract returns a new Solid representing s \ other.
func (s *Solid) Subtract(other *Solid) (*Solid, error) {
	if s.IsEmpty() {
		return Empty(), nil
	}
	if other.IsEmpty() {
		return s.Clone(), nil
	}
	if !s.bounds64().overlaps(other.bounds64(), planeEps*2) {
		return s.Clone(), nil
	}
	var bud budget
	a, err := buildBSP(s.Clone().polys, &bud)
	if err != nil {
		return nil, err
	}
	b, err := buildBSP(other.Clone().polys, &bud)
	if err != nil {
		return nil, err
	}
	a.invert()
	a.clipTo(b, &bud)
	b.clipTo(a, &bud)
	b.invert()
	b.clipTo(a, &bud)
	b.invert()
	if bud.err != nil {
		return nil, bud.err
	}
	aPolys := a.allPolygons(nil)
	bPolys := b.allPolygons(nil)
	out := make([]*poly, 0, len(aPolys)+len(bPolys))
	for _, p := range aPolys {
		p.flip()
		out = append(out, p)
	}
	for _, p := range bPolys {
		p.flip()
		out = append(out, p)
	}
	return &Solid{polys: out}, nil
}

// Intersect returns a new Solid representing s ∩ other.
func (s *Solid) Intersect(other *Solid) (*Solid, error) {
	if s.IsEmpty() || other.IsEmpty() {
		return Empty(), nil
	}
	if !s.bounds64().overlaps(other.bounds64(), planeEps*2) {
		return Empty(), nil
	}
	var bud budget
	a, err := buildBSP(s.Clone().polys, &bud)
	if err != nil {
		return nil, err
	}
	b, err := buildBSP(other.Clone().polys, &bud)
	if err != nil {
		return nil, err
	}
	a.invert()
	b.clipTo(a, &bud)
	b.invert()
	a.clipTo(b, &bud)
	b.clipTo(a, &bud)
	if bud.err != nil {
		return nil, bud.err
	}
	aPolys := a.allPolygons(nil)
	bPolys := b.allPolygons(nil)
	out := make([]*poly, 0, len(aPolys)+len(bPolys))
	for _, p := range aPolys {
		p.flip()
		out = append(out, p)
	}
	for _, p := range bPolys {
		p.flip()
		out = append(out, p)
	}
	return &Solid{polys: out}, nil
}

// FromMesh builds a Solid from an arbitrary mesh3d.Mesh, assigning matID to
// all triangles. Degenerate zero-area triangles are skipped; missing normals
// are computed from triangle winding and missing UVs default to planar
// projections. The mesh's LinearColors, when it has one per position, are
// kept as vertex colors and interpolated where faces are split; ToMesh
// returns them, with opaque white on faces from solids without colors.
func FromMesh(m mesh3d.Mesh, matID int) (*Solid, error) {
	return FromMeshPartialUVs(m, nil, matID)
}

// FromMeshPartialUVs is FromMesh for a mesh whose UVs only some vertices have. hasUV holds one entry per position: a vertex whose entry is true keeps its UV from m.UVs, and every other vertex gets the planar projection FromMesh gives a mesh without UVs, so its triangle corners match those of the same mesh without UVs exactly. m must then have one UV per position; the UVs of vertices without one are ignored. A nil hasUV makes it FromMesh.
func FromMeshPartialUVs(m mesh3d.Mesh, hasUV []bool, matID int) (*Solid, error) {
	if len(m.Positions) == 0 {
		return Empty(), nil
	}
	if err := m.Validate(); err != nil {
		return nil, fmt.Errorf("%w: %w", ErrInvalidInput, err)
	}
	if hasUV != nil && (len(hasUV) != len(m.Positions) || len(m.UVs) != len(m.Positions)) {
		return nil, fmt.Errorf("%w: %d UV flags and %d UVs for %d positions", ErrInvalidInput, len(hasUV), len(m.UVs), len(m.Positions))
	}
	hasNormals := len(m.Normals) == len(m.Positions)
	hasUVs := len(m.UVs) == len(m.Positions)
	hasColors := len(m.LinearColors) == len(m.Positions)

	vertexAt := func(idx uint32, faceN v3) vertex {
		pos := v3From32(m.Positions[idx])
		nrm := faceN
		if hasNormals {
			if n, ok := v3From32(m.Normals[idx]).norm(); ok {
				nrm = n
			}
		}
		var uv v2
		if hasUVs && (hasUV == nil || hasUV[idx]) {
			uv = v2From32(m.UVs[idx])
		} else {
			uv = boxProjectUV(pos, faceN)
		}
		v := vertex{pos: pos, nrm: nrm, uv: uv}
		if hasColors {
			v.tint = tintFromColor(m.LinearColors[idx])
		}
		return v
	}

	var polys []*poly
	addTri := func(ia, ib, ic uint32) bool {
		pa, pb, pc := v3From32(m.Positions[ia]), v3From32(m.Positions[ib]), v3From32(m.Positions[ic])
		pl, ok := planeFromPoints(pa, pb, pc)
		if !ok {
			return true
		}
		verts := []vertex{
			vertexAt(ia, pl.normal),
			vertexAt(ib, pl.normal),
			vertexAt(ic, pl.normal),
		}
		if p, ok := newPoly(verts, matID); ok {
			if len(polys) >= maxPolygonBudget {
				return false
			}
			polys = append(polys, p)
		}
		return true
	}

	if len(m.Indices) > 0 {
		for i := 0; i+2 < len(m.Indices); i += 3 {
			if !addTri(m.Indices[i], m.Indices[i+1], m.Indices[i+2]) {
				return nil, ErrComplexityLimit
			}
		}
	} else {
		for i := 0; i+2 < len(m.Positions); i += 3 {
			if !addTri(uint32(i), uint32(i+1), uint32(i+2)) {
				return nil, ErrComplexityLimit
			}
		}
	}
	return &Solid{polys: polys}, nil
}

// boxProjectUV projects pos onto the dominant axis plane of normal n.
func boxProjectUV(pos, n v3) v2 {
	ax, ay, az := math.Abs(n.x), math.Abs(n.y), math.Abs(n.z)
	switch {
	case ay >= ax && ay >= az:
		return v2{pos.x, pos.z}
	case ax >= ay && ax >= az:
		return v2{pos.z, pos.y}
	default:
		return v2{pos.x, pos.y}
	}
}

// Result holds the triangulated mesh and per-triangle material IDs produced by
// Solid.ToMesh.
type Result struct {
	// Mesh is the combined indexed mesh3d.Mesh with Positions, Normals, UVs, and Indices, plus LinearColors when a mesh passed to FromMesh had colors that are not all opaque white.
	Mesh mesh3d.Mesh
	// MaterialIDs holds one material ID per triangle in Mesh (len(MaterialIDs) == len(Mesh.Indices)/3).
	MaterialIDs []int
}

// SubMesh is the slice of a Result belonging to a single material ID.
type SubMesh struct {
	MaterialID int
	Mesh       mesh3d.Mesh
}

// SubMeshes partitions r into one SubMesh per distinct material ID, ordered by
// ascending MaterialID.
func (r Result) SubMeshes() []SubMesh {
	triCount := len(r.Mesh.Indices) / 3
	if triCount == 0 || len(r.MaterialIDs) != triCount {
		return nil
	}
	byMat := make(map[int][]int)
	for ti, mid := range r.MaterialIDs {
		byMat[mid] = append(byMat[mid], ti)
	}
	ids := make([]int, 0, len(byMat))
	for id := range byMat {
		ids = append(ids, id)
	}
	slices.Sort(ids)

	parts := make([]SubMesh, 0, len(ids))
	for _, mid := range ids {
		tris := byMat[mid]
		var sm mesh3d.Mesh
		remap := make(map[uint32]uint32, len(tris)*3)
		for _, ti := range tris {
			ia, ib, ic := r.Mesh.Indices[ti*3], r.Mesh.Indices[ti*3+1], r.Mesh.Indices[ti*3+2]
			if int(ia) >= len(r.Mesh.Positions) || int(ib) >= len(r.Mesh.Positions) || int(ic) >= len(r.Mesh.Positions) {
				continue
			}
			for _, oldIdx := range [3]uint32{ia, ib, ic} {
				newIdx, ok := remap[oldIdx]
				if !ok {
					newIdx = uint32(len(sm.Positions))
					remap[oldIdx] = newIdx
					sm.Positions = append(sm.Positions, r.Mesh.Positions[oldIdx])
					if len(r.Mesh.Normals) == len(r.Mesh.Positions) {
						sm.Normals = append(sm.Normals, r.Mesh.Normals[oldIdx])
					}
					if len(r.Mesh.UVs) == len(r.Mesh.Positions) {
						sm.UVs = append(sm.UVs, r.Mesh.UVs[oldIdx])
					}
					if len(r.Mesh.LinearColors) == len(r.Mesh.Positions) {
						sm.LinearColors = append(sm.LinearColors, r.Mesh.LinearColors[oldIdx])
					}
				}
				sm.Indices = append(sm.Indices, newIdx)
			}
		}
		if len(sm.Indices) > 0 {
			parts = append(parts, SubMesh{MaterialID: mid, Mesh: sm})
		}
	}
	return parts
}

type tri64 struct {
	v     [3]vertex
	matID int
}

// ToMesh triangulates s, heals T-junctions for watertight boundaries, and
// returns a deterministic Result with valid finite Positions, Normals, UVs,
type csgQKey struct{ x, y, z int64 }

type csgCellKey struct{ cx, cy, cz int64 }

type csgQueuedTri struct {
	tri tri64
	vid [3]int
}

type csgEdgeEntry struct {
	key   uint64 // edgeID + 1 (0 = empty)
	count int32
}

type csgCellEntry struct {
	key  csgCellKey
	head int32 // 1-based index into uniquePts (0 = empty)
}

type csgToMeshScratch struct {
	tris      []tri64
	vertSlots []uint32
	qKeys     []csgQKey
	qSlots    []uint32
	uniquePts []v3
	edges     []csgEdgeEntry
	edgeLen   int
	queue     []csgQueuedTri
	cells     []csgCellEntry
	cellNext  []int32
	healOut   []tri64
}

var csgToMeshPool = sync.Pool{New: func() any { return new(csgToMeshScratch) }}

func csgNextPow2(n int) int {
	if n <= 16 {
		return 16
	}
	return 1 << bits.Len(uint(n-1))
}

func csgHash3I64(x, y, z int64) uint64 {
	const k1 = 0x9e3779b97f4a7c15
	const k2 = 0xbf58476d1ce4e5b9
	const k3 = 0x94d049bb133111eb
	h := (uint64(x) * k1) ^ (uint64(y) * k2) ^ (uint64(z) * k3)
	h ^= h >> 30
	h *= k2
	h ^= h >> 27
	return h
}

func csgHashU64(k uint64) uint64 {
	h := k ^ (k >> 30)
	h *= 0xbf58476d1ce4e5b9
	h ^= h >> 27
	h *= 0x94d049bb133111eb
	h ^= h >> 31
	return h
}

func csgHashVertPNU(p, n math3d.Vec3, uv math3d.Vec2) uint64 {
	const k1 = 0x9e3779b97f4a7c15
	const k2 = 0xbf58476d1ce4e5b9
	const k3 = 0x94d049bb133111eb
	h := uint64(math.Float32bits(p.X)) | (uint64(math.Float32bits(p.Y)) << 32)
	h = (h ^ (uint64(math.Float32bits(p.Z)) | (uint64(math.Float32bits(n.X)) << 32))) * k1
	h = (h ^ (uint64(math.Float32bits(n.Y)) | (uint64(math.Float32bits(n.Z)) << 32))) * k2
	h = (h ^ (uint64(math.Float32bits(uv.X)) | (uint64(math.Float32bits(uv.Y)) << 32))) * k3
	h ^= h >> 30
	h *= k2
	h ^= h >> 27
	return h
}

func csgEdgeAdd(table *[]csgEdgeEntry, used *int, id uint64, delta int32) {
	k := id + 1
	if (*used)*2 >= len(*table) {
		next := make([]csgEdgeEntry, len(*table)*2)
		mask := uint64(len(next) - 1)
		for _, e := range *table {
			if e.key == 0 {
				continue
			}
			h := csgHashU64(e.key-1) & mask
			for next[h].key != 0 {
				h = (h + 1) & mask
			}
			next[h] = e
		}
		*table = next
	}
	t := *table
	mask := uint64(len(t) - 1)
	h := csgHashU64(id) & mask
	for {
		ek := t[h].key
		if ek == 0 {
			t[h] = csgEdgeEntry{key: k, count: delta}
			*used++
			return
		}
		if ek == k {
			t[h].count += delta
			return
		}
		h = (h + 1) & mask
	}
}

func csgEdgeGet(t []csgEdgeEntry, id uint64) int32 {
	k := id + 1
	mask := uint64(len(t) - 1)
	h := csgHashU64(id) & mask
	for {
		ek := t[h].key
		if ek == 0 {
			return 0
		}
		if ek == k {
			return t[h].count
		}
		h = (h + 1) & mask
	}
}

func csgRehashVertSlots(slots []uint32, pos, nrm []math3d.Vec3, uv []math3d.Vec2) []uint32 {
	next := make([]uint32, len(slots)*2)
	mask := uint64(len(next) - 1)
	for id := range pos {
		h := csgHashVertPNU(pos[id], nrm[id], uv[id]) & mask
		for next[h] != 0 {
			h = (h + 1) & mask
		}
		next[h] = uint32(id) + 1
	}
	return next
}

// Indices, and per-triangle MaterialIDs, plus LinearColors when any vertex
// carries a color other than opaque white.
func (s *Solid) ToMesh() Result {
	if s.IsEmpty() {
		return Result{}
	}
	sc := csgToMeshPool.Get().(*csgToMeshScratch)
	defer func() {
		if cap(sc.tris) <= 65536 && cap(sc.vertSlots) <= 131072 && cap(sc.edges) <= 262144 && cap(sc.queue) <= 65536 {
			csgToMeshPool.Put(sc)
		}
	}()

	if cap(sc.tris) < len(s.polys) {
		sc.tris = make([]tri64, 0, len(s.polys))
	} else {
		sc.tris = sc.tris[:0]
	}
	tris := sc.tris
	for _, p := range s.polys {
		if len(p.verts) < 3 {
			continue
		}
		v0 := p.verts[0]
		for i := 1; i+1 < len(p.verts); i++ {
			v1, v2 := p.verts[i], p.verts[i+1]
			cross := v1.pos.sub(v0.pos).cross(v2.pos.sub(v0.pos))
			if cross.lenSq() <= minTriAreaSq {
				continue
			}
			tris = append(tris, tri64{v: [3]vertex{v0, v1, v2}, matID: p.matID})
		}
	}
	sc.tris = tris
	if len(tris) == 0 {
		return Result{}
	}
	tris = healTJunctionsWithScratch(tris, sc)

	colored := false
	for _, t := range tris {
		if t.v[0].tint != (tint{}) || t.v[1].tint != (tint{}) || t.v[2].tint != (tint{}) {
			colored = true
			break
		}
	}

	// Deduplicate identical (position, normal, uv, color) vertices deterministically.
	type vertKey struct {
		px, py, pz uint32
		nx, ny, nz uint32
		u, v       uint32
		tint       [4]uint32
	}
	cleanZero := func(f float32) float32 {
		if f == 0 {
			return 0
		}
		return f
	}
	cleanVec3 := func(v math3d.Vec3) math3d.Vec3 {
		return math3d.Vec3{X: cleanZero(v.X), Y: cleanZero(v.Y), Z: cleanZero(v.Z)}
	}
	cleanVec2 := func(v math3d.Vec2) math3d.Vec2 {
		return math3d.Vec2{X: cleanZero(v.X), Y: cleanZero(v.Y)}
	}

	vertCap := max(16, len(tris))
	var res Result
	res.Mesh.Positions = make([]math3d.Vec3, 0, vertCap)
	res.Mesh.Normals = make([]math3d.Vec3, 0, vertCap)
	res.Mesh.UVs = make([]math3d.Vec2, 0, vertCap)
	var vertSlots []uint32
	var vertMask uint64
	var vertMap map[vertKey]uint32
	if colored {
		res.Mesh.LinearColors = make([]math3d.Vec4, 0, vertCap)
		vertMap = make(map[vertKey]uint32, vertCap)
	} else {
		needSlots := csgNextPow2(vertCap * 2)
		if cap(sc.vertSlots) < needSlots {
			sc.vertSlots = make([]uint32, needSlots)
		} else {
			sc.vertSlots = sc.vertSlots[:needSlots]
			clear(sc.vertSlots)
		}
		vertSlots = sc.vertSlots
		vertMask = uint64(len(vertSlots) - 1)
	}
	res.Mesh.Indices = make([]uint32, 0, len(tris)*3)
	res.MaterialIDs = make([]int, 0, len(tris))

	for _, t := range tris {
		pa, pb, pc := t.v[0].pos.to32(), t.v[1].pos.to32(), t.v[2].pos.to32()
		// Verify triangle remains non-degenerate after float32 conversion.
		e1 := pb.Sub(pa)
		e2 := pc.Sub(pa)
		fn := e1.Cross(e2)
		if fn.LenSq() <= 1e-12 {
			continue
		}
		fnUnit := fn.Norm()
		var idx [3]uint32
		valid := true
		for k := range 3 {
			pos := t.v[k].pos.to32()
			nrm := t.v[k].nrm.to32()
			uv := t.v[k].uv.to32()
			if !isFinite32(pos.X) || !isFinite32(pos.Y) || !isFinite32(pos.Z) {
				valid = false
				break
			}
			if !isFinite32(nrm.X) || !isFinite32(nrm.Y) || !isFinite32(nrm.Z) || nrm.LenSq() <= 1e-10 {
				nrm = fnUnit
			} else {
				nrm = nrm.Norm()
			}
			if !isFinite32(uv.X) || !isFinite32(uv.Y) {
				uv = math3d.Vec2{}
			}
			pos = cleanVec3(pos)
			nrm = cleanVec3(nrm)
			uv = cleanVec2(uv)
			var id uint32
			if !colored {
				if len(res.Mesh.Positions)*2 >= len(vertSlots) {
					vertSlots = csgRehashVertSlots(vertSlots, res.Mesh.Positions, res.Mesh.Normals, res.Mesh.UVs)
					sc.vertSlots = vertSlots
					vertMask = uint64(len(vertSlots) - 1)
				}
				h := csgHashVertPNU(pos, nrm, uv) & vertMask
				for {
					entry := vertSlots[h]
					if entry == 0 {
						id = uint32(len(res.Mesh.Positions))
						vertSlots[h] = id + 1
						res.Mesh.Positions = append(res.Mesh.Positions, pos)
						res.Mesh.Normals = append(res.Mesh.Normals, nrm)
						res.Mesh.UVs = append(res.Mesh.UVs, uv)
						break
					}
					cand := entry - 1
					if res.Mesh.Positions[cand] == pos && res.Mesh.Normals[cand] == nrm && res.Mesh.UVs[cand] == uv {
						id = cand
						break
					}
					h = (h + 1) & vertMask
				}
			} else {
				vt := t.v[k].tint
				for i := range vt {
					if !isFinite32(vt[i]) {
						vt[i] = 0
					}
					vt[i] = cleanZero(vt[i])
				}
				key := vertKey{
					px: math.Float32bits(pos.X), py: math.Float32bits(pos.Y), pz: math.Float32bits(pos.Z),
					nx: math.Float32bits(nrm.X), ny: math.Float32bits(nrm.Y), nz: math.Float32bits(nrm.Z),
					u: math.Float32bits(uv.X), v: math.Float32bits(uv.Y),
					tint: [4]uint32{math.Float32bits(vt[0]), math.Float32bits(vt[1]), math.Float32bits(vt[2]), math.Float32bits(vt[3])},
				}
				var ok bool
				id, ok = vertMap[key]
				if !ok {
					id = uint32(len(res.Mesh.Positions))
					vertMap[key] = id
					res.Mesh.Positions = append(res.Mesh.Positions, pos)
					res.Mesh.Normals = append(res.Mesh.Normals, nrm)
					res.Mesh.UVs = append(res.Mesh.UVs, uv)
					res.Mesh.LinearColors = append(res.Mesh.LinearColors, vt.color())
				}
			}
			idx[k] = id
		}
		if !valid || idx[0] == idx[1] || idx[1] == idx[2] || idx[2] == idx[0] {
			continue
		}
		res.Mesh.Indices = append(res.Mesh.Indices, idx[0], idx[1], idx[2])
		res.MaterialIDs = append(res.MaterialIDs, t.matID)
	}
	return res
}

// healTJunctions subdivides any triangle edge that passes through another
// triangle's vertex, closing T-junctions left by BSP clipping so watertight
// inputs yield true 2-manifold triangle meshes.
func healTJunctions(tris []tri64) []tri64 {
	if len(tris) < 2 || len(tris) > maxTJunctionFix {
		return tris
	}
	sc := csgToMeshPool.Get().(*csgToMeshScratch)
	defer func() {
		if cap(sc.vertSlots) <= 1<<18 && cap(sc.qSlots) <= 1<<18 && cap(sc.tris) <= 1<<17 {
			csgToMeshPool.Put(sc)
		}
	}()
	return healTJunctionsWithScratch(tris, sc)
}

func healTJunctionsWithScratch(tris []tri64, sc *csgToMeshScratch) []tri64 {
	if len(tris) < 2 || len(tris) > maxTJunctionFix {
		return tris
	}
	// Collect unique 3D vertex positions using a quantized weld grid.
	const (
		quant        = 1e5
		maxHealCoord = 1e9
	)
	for _, t := range tris {
		for k := range 3 {
			p := t.v[k].pos
			if !p.finite() || math.Abs(p.x) > maxHealCoord || math.Abs(p.y) > maxHealCoord || math.Abs(p.z) > maxHealCoord {
				return tris
			}
		}
	}
	qPos := func(p v3) csgQKey {
		return csgQKey{
			x: int64(math.Round(p.x * quant)),
			y: int64(math.Round(p.y * quant)),
			z: int64(math.Round(p.z * quant)),
		}
	}
	edgeID := func(a, b int) uint64 {
		return (uint64(uint32(a)) << 32) | uint64(uint32(b))
	}

	nTris := len(tris)
	qSlotsNeed := csgNextPow2(nTris * 4)
	if cap(sc.qSlots) < qSlotsNeed {
		sc.qSlots = make([]uint32, qSlotsNeed)
	} else {
		sc.qSlots = sc.qSlots[:qSlotsNeed]
		clear(sc.qSlots)
	}
	qSlots := sc.qSlots
	qMask := uint64(len(qSlots) - 1)
	if cap(sc.qKeys) < nTris*2 {
		sc.qKeys = make([]csgQKey, 0, nTris*2)
	} else {
		sc.qKeys = sc.qKeys[:0]
	}
	qKeys := sc.qKeys
	if cap(sc.uniquePts) < nTris*2 {
		sc.uniquePts = make([]v3, 0, nTris*2)
	} else {
		sc.uniquePts = sc.uniquePts[:0]
	}
	uniquePts := sc.uniquePts

	edgeSlotsNeed := csgNextPow2(nTris * 6)
	if cap(sc.edges) < edgeSlotsNeed {
		sc.edges = make([]csgEdgeEntry, edgeSlotsNeed)
	} else {
		sc.edges = sc.edges[:edgeSlotsNeed]
		clear(sc.edges)
	}
	sc.edgeLen = 0

	if cap(sc.queue) < nTris {
		sc.queue = make([]csgQueuedTri, nTris)
	} else {
		sc.queue = sc.queue[:nTris]
	}
	queue := sc.queue

	for ti, t := range tris {
		var vid [3]int
		for k := range 3 {
			qk := qPos(t.v[k].pos)
			if len(qKeys)*2 >= len(qSlots) {
				next := make([]uint32, len(qSlots)*2)
				nmask := uint64(len(next) - 1)
				for id, existing := range qKeys {
					h := csgHash3I64(existing.x, existing.y, existing.z) & nmask
					for next[h] != 0 {
						h = (h + 1) & nmask
					}
					next[h] = uint32(id) + 1
				}
				qSlots = next
				sc.qSlots = qSlots
				qMask = nmask
			}
			h := csgHash3I64(qk.x, qk.y, qk.z) & qMask
			var id int
			for {
				entry := qSlots[h]
				if entry == 0 {
					id = len(uniquePts)
					qSlots[h] = uint32(id) + 1
					qKeys = append(qKeys, qk)
					uniquePts = append(uniquePts, t.v[k].pos)
					break
				}
				if qKeys[entry-1] == qk {
					id = int(entry - 1)
					break
				}
				h = (h + 1) & qMask
			}
			vid[k] = id
		}
		csgEdgeAdd(&sc.edges, &sc.edgeLen, edgeID(vid[0], vid[1]), 1)
		csgEdgeAdd(&sc.edges, &sc.edgeLen, edgeID(vid[1], vid[2]), 1)
		csgEdgeAdd(&sc.edges, &sc.edgeLen, edgeID(vid[2], vid[0]), 1)
		queue[ti] = csgQueuedTri{tri: t, vid: vid}
	}
	sc.qKeys = qKeys
	sc.uniquePts = uniquePts

	// Fast exit for already-watertight solids: if every directed half-edge has
	// a matching opposite half-edge, no T-junctions can exist.
	hasUnmatched := false
	for ti := range queue {
		vid := queue[ti].vid
		if (vid[0] != vid[1] && csgEdgeGet(sc.edges, edgeID(vid[1], vid[0])) < csgEdgeGet(sc.edges, edgeID(vid[0], vid[1]))) ||
			(vid[1] != vid[2] && csgEdgeGet(sc.edges, edgeID(vid[2], vid[1])) < csgEdgeGet(sc.edges, edgeID(vid[1], vid[2]))) ||
			(vid[2] != vid[0] && csgEdgeGet(sc.edges, edgeID(vid[0], vid[2])) < csgEdgeGet(sc.edges, edgeID(vid[2], vid[0]))) {
			hasUnmatched = true
			break
		}
	}
	if !hasUnmatched {
		return tris
	}

	// Build a flat linked-list spatial hash over uniquePts so each edge only checks
	// nearby points without per-cell slice allocations. Inserting in reverse preserves
	// ascending index traversal order.
	var bMin, bMax v3
	bMin, bMax = uniquePts[0], uniquePts[0]
	for _, p := range uniquePts[1:] {
		bMin.x, bMin.y, bMin.z = min(bMin.x, p.x), min(bMin.y, p.y), min(bMin.z, p.z)
		bMax.x, bMax.y, bMax.z = max(bMax.x, p.x), max(bMax.y, p.y), max(bMax.z, p.z)
	}
	extent := max(bMax.x-bMin.x, max(bMax.y-bMin.y, bMax.z-bMin.z))
	cellSize := max(extent/16.0, 0.25)
	invCell := 1.0 / cellSize

	cellSlotsNeed := csgNextPow2(len(uniquePts) * 2)
	if cap(sc.cells) < cellSlotsNeed {
		sc.cells = make([]csgCellEntry, cellSlotsNeed)
	} else {
		sc.cells = sc.cells[:cellSlotsNeed]
		clear(sc.cells)
	}
	cells := sc.cells
	cellMask := uint64(len(cells) - 1)
	if cap(sc.cellNext) < len(uniquePts) {
		sc.cellNext = make([]int32, len(uniquePts))
	} else {
		sc.cellNext = sc.cellNext[:len(uniquePts)]
	}
	cellNext := sc.cellNext

	for i := len(uniquePts) - 1; i >= 0; i-- {
		p := uniquePts[i]
		ck := csgCellKey{
			cx: int64(math.Floor(p.x * invCell)),
			cy: int64(math.Floor(p.y * invCell)),
			cz: int64(math.Floor(p.z * invCell)),
		}
		h := csgHash3I64(ck.cx, ck.cy, ck.cz) & cellMask
		for {
			if cells[h].head == 0 {
				cellNext[i] = 0
				cells[h] = csgCellEntry{key: ck, head: int32(i + 1)}
				break
			}
			if cells[h].key == ck {
				cellNext[i] = cells[h].head
				cells[h].head = int32(i + 1)
				break
			}
			h = (h + 1) & cellMask
		}
	}

	if cap(sc.healOut) < nTris {
		sc.healOut = make([]tri64, 0, nTris)
	} else {
		sc.healOut = sc.healOut[:0]
	}
	out := sc.healOut
	splits := 0
	const maxSplits = maxTJunctionFix

	for head := 0; head < len(queue); head++ {
		item := queue[head]
		t := item.tri
		split := false
		if splits < maxSplits {
			vid := item.vid
			for e := range 3 {
				e1 := (e + 1) % 3
				e2 := (e + 2) % 3
				qa, qb, qc := vid[e], vid[e1], vid[e2]
				// Only unmatched half-edges can be T-junctions; already-sealed shared edges need no healing and skipping them also prevents split cycles on newly created diagonals.
				if qa == qb || csgEdgeGet(sc.edges, edgeID(qb, qa)) >= csgEdgeGet(sc.edges, edgeID(qa, qb)) {
					continue
				}
				va := t.v[e]
				vb := t.v[e1]
				vc := t.v[e2]
				ab := vb.pos.sub(va.pos)
				abLenSq := ab.lenSq()
				if abLenSq <= 1e-10 {
					continue
				}
				minX := min(va.pos.x, vb.pos.x) - tJunctionEps
				maxX := max(va.pos.x, vb.pos.x) + tJunctionEps
				minY := min(va.pos.y, vb.pos.y) - tJunctionEps
				maxY := max(va.pos.y, vb.pos.y) + tJunctionEps
				minZ := min(va.pos.z, vb.pos.z) - tJunctionEps
				maxZ := max(va.pos.z, vb.pos.z) + tJunctionEps

				cx0, cx1 := int64(math.Floor(minX*invCell)), int64(math.Floor(maxX*invCell))
				cy0, cy1 := int64(math.Floor(minY*invCell)), int64(math.Floor(maxY*invCell))
				cz0, cz1 := int64(math.Floor(minZ*invCell)), int64(math.Floor(maxZ*invCell))

				// Guard against huge edges spanning too many cells.
				if (cx1-cx0+1)*(cy1-cy0+1)*(cz1-cz0+1) > 512 {
					continue
				}

				bestT := 2.0
				var bestPt v3
				bestVID := -1
				found := false
				for cx := cx0; cx <= cx1; cx++ {
					for cy := cy0; cy <= cy1; cy++ {
						for cz := cz0; cz <= cz1; cz++ {
							ck := csgCellKey{cx, cy, cz}
							ch := csgHash3I64(cx, cy, cz) & cellMask
							var cur int32
							for {
								if cells[ch].head == 0 {
									break
								}
								if cells[ch].key == ck {
									cur = cells[ch].head
									break
								}
								ch = (ch + 1) & cellMask
							}
							for ; cur != 0; cur = cellNext[cur-1] {
								pi := int(cur - 1)
								if pi == qa || pi == qb || pi == qc {
									continue
								}
								p := uniquePts[pi]
								if p.x < minX || p.x > maxX || p.y < minY || p.y > maxY || p.z < minZ || p.z > maxZ {
									continue
								}
								ap := p.sub(va.pos)
								u := ap.dot(ab) / abLenSq
								if u <= tJunctionParam || u >= 1.0-tJunctionParam {
									continue
								}
								proj := va.pos.add(ab.scale(u))
								if p.sub(proj).lenSq() <= tJunctionEps*tJunctionEps {
									if u < bestT {
										bestT = u
										bestPt = p
										bestVID = pi
										found = true
									}
								}
							}
						}
					}
				}
				if found {
					mv := va.interpolate(vb, bestT)
					mv.pos = bestPt // snap to exact shared vertex position
					t1 := tri64{v: [3]vertex{va, mv, vc}, matID: t.matID}
					t2 := tri64{v: [3]vertex{mv, vb, vc}, matID: t.matID}
					origN := ab.cross(vc.pos.sub(va.pos))
					n1 := t1.v[1].pos.sub(t1.v[0].pos).cross(t1.v[2].pos.sub(t1.v[0].pos))
					n2 := t2.v[1].pos.sub(t2.v[0].pos).cross(t2.v[2].pos.sub(t2.v[0].pos))
					if n1.lenSq() > minTriAreaSq && n2.lenSq() > minTriAreaSq &&
						n1.dot(origN) > 0 && n2.dot(origN) > 0 {
						csgEdgeAdd(&sc.edges, &sc.edgeLen, edgeID(qa, qb), -1)
						csgEdgeAdd(&sc.edges, &sc.edgeLen, edgeID(qa, bestVID), 1)
						csgEdgeAdd(&sc.edges, &sc.edgeLen, edgeID(bestVID, qb), 1)
						csgEdgeAdd(&sc.edges, &sc.edgeLen, edgeID(bestVID, qc), 1)
						csgEdgeAdd(&sc.edges, &sc.edgeLen, edgeID(qc, bestVID), 1)
						queue = append(queue,
							csgQueuedTri{tri: t1, vid: [3]int{qa, bestVID, qc}},
							csgQueuedTri{tri: t2, vid: [3]int{bestVID, qb, qc}},
						)
						splits++
						split = true
						break
					}
				}
			}
		}
		if !split {
			out = append(out, t)
		}
	}
	sc.queue = queue
	sc.healOut = out
	return out
}

// Collider builds a static physics3d.TriMeshCollider from s's triangulated mesh.
func (s *Solid) Collider() *physics3d.TriMeshCollider {
	res := s.ToMesh()
	return ColliderFromMesh(res.Mesh, math3d.Mat4Identity())
}

// ColliderFromMesh builds a physics3d.TriMeshCollider from a mesh3d.Mesh
// transformed into world space by worldTransform. When worldTransform has a
// negative 3x3 determinant, triangle winding is reversed to preserve outward
// normals. Non-finite or degenerate triangles are skipped safely.
func ColliderFromMesh(m mesh3d.Mesh, worldTransform math3d.Mat4) *physics3d.TriMeshCollider {
	if len(m.Positions) == 0 {
		return physics3d.NewTriMeshCollider(nil, nil)
	}
	if worldTransform == (math3d.Mat4{}) {
		worldTransform = math3d.Mat4Identity()
	}
	for _, v := range worldTransform {
		if !isFinite32(v) {
			return physics3d.NewTriMeshCollider(nil, nil)
		}
	}
	c0 := math3d.Vec3{X: worldTransform[0], Y: worldTransform[1], Z: worldTransform[2]}
	c1 := math3d.Vec3{X: worldTransform[4], Y: worldTransform[5], Z: worldTransform[6]}
	c2 := math3d.Vec3{X: worldTransform[8], Y: worldTransform[9], Z: worldTransform[10]}
	det := c0.Dot(c1.Cross(c2))
	if !isFinite32(det) || math.Abs(float64(det)) <= 1e-12 {
		return physics3d.NewTriMeshCollider(nil, nil)
	}
	flip := det < 0

	verts := make([]physics3d.Vec3, len(m.Positions))
	finiteVert := make([]bool, len(m.Positions))
	for i, p := range m.Positions {
		if !isFinite32(p.X) || !isFinite32(p.Y) || !isFinite32(p.Z) {
			continue
		}
		wp := worldTransform.TransformPoint(p)
		if !isFinite32(wp.X) || !isFinite32(wp.Y) || !isFinite32(wp.Z) {
			continue
		}
		verts[i] = physics3d.Vec3{X: wp.X, Y: wp.Y, Z: wp.Z}
		finiteVert[i] = true
	}
	rawLen := len(m.Indices)
	useIndices := rawLen > 0
	if !useIndices {
		rawLen = len(m.Positions)
	}
	indices := make([]uint32, 0, rawLen)
	for i := 0; i+2 < rawLen; i += 3 {
		var ia, ib, ic uint32
		if useIndices {
			ia, ib, ic = m.Indices[i], m.Indices[i+1], m.Indices[i+2]
		} else {
			ia, ib, ic = uint32(i), uint32(i+1), uint32(i+2)
		}
		if int(ia) >= len(verts) || int(ib) >= len(verts) || int(ic) >= len(verts) {
			continue
		}
		if !finiteVert[ia] || !finiteVert[ib] || !finiteVert[ic] {
			continue
		}
		if flip {
			ib, ic = ic, ib
		}
		indices = append(indices, ia, ib, ic)
	}
	return physics3d.NewTriMeshCollider(verts, indices)
}

// Volume returns the signed volume of s (positive for closed outward-wound solids).
func (s *Solid) Volume() float64 {
	if s.IsEmpty() {
		return 0
	}
	var sum float64
	for _, p := range s.polys {
		if len(p.verts) < 3 {
			continue
		}
		v0 := p.verts[0].pos
		for i := 1; i+1 < len(p.verts); i++ {
			v1 := p.verts[i].pos
			v2 := p.verts[i+1].pos
			sum += v0.dot(v1.cross(v2))
		}
	}
	return sum / 6.0
}

// Volume returns the signed volume of r's mesh (positive for closed outward-wound meshes).
func (r Result) Volume() float64 {
	var sum float64
	nPos := len(r.Mesh.Positions)
	for i := 0; i+2 < len(r.Mesh.Indices); i += 3 {
		ia, ib, ic := int(r.Mesh.Indices[i]), int(r.Mesh.Indices[i+1]), int(r.Mesh.Indices[i+2])
		if ia >= nPos || ib >= nPos || ic >= nPos {
			continue
		}
		a := v3From32(r.Mesh.Positions[ia])
		b := v3From32(r.Mesh.Positions[ib])
		c := v3From32(r.Mesh.Positions[ic])
		sum += a.dot(b.cross(c))
	}
	return sum / 6.0
}

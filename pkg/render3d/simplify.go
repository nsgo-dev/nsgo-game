package render3d

import (
	"cmp"
	"errors"
	"fmt"
	"maps"
	"math"
	"slices"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo/core"
)

// ErrInvalidSimplifyOptions is wrapped by errors [SimplifyMesh] and [SimplifySkinnedMesh] return for malformed [SimplifyOptions].
var ErrInvalidSimplifyOptions = errors.New("render3d: invalid simplify options")

// SimplifyOptions configures [SimplifyMesh] and [SimplifySkinnedMesh].
type SimplifyOptions struct {
	// Ratio is the target triangle fraction in (0, 1]. Required when TargetTriangles is 0.
	Ratio float32
	// TargetTriangles optionally sets an explicit target triangle count (> 0). When positive, it takes precedence over Ratio.
	TargetTriangles int
	// MaxError bounds the object-space geometric error allowed for each collapse; 0 means no error limit. When positive, simplification stops before executing any collapse whose quadric plane error or vertex distance to the source surface would exceed MaxError.
	MaxError float32
}

// Validate checks opts. Every error wraps [ErrInvalidSimplifyOptions].
func (opts SimplifyOptions) Validate() error {
	if math.IsNaN(float64(opts.Ratio)) || math.IsInf(float64(opts.Ratio), 0) {
		return fmt.Errorf("%w: ratio must be finite", ErrInvalidSimplifyOptions)
	}
	if opts.Ratio < 0 || opts.Ratio > 1 {
		return fmt.Errorf("%w: ratio %v must be in (0, 1]", ErrInvalidSimplifyOptions, opts.Ratio)
	}
	if opts.TargetTriangles < 0 {
		return fmt.Errorf("%w: target triangles %d must not be negative", ErrInvalidSimplifyOptions, opts.TargetTriangles)
	}
	if opts.TargetTriangles == 0 && opts.Ratio == 0 {
		return fmt.Errorf("%w: set Ratio in (0, 1] or a positive TargetTriangles", ErrInvalidSimplifyOptions)
	}
	if math.IsNaN(float64(opts.MaxError)) || math.IsInf(float64(opts.MaxError), 0) || opts.MaxError < 0 {
		return fmt.Errorf("%w: maxError %v must be finite and non-negative", ErrInvalidSimplifyOptions, opts.MaxError)
	}
	return nil
}

// SimplifyMesh simplifies m using deterministic Garland-Heckbert quadric error metric edge collapse.
//
// Attribute seams (UV, UV2, normal, color, linear color, tangent, and [Mesh.Custom] attribute splits) and open mesh borders are preserved: vertices sharing a 3D position with distinct attributes remain separate wedges, seam edges collapse synchronously per seam side, and open borders preserve their outer hull. UVs, UV2s, vertex colors, linear vertex colors, and every custom attribute whatever its [VertexAttributeFormat] (the last two interpolated directly in floating-point space without 8-bit quantization) are interpolated along collapsed edges, values that agree at both ends of a collapse being kept exactly, normals are interpolated and renormalized per seam side without overwriting authored hard edges, and tangents are regenerated via [Mesh.GenerateTangents] when the source mesh carries tangents and UVs.
//
// Collapses that would invert triangle winding or create degenerate zero-area triangles are rejected. Output is deterministic for the same input.
func SimplifyMesh(m Mesh, opts SimplifyOptions) (Mesh, error) {
	if err := m.Validate(); err != nil {
		return Mesh{}, err
	}
	if err := opts.Validate(); err != nil {
		return Mesh{}, err
	}
	hadTangents := len(m.Tangents) > 0
	hadNormals := len(m.Normals) > 0
	res, err := simplifyCore(simplifyInput{
		positions:    m.Positions,
		normals:      m.Normals,
		uvs:          m.UVs,
		uv2s:         m.UV2s,
		colors:       m.Colors,
		linearColors: m.LinearColors,
		tangents:     m.Tangents,
		custom:       m.Custom,
		indices:      m.Indices,
	}, opts)
	if err != nil {
		return Mesh{}, err
	}
	out := Mesh{
		Positions:    res.positions,
		Normals:      res.normals,
		UVs:          res.uvs,
		UV2s:         res.uv2s,
		Colors:       res.colors,
		LinearColors: res.linearColors,
		Indices:      res.indices,
		Custom:       res.custom,
	}
	if hadTangents {
		if !res.unchanged && len(out.UVs) == len(out.Positions) {
			if err := out.GenerateTangents(); err != nil {
				return Mesh{}, err
			}
			if !hadNormals {
				out.Normals = nil
			}
		} else {
			out.Tangents = res.tangents
		}
	}
	if err := out.Validate(); err != nil {
		return Mesh{}, err
	}
	return out, nil
}

// SimplifySkinnedMesh simplifies m using deterministic Garland-Heckbert quadric error metric edge collapse while keeping the surviving vertex's joint indices and weights on each collapse.
//
// Like [SimplifyMesh], optional UVs, UV2s, vertex colors, linear vertex colors (in linear floating-point space without 8-bit quantization), and normals are interpolated along collapsed edges per seam side, and tangents are regenerated via [Mesh.GenerateTangents] when the source mesh carries tangents and UVs (or interpolated and renormalized while preserving handedness W when UVs are absent).
func SimplifySkinnedMesh(m SkinnedMesh, opts SimplifyOptions) (SkinnedMesh, error) {
	if err := m.Validate(); err != nil {
		return SkinnedMesh{}, err
	}
	if err := opts.Validate(); err != nil {
		return SkinnedMesh{}, err
	}
	hadTangents := len(m.Tangents) > 0
	hadNormals := len(m.Normals) > 0
	res, err := simplifyCore(simplifyInput{
		positions:    m.Positions,
		normals:      m.Normals,
		uvs:          m.UVs,
		uv2s:         m.UV2s,
		colors:       m.Colors,
		linearColors: m.LinearColors,
		tangents:     m.Tangents,
		joints:       m.Joints,
		weights:      m.Weights,
		indices:      m.Indices,
	}, opts)
	if err != nil {
		return SkinnedMesh{}, err
	}
	out := SkinnedMesh{
		Positions:    res.positions,
		Normals:      res.normals,
		UVs:          res.uvs,
		UV2s:         res.uv2s,
		Colors:       res.colors,
		LinearColors: res.linearColors,
		Joints:       res.joints,
		Weights:      res.weights,
		Indices:      res.indices,
		JointCount:   m.JointCount,
	}
	if hadTangents {
		if !res.unchanged && len(out.UVs) == len(out.Positions) {
			normals := out.Normals
			if !hadNormals {
				normals = smoothNormalsInPlace(out.Positions, out.Indices)
			}
			tmp := Mesh{
				Positions: out.Positions,
				Normals:   normals,
				UVs:       out.UVs,
				Indices:   out.Indices,
			}
			if err := tmp.GenerateTangents(); err != nil {
				return SkinnedMesh{}, err
			}
			out.Tangents = tmp.Tangents
		} else {
			out.Tangents = res.tangents
		}
	}
	if err := out.Validate(); err != nil {
		return SkinnedMesh{}, err
	}
	return out, nil
}

type simplifyInput struct {
	positions    []math3d.Vec3
	normals      []math3d.Vec3
	uvs          []math3d.Vec2
	uv2s         []math3d.Vec2
	colors       []core.Color
	linearColors []math3d.Vec4
	tangents     []math3d.Vec4
	joints       [][4]uint16
	weights      []math3d.Vec4
	custom       map[string]VertexAttribute
	indices      []uint32
}

type simplifyOutput struct {
	positions    []math3d.Vec3
	normals      []math3d.Vec3
	uvs          []math3d.Vec2
	uv2s         []math3d.Vec2
	colors       []core.Color
	linearColors []math3d.Vec4
	tangents     []math3d.Vec4
	joints       [][4]uint16
	weights      []math3d.Vec4
	custom       map[string]VertexAttribute
	indices      []uint32
	unchanged    bool
}

type vec3d struct{ x, y, z float64 }

func vec3ToD(v math3d.Vec3) vec3d {
	return vec3d{float64(v.X), float64(v.Y), float64(v.Z)}
}

func (v vec3d) toVec3() math3d.Vec3 {
	return math3d.Vec3{X: float32(v.x), Y: float32(v.y), Z: float32(v.z)}
}

func (v vec3d) add(o vec3d) vec3d     { return vec3d{v.x + o.x, v.y + o.y, v.z + o.z} }
func (v vec3d) sub(o vec3d) vec3d     { return vec3d{v.x - o.x, v.y - o.y, v.z - o.z} }
func (v vec3d) scale(s float64) vec3d { return vec3d{v.x * s, v.y * s, v.z * s} }
func (v vec3d) dot(o vec3d) float64   { return v.x*o.x + v.y*o.y + v.z*o.z }
func (v vec3d) lenSq() float64        { return v.x*v.x + v.y*v.y + v.z*v.z }
func (v vec3d) cross(o vec3d) vec3d {
	return vec3d{
		x: v.y*o.z - v.z*o.y,
		y: v.z*o.x - v.x*o.z,
		z: v.x*o.y - v.y*o.x,
	}
}

// symQuadric stores the 10 unique entries of a symmetric 4x4 Garland-Heckbert quadric matrix.
type symQuadric struct {
	a00, a01, a02, a03 float64
	a11, a12, a13      float64
	a22, a23           float64
	a33                float64
}

func planeQuadric(a, b, c, d, weight float64) symQuadric {
	aw, bw, cw, dw := a*weight, b*weight, c*weight, d*weight
	return symQuadric{
		a00: aw * a, a01: aw * b, a02: aw * c, a03: aw * d,
		a11: bw * b, a12: bw * c, a13: bw * d,
		a22: cw * c, a23: cw * d,
		a33: dw * d,
	}
}

func (q symQuadric) add(o symQuadric) symQuadric {
	return symQuadric{
		a00: q.a00 + o.a00, a01: q.a01 + o.a01, a02: q.a02 + o.a02, a03: q.a03 + o.a03,
		a11: q.a11 + o.a11, a12: q.a12 + o.a12, a13: q.a13 + o.a13,
		a22: q.a22 + o.a22, a23: q.a23 + o.a23,
		a33: q.a33 + o.a33,
	}
}

func (q symQuadric) eval(p vec3d) float64 {
	v := q.a00*p.x*p.x + 2*q.a01*p.x*p.y + 2*q.a02*p.x*p.z + 2*q.a03*p.x +
		q.a11*p.y*p.y + 2*q.a12*p.y*p.z + 2*q.a13*p.y +
		q.a22*p.z*p.z + 2*q.a23*p.z +
		q.a33
	if v < 0 {
		return 0
	}
	return v
}

// solve solves A*x = -b for the upper-left 3x3 symmetric block of q.
func (q symQuadric) solve() (vec3d, bool) {
	c00 := q.a11*q.a22 - q.a12*q.a12
	c01 := q.a02*q.a12 - q.a01*q.a22
	c02 := q.a01*q.a12 - q.a02*q.a11
	det := q.a00*c00 + q.a01*c01 + q.a02*c02
	trace := math.Abs(q.a00) + math.Abs(q.a11) + math.Abs(q.a22)
	if trace == 0 || math.Abs(det) <= 1e-12*trace*trace*trace {
		return vec3d{}, false
	}
	c11 := q.a00*q.a22 - q.a02*q.a02
	c12 := q.a02*q.a01 - q.a00*q.a12
	c22 := q.a00*q.a11 - q.a01*q.a01
	invDet := -1.0 / det
	x := (c00*q.a03 + c01*q.a13 + c02*q.a23) * invDet
	y := (c01*q.a03 + c11*q.a13 + c12*q.a23) * invDet
	z := (c02*q.a03 + c12*q.a13 + c22*q.a23) * invDet
	if math.IsNaN(x) || math.IsInf(x, 0) || math.IsNaN(y) || math.IsInf(y, 0) || math.IsNaN(z) || math.IsInf(z, 0) {
		return vec3d{}, false
	}
	return vec3d{x, y, z}, true
}

// optimizeSegment minimizes q(p0 + t*(p1 - p0)) for t in [0, 1].
func (q symQuadric) optimizeSegment(p0, p1 vec3d) (vec3d, float64) {
	d := p1.sub(p0)
	// q(p0 + t*d) = A*t^2 + 2*B*t + C
	ax := q.a00*d.x + q.a01*d.y + q.a02*d.z
	ay := q.a01*d.x + q.a11*d.y + q.a12*d.z
	az := q.a02*d.x + q.a12*d.y + q.a22*d.z
	a := d.x*ax + d.y*ay + d.z*az
	b := (q.a00*p0.x+q.a01*p0.y+q.a02*p0.z+q.a03)*d.x +
		(q.a01*p0.x+q.a11*p0.y+q.a12*p0.z+q.a13)*d.y +
		(q.a02*p0.x+q.a12*p0.y+q.a22*p0.z+q.a23)*d.z
	bestP := p1
	bestE := q.eval(p1)
	if e0 := q.eval(p0); e0 < bestE {
		bestE = e0
		bestP = p0
	}
	if a > 1e-24 {
		t := -b / a
		if t > 0 && t < 1 {
			pt := p0.add(d.scale(t))
			if et := q.eval(pt); et < bestE {
				bestE = et
				bestP = pt
			}
		}
	}
	return bestP, bestE
}

type vtxKind uint8

const (
	vtxInterior vtxKind = iota
	vtxSeam
	vtxBorder
	vtxLocked
)

func normFloat32Bits(f float32) uint32 {
	if f == 0 {
		return 0
	}
	return math.Float32bits(f)
}

type posKey struct {
	x, y, z uint32
}

func makePosKey(p math3d.Vec3) posKey {
	return posKey{normFloat32Bits(p.X), normFloat32Bits(p.Y), normFloat32Bits(p.Z)}
}

type wedgeKey struct {
	px, py, pz         uint32
	nx, ny, nz         uint32
	ux, uy             uint32
	u2x, u2y           uint32
	color              uint32
	lcr, lcg, lcb, lca uint32
	tx, ty, tz, tw     uint32
	joints             [4]uint16
	wx, wy, wz, ww     uint32
	// custom is the ID newSimplifyCustom gives the vertex's custom attribute values (simplifyCustom.keys).
	custom uint32
}

type simpWedge struct {
	posID       int32
	normal      vec3d
	uv          [2]float64
	uv2         [2]float64
	color       [4]float64
	linearColor [4]float64
	tangent     [4]float64
	joints      [4]uint16
	weights     math3d.Vec4
}

type simpTri struct {
	w    [3]int32
	p    [3]int32
	dead bool
}

type collapseCandidate struct {
	cost float64
	u, v int32
	verU uint32
	verV uint32
}

// candidateHeap is a zero-boxing 4-ary min-heap of compact 24-byte collapseCandidate values.
type candidateHeap []collapseCandidate

func candidateLess(a, b collapseCandidate) bool {
	if a.cost != b.cost {
		return a.cost < b.cost
	}
	if a.u != b.u {
		return a.u < b.u
	}
	return a.v < b.v
}

func (h *candidateHeap) init() {
	s := *h
	n := len(s)
	if n < 2 {
		return
	}
	for i := (n - 2) / 4; i >= 0; i-- {
		h.down(i, n)
	}
}

func (h *candidateHeap) push(x collapseCandidate) {
	*h = append(*h, x)
	h.up(len(*h) - 1)
}

func (h *candidateHeap) pop() collapseCandidate {
	s := *h
	n := len(s) - 1
	item := s[0]
	s[0] = s[n]
	*h = s[:n]
	if n > 0 {
		h.down(0, n)
	}
	return item
}

func (h *candidateHeap) up(j int) {
	s := *h
	item := s[j]
	for j > 0 {
		i := (j - 1) >> 2
		if !candidateLess(item, s[i]) {
			break
		}
		s[j] = s[i]
		j = i
	}
	s[j] = item
}

func (h *candidateHeap) down(i0, n int) {
	s := *h
	item := s[i0]
	i := i0
	for {
		c := (i << 2) + 1
		if c >= n {
			break
		}
		best := c
		bestItem := s[c]
		end := c + 4
		if end > n {
			end = n
		}
		for k := c + 1; k < end; k++ {
			if candidateLess(s[k], bestItem) {
				best = k
				bestItem = s[k]
			}
		}
		if !candidateLess(bestItem, item) {
			break
		}
		s[i] = bestItem
		i = best
	}
	s[i] = item
}

type wedgePair struct {
	wu, wv int32
}

// sourceTriBVH accelerates exact point-to-source-surface distance queries when MaxError > 0.
type sourceTriBVH struct {
	tris  []bvhTri
	nodes []bvhNode
}

type bvhTri struct {
	a, b, c  vec3d
	minP     vec3d
	maxP     vec3d
	centroid vec3d
}

type bvhNode struct {
	minP, maxP vec3d
	left       int32 // >= 0: left child index; < 0: leaf with start = ^left
	count      int32 // > 0 for leaf, 0 for internal (right child is right field)
	right      int32
}

func buildSourceTriBVH(tris []bvhTri) *sourceTriBVH {
	if len(tris) == 0 {
		return nil
	}
	b := &sourceTriBVH{
		tris:  tris,
		nodes: make([]bvhNode, 0, len(tris)*2),
	}
	b.buildNode(0, len(tris))
	return b
}

func (b *sourceTriBVH) buildNode(start, end int) int32 {
	idx := int32(len(b.nodes))
	b.nodes = append(b.nodes, bvhNode{})
	minP := vec3d{math.Inf(1), math.Inf(1), math.Inf(1)}
	maxP := vec3d{math.Inf(-1), math.Inf(-1), math.Inf(-1)}
	cMin := minP
	cMax := maxP
	for i := start; i < end; i++ {
		t := &b.tris[i]
		minP.x, minP.y, minP.z = min(minP.x, t.minP.x), min(minP.y, t.minP.y), min(minP.z, t.minP.z)
		maxP.x, maxP.y, maxP.z = max(maxP.x, t.maxP.x), max(maxP.y, t.maxP.y), max(maxP.z, t.maxP.z)
		cMin.x, cMin.y, cMin.z = min(cMin.x, t.centroid.x), min(cMin.y, t.centroid.y), min(cMin.z, t.centroid.z)
		cMax.x, cMax.y, cMax.z = max(cMax.x, t.centroid.x), max(cMax.y, t.centroid.y), max(cMax.z, t.centroid.z)
	}
	count := end - start
	if count <= 4 {
		b.nodes[idx] = bvhNode{minP: minP, maxP: maxP, left: ^int32(start), count: int32(count)}
		return idx
	}
	extX, extY, extZ := cMax.x-cMin.x, cMax.y-cMin.y, cMax.z-cMin.z
	axis := 0
	if extY > extX && extY >= extZ {
		axis = 1
	} else if extZ > extX && extZ > extY {
		axis = 2
	}
	var split float64
	switch axis {
	case 0:
		split = 0.5 * (cMin.x + cMax.x)
	case 1:
		split = 0.5 * (cMin.y + cMax.y)
	default:
		split = 0.5 * (cMin.z + cMax.z)
	}
	mid := start
	for i := start; i < end; i++ {
		var c float64
		switch axis {
		case 0:
			c = b.tris[i].centroid.x
		case 1:
			c = b.tris[i].centroid.y
		default:
			c = b.tris[i].centroid.z
		}
		if c < split {
			b.tris[mid], b.tris[i] = b.tris[i], b.tris[mid]
			mid++
		}
	}
	if mid == start || mid == end {
		mid = start + count/2
	}
	left := b.buildNode(start, mid)
	right := b.buildNode(mid, end)
	b.nodes[idx] = bvhNode{minP: minP, maxP: maxP, left: left, right: right}
	return idx
}

func pointAABBDistSq(p, minP, maxP vec3d) float64 {
	var dx, dy, dz float64
	if p.x < minP.x {
		dx = minP.x - p.x
	} else if p.x > maxP.x {
		dx = p.x - maxP.x
	}
	if p.y < minP.y {
		dy = minP.y - p.y
	} else if p.y > maxP.y {
		dy = p.y - maxP.y
	}
	if p.z < minP.z {
		dz = minP.z - p.z
	} else if p.z > maxP.z {
		dz = p.z - maxP.z
	}
	return dx*dx + dy*dy + dz*dz
}

// pointTriangleDistSq returns the exact squared Euclidean distance from p to triangle (a, b, c) (Ericson, Real-Time Collision Detection §5.1.5).
func pointTriangleDistSq(p, a, b, c vec3d) float64 {
	ab := b.sub(a)
	ac := c.sub(a)
	ap := p.sub(a)
	d1 := ab.dot(ap)
	d2 := ac.dot(ap)
	if d1 <= 0 && d2 <= 0 {
		return ap.lenSq()
	}
	bp := p.sub(b)
	d3 := ab.dot(bp)
	d4 := ac.dot(bp)
	if d3 >= 0 && d4 <= d3 {
		return bp.lenSq()
	}
	vc := d1*d4 - d3*d2
	if vc <= 0 && d1 >= 0 && d3 <= 0 {
		v := d1 / (d1 - d3)
		return p.sub(a.add(ab.scale(v))).lenSq()
	}
	cp := p.sub(c)
	d5 := ab.dot(cp)
	d6 := ac.dot(cp)
	if d6 >= 0 && d5 <= d6 {
		return cp.lenSq()
	}
	vb := d5*d2 - d1*d6
	if vb <= 0 && d2 >= 0 && d6 <= 0 {
		w := d2 / (d2 - d6)
		return p.sub(a.add(ac.scale(w))).lenSq()
	}
	va := d3*d6 - d5*d4
	if va <= 0 && (d4-d3) >= 0 && (d5-d6) >= 0 {
		w := (d4 - d3) / ((d4 - d3) + (d5 - d6))
		return p.sub(b.add(c.sub(b).scale(w))).lenSq()
	}
	denom := 1.0 / (va + vb + vc)
	v := vb * denom
	w := vc * denom
	closest := a.add(ab.scale(v)).add(ac.scale(w))
	return p.sub(closest).lenSq()
}

// withinDistanceSq reports whether p lies within sqrt(maxDistSq) of at least one source triangle.
func (b *sourceTriBVH) withinDistanceSq(p vec3d, maxDistSq float64) bool {
	if b == nil || len(b.nodes) == 0 {
		return true
	}
	var stackBuf [64]int32
	stack := stackBuf[:1]
	stack[0] = 0
	for len(stack) > 0 {
		top := len(stack) - 1
		n := &b.nodes[stack[top]]
		stack = stack[:top]
		if pointAABBDistSq(p, n.minP, n.maxP) > maxDistSq {
			continue
		}
		if n.left < 0 {
			start := int(^n.left)
			end := start + int(n.count)
			for i := start; i < end; i++ {
				t := &b.tris[i]
				if pointTriangleDistSq(p, t.a, t.b, t.c) <= maxDistSq {
					return true
				}
			}
			continue
		}
		dL := pointAABBDistSq(p, b.nodes[n.left].minP, b.nodes[n.left].maxP)
		dR := pointAABBDistSq(p, b.nodes[n.right].minP, b.nodes[n.right].maxP)
		// Visit closer child first so the early exit triggers immediately.
		if dL < dR {
			if dR <= maxDistSq {
				stack = append(stack, n.right)
			}
			if dL <= maxDistSq {
				stack = append(stack, n.left)
			}
		} else {
			if dL <= maxDistSq {
				stack = append(stack, n.left)
			}
			if dR <= maxDistSq {
				stack = append(stack, n.right)
			}
		}
	}
	return false
}

func cloneOutput(in simplifyInput) simplifyOutput {
	return simplifyOutput{
		positions:    slices.Clone(in.positions),
		normals:      slices.Clone(in.normals),
		uvs:          slices.Clone(in.uvs),
		uv2s:         slices.Clone(in.uv2s),
		colors:       slices.Clone(in.colors),
		linearColors: slices.Clone(in.linearColors),
		tangents:     slices.Clone(in.tangents),
		joints:       slices.Clone(in.joints),
		weights:      slices.Clone(in.weights),
		custom:       cloneCustom(in.custom),
		indices:      slices.Clone(in.indices),
		unchanged:    true,
	}
}

// cloneCustom returns a deep copy of attrs, or nil when it is empty.
func cloneCustom(attrs map[string]VertexAttribute) map[string]VertexAttribute {
	if len(attrs) == 0 {
		return nil
	}
	out := make(map[string]VertexAttribute, len(attrs))
	for name, a := range attrs {
		a.Data = slices.Clone(a.Data)
		out[name] = a
	}
	return out
}

// simplifyCustom is the layout of a mesh's custom attributes inside each wedge's flat custom values: attribute names[i] has comps[i] components starting at offset offs[i] of a stride-value block.
type simplifyCustom struct {
	names  []string
	comps  []int
	offs   []int
	stride int
	// keys holds, per source vertex, an ID two vertices share exactly when all their custom values are equal (zero and negative zero alike).
	keys []uint32
}

// newSimplifyCustom lays out the attributes of attrs with one entry per vertex, in name order.
func newSimplifyCustom(attrs map[string]VertexAttribute, vertices int) simplifyCustom {
	var c simplifyCustom
	for _, name := range slices.Sorted(maps.Keys(attrs)) {
		a := attrs[name]
		if a.Components < 1 || len(a.Data) != a.Components*vertices {
			continue
		}
		c.names = append(c.names, name)
		c.comps = append(c.comps, a.Components)
		c.offs = append(c.offs, c.stride)
		c.stride += a.Components
	}
	if c.stride == 0 {
		return c
	}
	c.keys = make([]uint32, vertices)
	ids := make(map[string]uint32)
	buf := make([]byte, 0, 4*c.stride)
	for v := range vertices {
		buf = buf[:0]
		for i, name := range c.names {
			k := c.comps[i]
			for _, x := range attrs[name].Data[v*k : v*k+k] {
				b := normFloat32Bits(x)
				buf = append(buf, byte(b), byte(b>>8), byte(b>>16), byte(b>>24))
			}
		}
		id, ok := ids[string(buf)]
		if !ok {
			id = uint32(len(ids))
			ids[string(buf)] = id
		}
		c.keys[v] = id
	}
	return c
}

// appendValues appends source vertex v's custom values to dst as float64.
func (c simplifyCustom) appendValues(dst []float64, attrs map[string]VertexAttribute, v int) []float64 {
	for i, name := range c.names {
		k := c.comps[i]
		for _, x := range attrs[name].Data[v*k : v*k+k] {
			dst = append(dst, float64(x))
		}
	}
	return dst
}

func simplifyCore(in simplifyInput, opts SimplifyOptions) (simplifyOutput, error) {
	hasNormals := len(in.normals) == len(in.positions) && len(in.normals) > 0
	hasUVs := len(in.uvs) == len(in.positions) && len(in.uvs) > 0
	hasUV2s := len(in.uv2s) == len(in.positions) && len(in.uv2s) > 0
	hasColors := len(in.colors) == len(in.positions) && len(in.colors) > 0
	hasLinearColors := len(in.linearColors) == len(in.positions) && len(in.linearColors) > 0
	hasTangents := len(in.tangents) == len(in.positions) && len(in.tangents) > 0
	hasSkin := len(in.joints) == len(in.positions) && len(in.joints) > 0
	custom := newSimplifyCustom(in.custom, len(in.positions))
	hasCustom := custom.stride > 0

	rawTriCount := len(in.positions) / 3
	if len(in.indices) > 0 {
		rawTriCount = len(in.indices) / 3
	}
	if rawTriCount == 0 {
		return cloneOutput(in), nil
	}

	// Step 1: Deduplicate identical attribute wedges and group spatial positions in deterministic scan order.
	wedgeMap := make(map[wedgeKey]int32, len(in.positions))
	posMap := make(map[posKey]int32, len(in.positions))
	srcToWedge := make([]int32, len(in.positions))
	wedges := make([]simpWedge, 0, len(in.positions))
	positions := make([]vec3d, 0, len(in.positions))
	positions32 := make([]math3d.Vec3, 0, len(in.positions))
	posWedgeHead := make([]int32, 0, len(in.positions))
	posWedgeCount := make([]int32, 0, len(in.positions))
	wedgeNext := make([]int32, 0, len(in.positions))
	// wedgeCustom holds custom.stride custom values per wedge, in wedge order.
	var wedgeCustom []float64
	if hasCustom {
		wedgeCustom = make([]float64, 0, len(in.positions)*custom.stride)
	}

	minB := vec3d{math.Inf(1), math.Inf(1), math.Inf(1)}
	maxB := vec3d{math.Inf(-1), math.Inf(-1), math.Inf(-1)}

	for i, p := range in.positions {
		pk := makePosKey(p)
		pid, ok := posMap[pk]
		if !ok {
			pid = int32(len(positions))
			posMap[pk] = pid
			pd := vec3ToD(p)
			positions = append(positions, pd)
			positions32 = append(positions32, pd.toVec3())
			posWedgeHead = append(posWedgeHead, -1)
			posWedgeCount = append(posWedgeCount, 0)
			minB.x, minB.y, minB.z = min(minB.x, pd.x), min(minB.y, pd.y), min(minB.z, pd.z)
			maxB.x, maxB.y, maxB.z = max(maxB.x, pd.x), max(maxB.y, pd.y), max(maxB.z, pd.z)
		}
		wk := wedgeKey{px: pk.x, py: pk.y, pz: pk.z}
		if hasNormals {
			n := in.normals[i]
			wk.nx, wk.ny, wk.nz = normFloat32Bits(n.X), normFloat32Bits(n.Y), normFloat32Bits(n.Z)
		}
		if hasUVs {
			u := in.uvs[i]
			wk.ux, wk.uy = normFloat32Bits(u.X), normFloat32Bits(u.Y)
		}
		if hasUV2s {
			u := in.uv2s[i]
			wk.u2x, wk.u2y = normFloat32Bits(u.X), normFloat32Bits(u.Y)
		}
		if hasColors {
			wk.color = uint32(in.colors[i])
		}
		if hasLinearColors {
			lc := in.linearColors[i]
			wk.lcr, wk.lcg, wk.lcb, wk.lca = normFloat32Bits(lc.X), normFloat32Bits(lc.Y), normFloat32Bits(lc.Z), normFloat32Bits(lc.W)
		}
		if hasTangents {
			t := in.tangents[i]
			wk.tx, wk.ty, wk.tz, wk.tw = normFloat32Bits(t.X), normFloat32Bits(t.Y), normFloat32Bits(t.Z), normFloat32Bits(t.W)
		}
		if hasSkin {
			wk.joints = in.joints[i]
			w := in.weights[i]
			wk.wx, wk.wy, wk.wz, wk.ww = normFloat32Bits(w.X), normFloat32Bits(w.Y), normFloat32Bits(w.Z), normFloat32Bits(w.W)
		}
		if hasCustom {
			wk.custom = custom.keys[i]
		}
		wid, ok := wedgeMap[wk]
		if !ok {
			wid = int32(len(wedges))
			wedgeMap[wk] = wid
			sw := simpWedge{posID: pid}
			if hasNormals {
				sw.normal = vec3ToD(in.normals[i])
			}
			if hasUVs {
				sw.uv = [2]float64{float64(in.uvs[i].X), float64(in.uvs[i].Y)}
			}
			if hasUV2s {
				sw.uv2 = [2]float64{float64(in.uv2s[i].X), float64(in.uv2s[i].Y)}
			}
			if hasColors {
				c := uint32(in.colors[i])
				sw.color = [4]float64{float64(c >> 24), float64((c >> 16) & 0xff), float64((c >> 8) & 0xff), float64(c & 0xff)}
			}
			if hasLinearColors {
				lc := in.linearColors[i]
				sw.linearColor = [4]float64{float64(lc.X), float64(lc.Y), float64(lc.Z), float64(lc.W)}
			}
			if hasTangents {
				t := in.tangents[i]
				sw.tangent = [4]float64{float64(t.X), float64(t.Y), float64(t.Z), float64(t.W)}
			}
			if hasSkin {
				sw.joints = in.joints[i]
				sw.weights = in.weights[i]
			}
			if hasCustom {
				wedgeCustom = custom.appendValues(wedgeCustom, in.custom, i)
			}
			wedges = append(wedges, sw)
			wedgeNext = append(wedgeNext, posWedgeHead[pid])
			posWedgeHead[pid] = wid
			posWedgeCount[pid]++
		}
		srcToWedge[i] = wid
	}

	// Step 2: Build non-degenerate triangle list.
	tris := make([]simpTri, 0, rawTriCount)
	var bvhTris []bvhTri
	if opts.MaxError > 0 {
		bvhTris = make([]bvhTri, 0, rawTriCount)
	}
	for t := range rawTriCount {
		var i0, i1, i2 uint32
		if len(in.indices) > 0 {
			i0, i1, i2 = in.indices[t*3], in.indices[t*3+1], in.indices[t*3+2]
		} else {
			i0, i1, i2 = uint32(t*3), uint32(t*3+1), uint32(t*3+2)
		}
		w0, w1, w2 := srcToWedge[i0], srcToWedge[i1], srcToWedge[i2]
		p0, p1, p2 := wedges[w0].posID, wedges[w1].posID, wedges[w2].posID
		if p0 == p1 || p1 == p2 || p2 == p0 {
			continue
		}
		a, b, c := positions[p0], positions[p1], positions[p2]
		if b.sub(a).cross(c.sub(a)).lenSq() <= 1e-24 {
			continue
		}
		a32, b32, c32 := positions32[p0], positions32[p1], positions32[p2]
		if b32.Sub(a32).Cross(c32.Sub(a32)).LenSq() == 0 {
			continue
		}
		tris = append(tris, simpTri{w: [3]int32{w0, w1, w2}, p: [3]int32{p0, p1, p2}})
		if opts.MaxError > 0 {
			bvhTris = append(bvhTris, bvhTri{
				a: a, b: b, c: c,
				minP:     vec3d{min(a.x, b.x, c.x), min(a.y, b.y, c.y), min(a.z, b.z, c.z)},
				maxP:     vec3d{max(a.x, b.x, c.x), max(a.y, b.y, c.y), max(a.z, b.z, c.z)},
				centroid: vec3d{(a.x + b.x + c.x) / 3, (a.y + b.y + c.y) / 3, (a.z + b.z + c.z) / 3},
			})
		}
	}

	liveTris := len(tris)
	if liveTris == 0 {
		return cloneOutput(in), nil
	}

	var targetTris int
	if opts.TargetTriangles > 0 {
		targetTris = opts.TargetTriangles
	} else {
		targetTris = max(1, int(math.Round(float64(liveTris)*float64(opts.Ratio))))
	}
	if targetTris >= liveTris && liveTris == rawTriCount {
		return cloneOutput(in), nil
	}

	numPos := len(positions)
	diagSq := maxB.sub(minB).lenSq()
	if diagSq <= 1e-24 {
		diagSq = 1
	}

	// Build compact spatial vertex -> incident triangle adjacency using one backing slab
	// with headroom plus an arena slice so vertex collapses avoid per-vertex heap reallocations.
	deg := make([]int32, numPos)
	for i := range tris {
		tp := tris[i].p
		deg[tp[0]]++
		deg[tp[1]]++
		deg[tp[2]]++
	}
	totalCap := 0
	for p := range numPos {
		d := int(deg[p])
		c := d + 4
		if d*2 > c {
			c = d * 2
		}
		totalCap += c
	}
	slab := make([]int32, totalCap)
	posTris := make([][]int32, numPos)
	off := 0
	for p := range numPos {
		d := int(deg[p])
		c := d + 4
		if d*2 > c {
			c = d * 2
		}
		posTris[p] = slab[off : off : off+c]
		off += c
	}
	for ti := range tris {
		tp := tris[ti].p
		posTris[tp[0]] = append(posTris[tp[0]], int32(ti))
		posTris[tp[1]] = append(posTris[tp[1]], int32(ti))
		posTris[tp[2]] = append(posTris[tp[2]], int32(ti))
	}
	var triArena []int32
	appendPosTri := func(v, ti int32) {
		s := posTris[v]
		if len(s) < cap(s) {
			posTris[v] = append(s, ti)
			return
		}
		newCap := cap(s) * 2
		if newCap < 8 {
			newCap = 8
		}
		if len(triArena)+newCap > cap(triArena) {
			chunk := max(newCap*4, len(tris)/2)
			triArena = make([]int32, 0, chunk)
		}
		start := len(triArena)
		triArena = triArena[:start+newCap]
		ns := triArena[start : start+len(s) : start+newCap]
		copy(ns, s)
		posTris[v] = append(ns, ti)
	}

	// Step 3: Accumulate area-weighted face quadrics and classify vertices & boundary/seam planes.
	faceQ := make([]symQuadric, numPos)
	faceArea := make([]float64, numPos)
	borderQ := make([]symQuadric, numPos)
	kinds := make([]vtxKind, numPos)
	deadPos := make([]bool, numPos)
	ver := make([]uint32, numPos)

	for ti := range tris {
		tp := tris[ti].p
		p0, p1, p2 := tp[0], tp[1], tp[2]
		a, b, c := positions[p0], positions[p1], positions[p2]
		cr := b.sub(a).cross(c.sub(a))
		area2 := math.Sqrt(cr.lenSq())
		if area2 <= 1e-20 {
			continue
		}
		n := cr.scale(1.0 / area2)
		d := -n.dot(a)
		area := 0.5 * area2
		q := planeQuadric(n.x, n.y, n.z, d, area)
		faceQ[p0] = faceQ[p0].add(q)
		faceQ[p1] = faceQ[p1].add(q)
		faceQ[p2] = faceQ[p2].add(q)
		faceArea[p0] += area
		faceArea[p1] += area
		faceArea[p2] += area
	}

	// Classify each spatial vertex and add boundary/seam constraint planes.
	const (
		borderPlaneWeight = 100.0
		seamPlaneWeight   = 16.0
		cornerCosLimit    = -0.85 // lock open-border or seam corners sharper than ~32 degrees
	)
	type nbInfo struct {
		nb     int32
		count  int
		firstT int32
		isSeam bool
		w0A    int32 // wedge of p on first incident triangle
	}
	var nbBuf []nbInfo
	classifyVertex := func(p int32, addBorderQuadrics bool) vtxKind {
		nbBuf = nbBuf[:0]
		for _, ti := range posTris[p] {
			t := &tris[ti]
			if t.dead {
				continue
			}
			tp := t.p
			var wp int32
			var otherP [2]int32
			switch {
			case tp[0] == p:
				wp, otherP[0], otherP[1] = t.w[0], tp[1], tp[2]
			case tp[1] == p:
				wp, otherP[0], otherP[1] = t.w[1], tp[0], tp[2]
			case tp[2] == p:
				wp, otherP[0], otherP[1] = t.w[2], tp[0], tp[1]
			default:
				continue
			}
			for k := range 2 {
				q := otherP[k]
				found := -1
				for j := range nbBuf {
					if nbBuf[j].nb == q {
						found = j
						break
					}
				}
				if found < 0 {
					nbBuf = append(nbBuf, nbInfo{nb: q, count: 1, firstT: ti, w0A: wp})
				} else {
					nbBuf[found].count++
					if nbBuf[found].w0A != wp {
						nbBuf[found].isSeam = true
					}
				}
			}
		}
		if len(nbBuf) == 0 {
			return vtxLocked
		}
		borderNbs := [2]int32{-1, -1}
		borderCount := 0
		seamCount := 0
		for i := range nbBuf {
			info := &nbBuf[i]
			if info.count > 2 {
				return vtxLocked
			}
			if info.count == 1 {
				if borderCount < 2 {
					borderNbs[borderCount] = info.nb
				}
				borderCount++
				if addBorderQuadrics && p < info.nb {
					tp := tris[info.firstT].p
					pa, pb, pc := positions[tp[0]], positions[tp[1]], positions[tp[2]]
					fn := pb.sub(pa).cross(pc.sub(pa))
					fnLen := math.Sqrt(fn.lenSq())
					edge := positions[info.nb].sub(positions[p])
					edgeLenSq := edge.lenSq()
					if fnLen > 1e-20 && edgeLenSq > 1e-24 {
						bn := edge.cross(fn.scale(1.0 / fnLen))
						bnLen := math.Sqrt(bn.lenSq())
						if bnLen > 1e-20 {
							bn = bn.scale(1.0 / bnLen)
							bd := -bn.dot(positions[p])
							bq := planeQuadric(bn.x, bn.y, bn.z, bd, borderPlaneWeight*edgeLenSq)
							borderQ[p] = borderQ[p].add(bq)
							borderQ[info.nb] = borderQ[info.nb].add(bq)
						}
					}
				}
			} else if info.isSeam {
				seamCount++
				if addBorderQuadrics && p < info.nb {
					tp := tris[info.firstT].p
					pa, pb, pc := positions[tp[0]], positions[tp[1]], positions[tp[2]]
					fn := pb.sub(pa).cross(pc.sub(pa))
					fnLen := math.Sqrt(fn.lenSq())
					edge := positions[info.nb].sub(positions[p])
					edgeLenSq := edge.lenSq()
					if fnLen > 1e-20 && edgeLenSq > 1e-24 {
						bn := edge.cross(fn.scale(1.0 / fnLen))
						bnLen := math.Sqrt(bn.lenSq())
						if bnLen > 1e-20 {
							bn = bn.scale(1.0 / bnLen)
							bd := -bn.dot(positions[p])
							bq := planeQuadric(bn.x, bn.y, bn.z, bd, seamPlaneWeight*edgeLenSq)
							borderQ[p] = borderQ[p].add(bq)
							borderQ[info.nb] = borderQ[info.nb].add(bq)
						}
					}
				}
			}
		}
		// Count live wedges at p.
		liveWedgeCount := 0
		if posWedgeCount[p] <= 1 {
			liveWedgeCount = int(posWedgeCount[p])
		} else {
			for wid := posWedgeHead[p]; wid >= 0; wid = wedgeNext[wid] {
				used := false
				for _, ti := range posTris[p] {
					t := &tris[ti]
					if t.dead {
						continue
					}
					if t.w[0] == wid || t.w[1] == wid || t.w[2] == wid {
						used = true
						break
					}
				}
				if used {
					liveWedgeCount++
				}
			}
		}
		if borderCount > 0 {
			if borderCount != 2 || liveWedgeCount > 1 {
				return vtxLocked
			}
			d1 := positions[borderNbs[0]].sub(positions[p])
			d2 := positions[borderNbs[1]].sub(positions[p])
			l1, l2 := math.Sqrt(d1.lenSq()), math.Sqrt(d2.lenSq())
			if l1 <= 1e-20 || l2 <= 1e-20 {
				return vtxLocked
			}
			if d1.dot(d2)/(l1*l2) > cornerCosLimit {
				return vtxLocked
			}
			return vtxBorder
		}
		if liveWedgeCount <= 1 && seamCount == 0 {
			return vtxInterior
		}
		if liveWedgeCount == 2 && seamCount == 2 {
			return vtxSeam
		}
		return vtxLocked
	}

	for p := range int32(numPos) {
		kinds[p] = classifyVertex(p, true)
	}

	var bvh *sourceTriBVH
	maxErrSq := float64(opts.MaxError) * float64(opts.MaxError)
	if opts.MaxError > 0 {
		bvh = buildSourceTriBVH(bvhTris)
	}

	// Reusable scratch buffers and generation-stamped mark array for O(1) link-condition checks.
	mark := make([]uint32, numPos)
	var markGen uint32
	nextMarks := func(stride uint32) uint32 {
		if markGen+stride+4 < markGen {
			clear(mark)
			markGen = 0
		}
		g := markGen + 1
		markGen += stride
		return g
	}
	var (
		sharedTri []int32
		mapPairs  []wedgePair
		liveWU    []int32
	)

	// evaluateDirection checks collapsing u -> v and returns (ok, cost, newPos).
	evaluateDirection := func(u, v int32) (bool, float64, vec3d) {
		ku, kv := kinds[u], kinds[v]
		if ku == vtxLocked {
			return false, 0, vec3d{}
		}
		if ku == vtxBorder && kv != vtxBorder && kv != vtxLocked {
			return false, 0, vec3d{}
		}
		if ku == vtxSeam && kv == vtxInterior {
			return false, 0, vec3d{}
		}

		// Collect live triangles containing u, mark N(u) with gNb, S(u,v) with gShared, and live wedges of u.
		gNb := nextMarks(3)
		gShared := gNb + 1
		gSeen := gNb + 2
		sharedWCount := 0
		sharedTri = sharedTri[:0]
		liveWU = liveWU[:0]
		trisU := posTris[u]
		writeU := 0
		for _, ti := range trisU {
			t := &tris[ti]
			if t.dead {
				continue
			}
			trisU[writeU] = ti
			writeU++
			p0, p1, p2 := t.p[0], t.p[1], t.p[2]
			var wu, o1, o2 int32
			switch {
			case p0 == u:
				wu, o1, o2 = t.w[0], p1, p2
			case p1 == u:
				wu, o1, o2 = t.w[1], p0, p2
			default:
				wu, o1, o2 = t.w[2], p0, p1
			}
			if len(liveWU) == 0 || (liveWU[0] != wu && !slices.Contains(liveWU, wu)) {
				liveWU = append(liveWU, wu)
			}
			if mark[o1] < gNb {
				mark[o1] = gNb
			}
			if mark[o2] < gNb {
				mark[o2] = gNb
			}
			if o1 == v {
				sharedTri = append(sharedTri, ti)
				if mark[o2] != gShared {
					mark[o2] = gShared
					sharedWCount++
				}
			} else if o2 == v {
				sharedTri = append(sharedTri, ti)
				if mark[o1] != gShared {
					mark[o1] = gShared
					sharedWCount++
				}
			}
		}
		trisU = trisU[:writeU]
		posTris[u] = trisU
		if len(sharedTri) == 0 {
			return false, 0, vec3d{}
		}
		// Border collapse must collapse along an open-border edge (exactly 1 shared triangle).
		if ku == vtxBorder && len(sharedTri) != 1 {
			return false, 0, vec3d{}
		}
		// Never delete all remaining triangles of the mesh.
		if liveTris-len(sharedTri) < 1 {
			return false, 0, vec3d{}
		}

		// Link condition: N(u) ∩ N(v) == S(u, v) in O(deg(v)) via generation marks.
		mark[u] = 0
		mark[v] = 0
		common := 0
		trisV := posTris[v]
		writeV := 0
		rejected := false
		for _, ti := range trisV {
			t := &tris[ti]
			if t.dead {
				continue
			}
			trisV[writeV] = ti
			writeV++
			if rejected {
				continue
			}
			for k := range 3 {
				pk := t.p[k]
				mk := mark[pk]
				if mk == gNb {
					rejected = true
					break
				}
				if mk == gShared {
					mark[pk] = gSeen
					common++
				}
			}
		}
		trisV = trisV[:writeV]
		posTris[v] = trisV
		if rejected || common != sharedWCount {
			return false, 0, vec3d{}
		}

		// Prevent tetrahedron-style collapse where a surviving triangle (u, a, b) would duplicate an existing (v, a, b).
		// Every sharedW vertex now carries mark == gSeen.
		if sharedWCount >= 2 {
			for _, ti := range trisU {
				t := &tris[ti]
				if t.dead {
					continue
				}
				p0, p1, p2 := t.p[0], t.p[1], t.p[2]
				if p0 == v || p1 == v || p2 == v {
					continue
				}
				var a, b int32
				switch {
				case p0 == u:
					a, b = p1, p2
				case p1 == u:
					a, b = p0, p2
				default:
					a, b = p0, p1
				}
				if mark[a] != gSeen || mark[b] != gSeen {
					continue
				}
				if a > b {
					a, b = b, a
				}
				for _, tj := range trisV {
					tv := &tris[tj]
					if tv.dead {
						continue
					}
					q0, q1, q2 := tv.p[0], tv.p[1], tv.p[2]
					var c, d int32
					switch {
					case q0 == v:
						c, d = q1, q2
					case q1 == v:
						c, d = q0, q2
					default:
						c, d = q0, q1
					}
					if c > d {
						c, d = d, c
					}
					if a == c && b == d {
						return false, 0, vec3d{}
					}
				}
			}
		}

		// Build complete, consistent, injective wedge mapping wu -> wv from shared triangles.
		mapPairs = mapPairs[:0]
		for _, ti := range sharedTri {
			t := &tris[ti]
			var wu, wv int32
			for k := range 3 {
				pk := t.p[k]
				if pk == u {
					wu = t.w[k]
				} else if pk == v {
					wv = t.w[k]
				}
			}
			mapped := false
			for _, mp := range mapPairs {
				if mp.wu == wu {
					if mp.wv != wv {
						return false, 0, vec3d{}
					}
					mapped = true
					break
				}
				if mp.wv == wv {
					return false, 0, vec3d{}
				}
			}
			if !mapped {
				mapPairs = append(mapPairs, wedgePair{wu: wu, wv: wv})
			}
		}
		if len(mapPairs) != len(liveWU) {
			return false, 0, vec3d{}
		}

		// Choose candidate placement newPos.
		pu, pv := positions[u], positions[v]
		qFace := faceQ[u].add(faceQ[v])
		qOrder := qFace.add(borderQ[u]).add(borderQ[v])
		areaSum := faceArea[u] + faceArea[v]
		edgeLenSq := pv.sub(pu).lenSq()
		regTerm := 1e-12 * edgeLenSq / diagSq * max(areaSum, 1e-12)

		checkRing := func(center int32, newPos vec3d, newPos32 math3d.Vec3) bool {
			for _, ti := range posTris[center] {
				t := &tris[ti]
				if t.dead {
					continue
				}
				p0, p1, p2 := t.p[0], t.p[1], t.p[2]
				if (p0 == u || p1 == u || p2 == u) && (p0 == v || p1 == v || p2 == v) {
					continue // deleted by this collapse
				}
				a, b, c := positions[p0], positions[p1], positions[p2]
				na, nb, nc := a, b, c
				if p0 == u || p0 == v {
					na = newPos
				}
				if p1 == u || p1 == v {
					nb = newPos
				}
				if p2 == u || p2 == v {
					nc = newPos
				}
				oldN := b.sub(a).cross(c.sub(a))
				newN := nb.sub(na).cross(nc.sub(na))
				newAreaSq := newN.lenSq()
				if newAreaSq <= 1e-24 {
					return false
				}
				oldAreaSq := oldN.lenSq()
				if oldAreaSq > 1e-24 {
					dot := oldN.dot(newN)
					if dot <= 0 || dot*dot <= 0.04*oldAreaSq*newAreaSq {
						return false
					}
				}
				// Also verify in float32 output precision so compacted triangles never become degenerate or inverted.
				a32, b32, c32 := positions32[p0], positions32[p1], positions32[p2]
				na32, nb32, nc32 := a32, b32, c32
				if p0 == u || p0 == v {
					na32 = newPos32
				}
				if p1 == u || p1 == v {
					nb32 = newPos32
				}
				if p2 == u || p2 == v {
					nc32 = newPos32
				}
				newN32 := nb32.Sub(na32).Cross(nc32.Sub(na32))
				if newN32.LenSq() == 0 {
					return false
				}
				oldN32 := b32.Sub(a32).Cross(c32.Sub(a32))
				if oldN32.LenSq() > 0 && oldN32.Dot(newN32) <= 0 {
					return false
				}
			}
			return true
		}

		checkGeometry := func(newPos vec3d, qVal float64) (bool, float64) {
			newPos32 := newPos.toVec3()
			// MaxError bound: check area-normalized QEM RMS error and exact BVH distance of the quantized float32 vertex to the source surface.
			if opts.MaxError > 0 {
				if areaSum > 1e-24 && qFace.eval(newPos)/areaSum > maxErrSq {
					return false, 0
				}
				if !bvh.withinDistanceSq(vec3ToD(newPos32), maxErrSq) {
					return false, 0
				}
			}
			if !checkRing(u, newPos, newPos32) {
				return false, 0
			}
			if newPos != pv {
				if !checkRing(v, newPos, newPos32) {
					return false, 0
				}
			}
			return true, qVal + regTerm
		}

		// Evaluate candidates in ascending quadric-error order and short-circuit
		// whenever a candidate's quadric error cannot beat the best valid one.
		switch {
		case kv == vtxLocked || (ku == vtxInterior && kv != vtxInterior) || ku == vtxBorder:
			if ok, cost := checkGeometry(pv, qOrder.eval(pv)); ok {
				return true, cost, pv
			}
			return false, 0, vec3d{}
		case ku == vtxSeam && kv == vtxSeam:
			// optimizeSegment already returns the minimum over [pu, pv] (including endpoints),
			// so if segP passes checkGeometry neither pv nor pu can have a strictly lower cost.
			segP, segE := qOrder.optimizeSegment(pu, pv)
			if ok, cost := checkGeometry(segP, segE); ok {
				return true, cost, segP
			}
			bestOK := false
			bestCost := math.Inf(1)
			var bestPos vec3d
			if pv != segP {
				if ok, cost := checkGeometry(pv, qOrder.eval(pv)); ok {
					bestOK, bestCost, bestPos = true, cost, pv
				}
			}
			if pu != segP && pu != pv {
				eU := qOrder.eval(pu)
				if !bestOK || eU+regTerm < bestCost {
					if ok, cost := checkGeometry(pu, eU); ok && (!bestOK || cost < bestCost) {
						bestOK, bestCost, bestPos = true, cost, pu
					}
				}
			}
			return bestOK, bestCost, bestPos
		default:
			// Interior -> interior: unconstrained 3x3 QEM optimum is the global minimizer of
			// positive-semidefinite qOrder, so if it passes checkGeometry no segment point can beat it.
			bestOK := false
			bestCost := math.Inf(1)
			bestQ := math.Inf(1)
			var bestPos vec3d
			if solved, ok := qOrder.solve(); ok {
				mid := pu.add(pv).scale(0.5)
				if solved.sub(mid).lenSq() <= 4.0*edgeLenSq+1e-18 {
					eS := qOrder.eval(solved)
					if okG, cost := checkGeometry(solved, eS); okG {
						return true, cost, solved
					}
				}
			}
			segP, segE := qOrder.optimizeSegment(pu, pv)
			if okG, cost := checkGeometry(segP, segE); okG {
				return true, cost, segP
			}
			if pv != segP {
				eV := qOrder.eval(pv)
				if !bestOK || eV < bestQ {
					if okG, cost := checkGeometry(pv, eV); okG && (!bestOK || cost < bestCost) {
						bestOK, bestCost, bestPos = true, cost, pv
					}
				}
			}
			return bestOK, bestCost, bestPos
		}
	}

	evaluateEdge := func(a, b int32) (collapseCandidate, bool) {
		if a > b {
			a, b = b, a
		}
		// When both endpoints are interior without skinning, collapsing a -> b and b -> a are geometrically symmetric.
		if kinds[a] == vtxInterior && kinds[b] == vtxInterior && !hasSkin {
			if ok, cost, _ := evaluateDirection(a, b); ok {
				return collapseCandidate{cost: cost, u: a, v: b, verU: ver[a], verV: ver[b]}, true
			}
			return collapseCandidate{}, false
		}
		okAB, costAB, _ := evaluateDirection(a, b)
		okBA, costBA, _ := evaluateDirection(b, a)
		if !okAB && !okBA {
			return collapseCandidate{}, false
		}
		if okAB && (!okBA || costAB <= costBA) {
			return collapseCandidate{cost: costAB, u: a, v: b, verU: ver[a], verV: ver[b]}, true
		}
		return collapseCandidate{cost: costBA, u: b, v: a, verU: ver[b], verV: ver[a]}, true
	}

	// Step 4: Populate initial collapse heap without allocating an edge hash map.
	// Heap tie-breaking compares (cost, u, v), so pop order is independent of insertion order.
	h := make(candidateHeap, 0, len(tris)*3)
	var initNbs []int32
	for a := int32(0); a < int32(numPos); a++ {
		initNbs = initNbs[:0]
		for _, ti := range posTris[a] {
			tp := tris[ti].p
			for k := range 3 {
				b := tp[k]
				if b > a && !slices.Contains(initNbs, b) {
					initNbs = append(initNbs, b)
				}
			}
		}
		for _, b := range initNbs {
			if cand, ok := evaluateEdge(a, b); ok {
				h = append(h, cand)
			}
		}
	}
	h.init()

	// Step 5: Execute lowest-cost edge collapses until target triangle count or MaxError limit is reached.
	var neighborIDs []int32
	var execMap []wedgePair

	executeCollapse := func(u, v int32, newPos vec3d) {
		pu, pv := positions[u], positions[v]
		// Compute interpolation weight t in [0, 1] along u -> v (0 = u, 1 = v).
		t := 1.0
		if newPos != pv {
			if newPos == pu {
				t = 0.0
			} else {
				d := pv.sub(pu)
				lSq := d.lenSq()
				if lSq > 1e-24 {
					t = newPos.sub(pu).dot(d) / lSq
					t = max(0.0, min(1.0, t))
				} else {
					t = 0.5
				}
			}
		}

		// Copy exact wedge mapping wu -> wv already computed by evaluateDirection(u, v).
		execMap = append(execMap[:0], mapPairs...)

		// Interpolate attributes per seam side onto surviving wedges of v (skin data stays with surviving wedge wv).
		if t < 1.0 {
			omt := 1.0 - t
			for _, mp := range execMap {
				su := &wedges[mp.wu]
				sv := &wedges[mp.wv]
				if hasUVs {
					sv.uv[0] = omt*su.uv[0] + t*sv.uv[0]
					sv.uv[1] = omt*su.uv[1] + t*sv.uv[1]
				}
				if hasUV2s {
					sv.uv2[0] = omt*su.uv2[0] + t*sv.uv2[0]
					sv.uv2[1] = omt*su.uv2[1] + t*sv.uv2[1]
				}
				if hasColors {
					for c := range 4 {
						sv.color[c] = omt*su.color[c] + t*sv.color[c]
					}
				}
				if hasLinearColors {
					for c := range 4 {
						if su.linearColor[c] != sv.linearColor[c] {
							sv.linearColor[c] = omt*su.linearColor[c] + t*sv.linearColor[c]
						}
					}
				}
				if hasCustom {
					cu := wedgeCustom[int(mp.wu)*custom.stride : int(mp.wu+1)*custom.stride]
					cv := wedgeCustom[int(mp.wv)*custom.stride : int(mp.wv+1)*custom.stride]
					for c := range cv {
						if cu[c] != cv[c] {
							cv[c] = omt*cu[c] + t*cv[c]
						}
					}
				}
				if hasNormals {
					n := su.normal.scale(omt).add(sv.normal.scale(t))
					if nLen := math.Sqrt(n.lenSq()); nLen > 1e-12 {
						sv.normal = n.scale(1.0 / nLen)
					}
				}
				if hasTangents && !hasUVs {
					tx := omt*su.tangent[0] + t*sv.tangent[0]
					ty := omt*su.tangent[1] + t*sv.tangent[1]
					tz := omt*su.tangent[2] + t*sv.tangent[2]
					if tLen := math.Sqrt(tx*tx + ty*ty + tz*tz); tLen > 1e-12 {
						sv.tangent[0], sv.tangent[1], sv.tangent[2] = tx/tLen, ty/tLen, tz/tLen
					}
				}
			}
		}

		// Update spatial vertex v state.
		positions[v] = newPos
		positions32[v] = newPos.toVec3()
		faceQ[v] = faceQ[v].add(faceQ[u])
		faceArea[v] += faceArea[u]
		borderQ[v] = borderQ[v].add(borderQ[u])
		deadPos[u] = true
		ver[u]++
		ver[v]++

		// Compact dead triangles out of posTris[v] first.
		dst := posTris[v][:0]
		for _, ti := range posTris[v] {
			if !tris[ti].dead {
				dst = append(dst, ti)
			}
		}
		posTris[v] = dst

		// Process all triangles incident to u: delete shared ones, remap surviving ones to v.
		for _, ti := range posTris[u] {
			tr := &tris[ti]
			if tr.dead {
				continue
			}
			if tr.p[0] == v || tr.p[1] == v || tr.p[2] == v {
				tr.dead = true
				liveTris--
				continue
			}
			for k := range 3 {
				if tr.p[k] == u {
					tr.p[k] = v
					for _, mp := range execMap {
						if mp.wu == tr.w[k] {
							tr.w[k] = mp.wv
							break
						}
					}
				}
			}
			appendPosTri(v, ti)
		}
		posTris[u] = nil

		// Remove newly dead triangles from posTris[v].
		dst = posTris[v][:0]
		for _, ti := range posTris[v] {
			if !tris[ti].dead {
				dst = append(dst, ti)
			}
		}
		posTris[v] = dst

		// Re-check border corner lock on v if its open-border edges bent sharply.
		if kinds[v] == vtxBorder {
			if classifyVertex(v, false) == vtxLocked {
				kinds[v] = vtxLocked
			}
		}

		// Collect unique live spatial neighbors of v in deterministic sorted order and push updated candidates.
		neighborIDs = neighborIDs[:0]
		for _, ti := range posTris[v] {
			tr := &tris[ti]
			if tr.dead {
				continue
			}
			for k := range 3 {
				pk := tr.p[k]
				if pk != v && !deadPos[pk] {
					neighborIDs = append(neighborIDs, pk)
				}
			}
		}
		slices.SortFunc(neighborIDs, cmp.Compare)
		neighborIDs = slices.Compact(neighborIDs)
		// Also re-check open-border neighbors whose incident border edge was redirected from u to v.
		for _, nb := range neighborIDs {
			if kinds[nb] == vtxBorder && classifyVertex(nb, false) == vtxLocked {
				kinds[nb] = vtxLocked
				ver[nb]++
			}
		}
		for _, nb := range neighborIDs {
			if cand, ok := evaluateEdge(v, nb); ok {
				h.push(cand)
			}
		}
	}

	drainHeap := func() {
		for len(h) > 0 && liveTris > targetTris {
			cand := h.pop()
			if deadPos[cand.u] || deadPos[cand.v] || ver[cand.u] != cand.verU || ver[cand.v] != cand.verV {
				continue
			}
			// Re-evaluate against current neighbor positions to prevent stale flips or MaxError violations.
			ok, cost, pos := evaluateDirection(cand.u, cand.v)
			if !ok {
				if fresh, okAlt := evaluateEdge(cand.u, cand.v); okAlt {
					h.push(fresh)
				}
				continue
			}
			if cost > cand.cost*1.0001+1e-15 {
				h.push(collapseCandidate{cost: cost, u: cand.u, v: cand.v, verU: ver[cand.u], verV: ver[cand.v]})
				continue
			}
			executeCollapse(cand.u, cand.v, pos)
		}
	}

	drainHeap()

	// If the heap emptied before reaching targetTris, perform up to 2 recovery passes for edges that became valid after neighbor collapses.
	for pass := 0; pass < 2 && liveTris > targetTris; pass++ {
		pushed := 0
		for a := int32(0); a < int32(numPos); a++ {
			if deadPos[a] {
				continue
			}
			initNbs = initNbs[:0]
			for _, ti := range posTris[a] {
				tr := &tris[ti]
				if tr.dead {
					continue
				}
				for k := range 3 {
					b := tr.p[k]
					if b > a && !deadPos[b] && !slices.Contains(initNbs, b) {
						initNbs = append(initNbs, b)
					}
				}
			}
			for _, b := range initNbs {
				if cand, ok := evaluateEdge(a, b); ok {
					h.push(cand)
					pushed++
				}
			}
		}
		if pushed == 0 {
			break
		}
		before := liveTris
		drainHeap()
		if liveTris == before {
			break
		}
	}

	// Step 6: Deterministically compact surviving wedges and live triangles.
	wedgeUsed := make([]bool, len(wedges))
	for ti := range tris {
		tr := &tris[ti]
		if tr.dead {
			continue
		}
		wedgeUsed[tr.w[0]] = true
		wedgeUsed[tr.w[1]] = true
		wedgeUsed[tr.w[2]] = true
	}
	remap := make([]uint32, len(wedges))
	outVerts := 0
	for wi, used := range wedgeUsed {
		if used {
			remap[wi] = uint32(outVerts)
			outVerts++
		}
	}

	out := simplifyOutput{
		positions: make([]math3d.Vec3, 0, outVerts),
		indices:   make([]uint32, 0, liveTris*3),
	}
	if hasNormals {
		out.normals = make([]math3d.Vec3, 0, outVerts)
	}
	if hasUVs {
		out.uvs = make([]math3d.Vec2, 0, outVerts)
	}
	if hasUV2s {
		out.uv2s = make([]math3d.Vec2, 0, outVerts)
	}
	if hasColors {
		out.colors = make([]core.Color, 0, outVerts)
	}
	if hasLinearColors {
		out.linearColors = make([]math3d.Vec4, 0, outVerts)
	}
	if hasTangents {
		out.tangents = make([]math3d.Vec4, 0, outVerts)
	}
	if hasSkin {
		out.joints = make([][4]uint16, 0, outVerts)
		out.weights = make([]math3d.Vec4, 0, outVerts)
	}
	var customData [][]float32
	if hasCustom {
		customData = make([][]float32, len(custom.names))
		for i, k := range custom.comps {
			customData[i] = make([]float32, 0, outVerts*k)
		}
	}

	for wi, used := range wedgeUsed {
		if !used {
			continue
		}
		sw := &wedges[wi]
		out.positions = append(out.positions, positions[sw.posID].toVec3())
		if hasNormals {
			out.normals = append(out.normals, sw.normal.toVec3())
		}
		if hasUVs {
			out.uvs = append(out.uvs, math3d.Vec2{X: float32(sw.uv[0]), Y: float32(sw.uv[1])})
		}
		if hasUV2s {
			out.uv2s = append(out.uv2s, math3d.Vec2{X: float32(sw.uv2[0]), Y: float32(sw.uv2[1])})
		}
		if hasColors {
			r := simplifyClampByte(sw.color[0])
			g := simplifyClampByte(sw.color[1])
			b := simplifyClampByte(sw.color[2])
			a := simplifyClampByte(sw.color[3])
			out.colors = append(out.colors, core.Color(uint32(r)<<24|uint32(g)<<16|uint32(b)<<8|uint32(a)))
		}
		if hasLinearColors {
			out.linearColors = append(out.linearColors, math3d.Vec4{
				X: float32(sw.linearColor[0]),
				Y: float32(sw.linearColor[1]),
				Z: float32(sw.linearColor[2]),
				W: float32(sw.linearColor[3]),
			})
		}
		if hasTangents {
			out.tangents = append(out.tangents, math3d.Vec4{X: float32(sw.tangent[0]), Y: float32(sw.tangent[1]), Z: float32(sw.tangent[2]), W: float32(sw.tangent[3])})
		}
		if hasSkin {
			out.joints = append(out.joints, sw.joints)
			out.weights = append(out.weights, sw.weights)
		}
		if hasCustom {
			vals := wedgeCustom[wi*custom.stride : (wi+1)*custom.stride]
			for i, name := range custom.names {
				normalized := in.custom[name].Format != VertexAttributeFloat
				for _, x := range vals[custom.offs[i] : custom.offs[i]+custom.comps[i]] {
					if normalized {
						// Interpolating values in [0, 1] stays in [0, 1] up to float rounding, which the clamp absorbs so the result still validates.
						x = min(max(x, 0), 1)
					}
					customData[i] = append(customData[i], float32(x))
				}
			}
		}
	}
	if hasCustom {
		out.custom = make(map[string]VertexAttribute, len(custom.names))
		for i, name := range custom.names {
			out.custom[name] = VertexAttribute{Format: in.custom[name].Format, Components: custom.comps[i], Data: customData[i]}
		}
	}
	for ti := range tris {
		tr := &tris[ti]
		if tr.dead {
			continue
		}
		out.indices = append(out.indices, remap[tr.w[0]], remap[tr.w[1]], remap[tr.w[2]])
	}
	return out, nil
}

func simplifyClampByte(v float64) byte {
	r := math.Round(v)
	if r <= 0 {
		return 0
	}
	if r >= 255 {
		return 255
	}
	return byte(r)
}

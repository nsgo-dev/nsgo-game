package render3d

import (
	"cmp"
	"errors"
	"fmt"
	"maps"
	"math"
	"runtime"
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
	// MaxError bounds the object-space geometric error allowed for each collapse; 0 means no error limit. When positive, simplification stops before executing any collapse whose quadric plane error or vertex distance to the source surface would exceed MaxError, or that would give up a corner or border farther than MaxError from the surface it leaves. On a mesh with UVs it bounds the slide of the texture across the surface too, averaged over the triangles around the vertex, and the borders between UV charts to twice MaxError.
	MaxError float32
	// LockBorder locks every vertex touching an open-border edge (an undirected edge shared by only one triangle) in place instead of allowing collapses along the border. Interior vertices and attribute seam handling stay unchanged. When many vertices are locked, the reached triangle count may stay above the target.
	LockBorder bool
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
// Vertices whose positions differ by no more than float32 rounding, as those of faces placed by separate arithmetic do, count as one position, so such faces share their edge instead of leaving a slit there.
//
// Attribute seams (UV, UV2, normal, color, linear color, tangent, and [Mesh.Custom] attribute splits) stay split: vertices sharing a 3D position with distinct attributes remain separate wedges, seam edges collapse synchronously per seam side, and open borders preserve their outer hull (or stay locked in place when [SimplifyOptions.LockBorder] is true). UVs, UV2s, vertex colors, linear vertex colors, and every custom attribute whatever its [VertexAttributeFormat] (the last two interpolated directly in floating-point space without 8-bit quantization) are interpolated along collapsed edges, values that agree at both ends of a collapse being kept exactly, normals are interpolated and renormalized per seam side without overwriting authored hard edges, and tangents are regenerated via [Mesh.GenerateTangents] when the source mesh carries tangents and UVs.
//
// How far a collapse slides the texture given by the UVs across the surface counts like surface error, both in the order of collapses and against [SimplifyOptions.MaxError], so a painted detail keeps its place while plainer parts can give up triangles instead. A mapping that is affine across a surface costs nothing, and no collapse turns a triangle over in the texture. UV2s are not measured.
//
// Corners where several seams meet, as on a hard-edged box or between UV charts, collapse as well once that costs less surface error than what is left around them. A side of the removed corner that the remaining vertex has no match for moves there with its own attributes, so a hard edge stays hard and no chart samples another; where the chart goes on across a hard edge, so does its UV. A strip between an open border and a hard edge that runs along it, such as the side of a band lying on a surface, dissolves into that edge in the same way; every other open border, that of a faceted sheet included, keeps its outline. The triangle count can still stay above the target: a separate closed part keeps at least 4 triangles, and an open border the vertices it turns sharply at.
//
// Collapses that would invert triangle winding or create degenerate zero-area triangles are rejected. Dense meshes are partitioned into deterministic spatial clusters and decimated in parallel across available CPU cores before a deterministic seam pass finishes to the target count; output is identical for the same input regardless of GOMAXPROCS.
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

// SimplifySkinnedMesh simplifies m using deterministic Garland-Heckbert quadric error metric edge collapse while keeping the surviving vertex's joint indices and weights on each collapse, for the sides a removed corner brings along too.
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
	lockedPos    map[posKey]struct{}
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
	maxError     float32
	unchanged    bool
	// visits is simplifyMeshState.visits of the pass that finished the mesh.
	visits int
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
	// vtxCorner is a vertex off every open border where attribute sides meet along other than two seam edges, such as the corner of a hard-edged box.
	vtxCorner
	// vtxBorderCorner is a vertex where one open border turns sharply. It stays put unless the strip it lies in dissolves (see evalScratch.dissolve).
	vtxBorderCorner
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

// positionWelder gives positions that differ by no more than float32 rounding one ID. Neighboring faces placed by separate arithmetic, as -0.5+1.0/6 and 0.5-5.0/6 are, often disagree in the last bits of a shared vertex, and taking those for two would leave a slit along the edge: neither side of a slit can collapse, so everything else gives way in their place.
type positionWelder struct {
	tolerance, cell float64
	// exact holds the ID of every position seen, first the first ID in each grid cell and next the one after each ID in its cell, or -1.
	exact map[posKey]int32
	first map[[3]int32]int32
	next  []int32
}

func newPositionWelder(positions []math3d.Vec3) *positionWelder {
	extent := 0.0
	for _, p := range positions {
		extent = max(extent, math.Abs(float64(p.X)), math.Abs(float64(p.Y)), math.Abs(float64(p.Z)))
	}
	tolerance := extent * simplifyWeldTolerance
	return &positionWelder{
		tolerance: tolerance,
		cell:      8 * tolerance,
		exact:     make(map[posKey]int32, len(positions)),
		first:     make(map[[3]int32]int32, len(positions)),
	}
}

// find returns the ID of p, the first of welded it lies on. When there is none it returns len(welded), the ID the caller gives p by appending it to welded.
func (w *positionWelder) find(p math3d.Vec3, welded []vec3d) int32 {
	key := makePosKey(p)
	if id, ok := w.exact[key]; ok {
		return id
	}
	id := int32(len(welded))
	pd := vec3ToD(p)
	if w.tolerance > 0 {
		cellOf := func(offset float64) [3]int32 {
			return [3]int32{int32(math.Floor((pd.x + offset) / w.cell)), int32(math.Floor((pd.y + offset) / w.cell)), int32(math.Floor((pd.z + offset) / w.cell))}
		}
		// The tolerance is a small part of a cell, so nearly every position looks at its own cell alone.
		lo, hi := cellOf(-w.tolerance), cellOf(w.tolerance)
		for x := lo[0]; x <= hi[0]; x++ {
			for y := lo[1]; y <= hi[1]; y++ {
				for z := lo[2]; z <= hi[2]; z++ {
					q, ok := w.first[[3]int32{x, y, z}]
					for ; ok && q >= 0; q = w.next[q] {
						if q < id && welded[q].sub(pd).lenSq() <= w.tolerance*w.tolerance {
							id = q
						}
					}
				}
			}
		}
		if int(id) == len(welded) {
			cell := cellOf(0)
			after := int32(-1)
			if q, ok := w.first[cell]; ok {
				after = q
			}
			w.first[cell] = id
			w.next = append(w.next, after)
		}
	}
	w.exact[key] = id
	return id
}

type wedgeKey struct {
	posID              int32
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
	// uv is the UV the side has after the collapse.
	uv [2]float64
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
	return simplifyCoreWithWorkers(in, opts, runtime.GOMAXPROCS(0))
}

func simplifyCoreWithWorkers(in simplifyInput, opts SimplifyOptions, workers int) (simplifyOutput, error) {
	if workers < 1 {
		workers = 1
	}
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
	welder := newPositionWelder(in.positions)
	srcToWedge := make([]int32, len(in.positions))
	wedges := make([]simpWedge, 0, len(in.positions))
	positions := make([]vec3d, 0, len(in.positions))
	positions32 := make([]math3d.Vec3, 0, len(in.positions))
	// wedgeCustom holds custom.stride custom values per wedge, in wedge order.
	var wedgeCustom []float64
	if hasCustom {
		wedgeCustom = make([]float64, 0, len(in.positions)*custom.stride)
	}

	minB := vec3d{math.Inf(1), math.Inf(1), math.Inf(1)}
	maxB := vec3d{math.Inf(-1), math.Inf(-1), math.Inf(-1)}
	var lockedByPos []bool

	for i, p := range in.positions {
		pid := welder.find(p, positions)
		if int(pid) == len(positions) {
			pd := vec3ToD(p)
			positions = append(positions, pd)
			positions32 = append(positions32, pd.toVec3())
			minB.x, minB.y, minB.z = min(minB.x, pd.x), min(minB.y, pd.y), min(minB.z, pd.z)
			maxB.x, maxB.y, maxB.z = max(maxB.x, pd.x), max(maxB.y, pd.y), max(maxB.z, pd.z)
			if len(in.lockedPos) > 0 {
				lockedByPos = append(lockedByPos, false)
			}
		}
		if len(in.lockedPos) > 0 {
			if _, ok := in.lockedPos[makePosKey(p)]; ok {
				lockedByPos[pid] = true
			}
		}
		wk := wedgeKey{posID: pid}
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
		}
		srcToWedge[i] = wid
	}

	// Step 2: Build non-degenerate triangle list.
	tris, bvhTris := buildNonDegenerateTris(in, srcToWedge, wedges, positions, positions32, rawTriCount, opts.MaxError > 0, workers)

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

	// Rounding moves a corner by up to 2^-24 of the largest coordinate along each axis, and so the normal of a triangle by up to 12 times that times the length of its edges. What it takes to keep a normal within a tenth of its length is less than a 30th of this.
	extent := max(-minB.x, -minB.y, -minB.z, maxB.x, maxB.y, maxB.z)
	roundingSq := extent * extent / (1 << 23)

	var bvh *sourceTriBVH
	maxErrSq := float64(opts.MaxError) * float64(opts.MaxError)
	if opts.MaxError > 0 && targetTris < liveTris {
		bvh = buildSourceTriBVH(bvhTris)
	}

	// Step 3-5: Build adjacency, accumulate quadrics, classify vertices, and decimate.
	state := &simplifyMeshState{
		flags: simplifyAttrFlags{
			hasNormals:      hasNormals,
			hasUVs:          hasUVs,
			hasUV2s:         hasUV2s,
			hasColors:       hasColors,
			hasLinearColors: hasLinearColors,
			hasTangents:     hasTangents,
			hasSkin:         hasSkin,
			hasCustom:       hasCustom,
			customStride:    custom.stride,
		},
		positions:   positions,
		positions32: positions32,
		wedges:      wedges,
		wedgeCustom: wedgeCustom,
		tris:        tris,
		liveTris:    liveTris,
		diagSq:      diagSq,
		roundingSq:  roundingSq,
		bvh:         bvh,
		maxError:    opts.MaxError,
		maxErrSq:    maxErrSq,
		lockBorder:  opts.LockBorder,
		lockedPos:   lockedByPos,
	}
	if targetTris < liveTris {
		state.faceQ = make([]symQuadric, numPos)
		state.faceArea = make([]float64, numPos)
		state.borderQ = make([]symQuadric, numPos)
		state.kinds = make([]vtxKind, numPos)
		state.deadPos = make([]bool, numPos)
		state.ver = make([]uint32, numPos)
		state.buildAdjacency()
		state.accumulateQuadricsAndClassify(workers, true, true)
		state.strips = state.markStrips()

		if liveTris >= simplifyParallelMinTris {
			state = state.simplifyClustered(targetTris, workers)
		} else {
			state.accumulateSlides()
			h := state.populateInitialHeap(workers)
			state.decimate(targetTris, h)
		}
	}

	return state.compactOutput(in, custom), nil
}

type simplifyAttrFlags struct {
	hasNormals      bool
	hasUVs          bool
	hasUV2s         bool
	hasColors       bool
	hasLinearColors bool
	hasTangents     bool
	hasSkin         bool
	hasCustom       bool
	customStride    int
}

type simplifyMeshState struct {
	flags       simplifyAttrFlags
	positions   []vec3d
	positions32 []math3d.Vec3
	wedges      []simpWedge
	wedgeCustom []float64
	tris        []simpTri
	liveTris    int
	diagSq      float64
	// roundingSq bounds the squared error float32 positions give a triangle's normal, per squared length of its edges and with room to spare (ringHolds). 0 stands for unknown.
	roundingSq float64

	posTris  [][]int32
	triArena []int32

	faceQ    []symQuadric
	faceArea []float64
	borderQ  []symQuadric
	kinds    []vtxKind
	deadPos  []bool
	ver      []uint32
	strips   []stripMark
	// uvQ holds, per wedge, how the picture on its triangles slides (accumulateSlides). It is nil for a mesh without UVs.
	uvQ []uvQuadric
	// visits counts the triangles and neighbors decimate looked at around the vertices of its collapses, a measure of its work that does not depend on the machine.
	visits int

	// Optional cluster-border tracking during Pass 1.
	clusterBorder []bool
	deltaFaceQ    []symQuadric
	deltaFaceArea []float64
	deltaBorderQ  []symQuadric

	// Optional MaxError enforcement.
	bvh         *sourceTriBVH
	maxError    float32
	maxErrSq    float64
	maxRmsErrSq float64
	lockBorder  bool
	lockedPos   []bool
	// featureCap returns the highest cost at which decimate takes a feature collapse (see evalScratch.carry), and nil means any. A cluster of Pass 1 stops at the first one above it, leaving it to the pass that sees the whole mesh.
	featureCap func() float64
}

type nbInfo struct {
	nb     int32
	count  int
	firstT int32
	isSeam bool
	w0A    int32 // wedge of p on first incident triangle
	// links holds the indices in fanScratch.nbs of the neighbors that share a triangle with this one, one per triangle for the first two.
	links [2]int32
}

// fanScratch is the working memory of classifyVertex.
type fanScratch struct {
	nbs []nbInfo
	// slot[q] is where the neighbor q is in nbs, if it is there at all. Vertices with more than simplifyLargeFan triangles use it, since searching nbs for each of them would make every collapse at the rim of a large fan cost the square of its size.
	slot   []int32
	visits int
}

// find returns the index of the neighbor q in nbs, or -1.
func (f *fanScratch) find(q int32, indexed bool) int32 {
	if indexed {
		f.visits++
		if i := f.slot[q]; int(i) < len(f.nbs) && f.nbs[i].nb == q {
			return i
		}
		return -1
	}
	for i := range f.nbs {
		if f.nbs[i].nb == q {
			f.visits += i + 1
			return int32(i)
		}
	}
	f.visits += len(f.nbs)
	return -1
}

// stripMark tells the open borders that may dissolve from those that are the outline of a sheet.
type stripMark uint8

const (
	// stripNone is a vertex off every open border of the source mesh.
	stripNone stripMark = iota
	// stripSide is an open-border vertex of a strip that a hard edge bounds, such as the side of a band, or one that a dissolve left on the border.
	stripSide
	// stripOutline is any other open-border vertex. It never leaves the border.
	stripOutline
)

type evalScratch struct {
	mark      []uint32
	markGen   uint32
	sharedTri []int32
	mapPairs  []wedgePair
	liveWU    []int32
	// side holds the wedge creaseCost met first at a marked neighbor.
	side []int32
	// visits counts the triangles evaluateDirection looked at.
	visits int
	// carry and dissolve describe the collapse evaluateDirection accepted last. Either makes it a feature collapse, one that takes a hard edge, a seam or an open border apart instead of sliding along it.
	//
	// carry: a wedge of u has no counterpart at v and moves there with its own attributes. dissolve: u leaves the open border for the hard edge that bounds the strip it lies in, such as the side of a band, and that edge becomes the border.
	carry, dissolve bool
	// strict has evaluateDirection reject collapses that turn a triangle over in the texture. Only the collapse decimate is about to execute needs it, and it takes time.
	strict bool
	// splits says that sides with different UVs meet at the removed vertex.
	splits bool
	// pairQ holds the sum of the uvQuadrics of each of mapPairs, and moves the sides carried along, which cost carrySlide and stay within MaxError if carryWithin says so (simplifyMeshState.prepareSlide).
	pairQ       []uvQuadric
	moves       uvMoves
	carrySlide  float64
	carryWithin bool
}

func (es *evalScratch) nextMarks(stride uint32) uint32 {
	if es.markGen+stride+4 < es.markGen {
		clear(es.mark)
		es.markGen = 0
	}
	g := es.markGen + 1
	es.markGen += stride
	return g
}

// buildAdjacency builds compact spatial vertex -> incident triangle adjacency using one backing slab
// with headroom plus an arena slice so vertex collapses avoid per-vertex heap reallocations.
func (s *simplifyMeshState) buildAdjacency() {
	numPos := len(s.positions)
	deg := make([]int32, numPos)
	for i := range s.tris {
		tp := s.tris[i].p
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
	for ti := range s.tris {
		tp := s.tris[ti].p
		posTris[tp[0]] = append(posTris[tp[0]], int32(ti))
		posTris[tp[1]] = append(posTris[tp[1]], int32(ti))
		posTris[tp[2]] = append(posTris[tp[2]], int32(ti))
	}
	s.posTris = posTris
	s.triArena = nil
}

func (s *simplifyMeshState) appendPosTri(v, ti int32) {
	sl := s.posTris[v]
	if len(sl) < cap(sl) {
		s.posTris[v] = append(sl, ti)
		return
	}
	newCap := cap(sl) * 2
	if newCap < 8 {
		newCap = 8
	}
	if len(s.triArena)+newCap > cap(s.triArena) {
		chunk := max(newCap*4, len(s.tris)/2)
		s.triArena = make([]int32, 0, chunk)
	}
	start := len(s.triArena)
	s.triArena = s.triArena[:start+newCap]
	ns := s.triArena[start : start+len(sl) : start+newCap]
	copy(ns, sl)
	s.posTris[v] = append(ns, ti)
}

const (
	simplifyBorderPlaneWeight = 100.0
	simplifySeamPlaneWeight   = 16.0
	simplifyCornerCosLimit    = -0.85           // lock open-border or seam corners sharper than ~32 degrees
	simplifyStripCosLimit     = 0.85            // the triangles around a vertex that lie within ~32 degrees of one another form a strip
	simplifyHardEdgeCosLimit  = 0.97            // attribute sides whose normals differ by more than ~14 degrees meet at a hard edge
	simplifyOneNormalCosLimit = 0.999           // normals within ~2.5 degrees of one another are one normal
	simplifyLargeFan          = 32              // triangles around a vertex above which classifyVertex indexes its neighbors
	simplifyWeldTolerance     = 1.0 / (1 << 21) // positions within a few float32 roundings of the largest coordinate are one
)

// classifyVertex classifies spatial vertex p and, when addBorderQuadrics is true, returns
// the sum of border/seam constraint plane quadrics incident to p. When dissolved is true, open borders are
// hard edges that a dissolve bared, and also keep the weight they had as seams against leaving their face.
func (s *simplifyMeshState) classifyVertex(p int32, addBorderQuadrics, dissolved bool, fan *fanScratch) (vtxKind, symQuadric) {
	if s.lockedPos != nil && s.lockedPos[p] {
		return vtxLocked, symQuadric{}
	}
	fan.nbs = fan.nbs[:0]
	indexed := len(s.posTris[p]) > simplifyLargeFan
	if indexed && fan.slot == nil {
		fan.slot = make([]int32, len(s.positions))
	}
	// Up to three wedges: whether there are more makes no difference.
	var seenWedges [3]int32
	liveWedgeCount := 0
	for _, ti := range s.posTris[p] {
		t := &s.tris[ti]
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
		if liveWedgeCount < len(seenWedges) && !slices.Contains(seenWedges[:liveWedgeCount], wp) {
			seenWedges[liveWedgeCount] = wp
			liveWedgeCount++
		}
		var at [2]int32
		for k, q := range otherP {
			found := fan.find(q, indexed)
			if found < 0 {
				found = int32(len(fan.nbs))
				fan.nbs = append(fan.nbs, nbInfo{nb: q, count: 1, firstT: ti, w0A: wp})
				if indexed {
					fan.slot[q] = found
				}
			} else {
				fan.nbs[found].count++
				if fan.nbs[found].w0A != wp {
					fan.nbs[found].isSeam = true
				}
			}
			at[k] = found
		}
		for k := range 2 {
			if n := &fan.nbs[at[k]]; n.count <= 2 {
				n.links[n.count-1] = at[1-k]
			}
		}
	}
	nbs := fan.nbs
	var bqSum symQuadric
	if len(nbs) == 0 {
		return vtxLocked, bqSum
	}
	borderNbs := [2]int32{-1, -1}
	borderCount := 0
	seamCount := 0
	for i := range nbs {
		info := &nbs[i]
		if info.count > 2 {
			return vtxLocked, bqSum
		}
		if info.count == 1 || info.isSeam {
			var weight float64
			if info.count == 1 {
				if borderCount < 2 {
					borderNbs[borderCount] = info.nb
				}
				borderCount++
				weight = simplifyBorderPlaneWeight
			} else {
				seamCount++
				weight = simplifySeamPlaneWeight
			}
			if addBorderQuadrics {
				lo, hi := p, info.nb
				if lo > hi {
					lo, hi = hi, lo
				}
				tp := s.tris[info.firstT].p
				pa, pb, pc := s.positions[tp[0]], s.positions[tp[1]], s.positions[tp[2]]
				fn := pb.sub(pa).cross(pc.sub(pa))
				fnLen := math.Sqrt(fn.lenSq())
				edge := s.positions[hi].sub(s.positions[lo])
				edgeLenSq := edge.lenSq()
				if fnLen > 1e-20 && edgeLenSq > 1e-24 {
					bn := edge.cross(fn.scale(1.0 / fnLen))
					bnLen := math.Sqrt(bn.lenSq())
					if bnLen > 1e-20 {
						bn = bn.scale(1.0 / bnLen)
						bd := -bn.dot(s.positions[lo])
						bqSum = bqSum.add(planeQuadric(bn.x, bn.y, bn.z, bd, weight*edgeLenSq))
					}
					if dissolved && info.count == 1 {
						n := fn.scale(1.0 / fnLen)
						bqSum = bqSum.add(planeQuadric(n.x, n.y, n.z, -n.dot(s.positions[lo]), simplifySeamPlaneWeight*edgeLenSq))
					}
				}
			}
		}
	}
	if borderCount > 0 {
		if s.lockBorder || borderCount != 2 {
			return vtxLocked, bqSum
		}
		d1 := s.positions[borderNbs[0]].sub(s.positions[p])
		d2 := s.positions[borderNbs[1]].sub(s.positions[p])
		l1, l2 := math.Sqrt(d1.lenSq()), math.Sqrt(d2.lenSq())
		if l1 <= 1e-20 || l2 <= 1e-20 {
			return vtxLocked, bqSum
		}
		if d1.dot(d2)/(l1*l2) > simplifyCornerCosLimit {
			if singleFan(nbs) {
				return vtxBorderCorner, bqSum
			}
			return vtxLocked, bqSum
		}
		if liveWedgeCount > 1 && !singleFan(nbs) {
			return vtxLocked, bqSum
		}
		return vtxBorder, bqSum
	}
	if liveWedgeCount <= 1 && seamCount == 0 {
		return vtxInterior, bqSum
	}
	if liveWedgeCount == 2 && seamCount == 2 {
		return vtxSeam, bqSum
	}
	if singleFan(nbs) {
		return vtxCorner, bqSum
	}
	return vtxLocked, bqSum
}

// singleFan reports whether the triangles classifyVertex collected around a vertex are joined edge to edge into one fan. Parts that only touch at the vertex form a fan each, and moving it would drag one along with the other. No neighbor may lie in more than two of the triangles.
func singleFan(nbs []nbInfo) bool {
	reached := 1
	for start := range nbs[0].count {
		// Follow the rim of the fan from the first neighbor until it ends or comes back around.
		prev, at := int32(0), nbs[0].links[start]
		for at != 0 {
			reached++
			n := &nbs[at]
			if n.count < 2 {
				break
			}
			next := n.links[0]
			if next == prev {
				next = n.links[1]
			}
			prev, at = at, next
		}
		if at == 0 {
			break
		}
	}
	return reached == len(nbs)
}

// evaluateDirection checks collapsing u -> v and returns (ok, cost, newPos).
// When compact is false, s.posTris is only read (safe for concurrent read-only heap population).
func (s *simplifyMeshState) evaluateDirection(u, v int32, es *evalScratch, compact bool) (bool, float64, vec3d) {
	ku, kv := s.kinds[u], s.kinds[v]
	if ku == vtxLocked {
		return false, 0, vec3d{}
	}
	if ku != vtxInterior && kv == vtxInterior {
		return false, 0, vec3d{}
	}

	// Collect live triangles containing u, mark N(u) with gNb, S(u,v) with gShared, and live wedges of u.
	mark := es.mark
	gNb := es.nextMarks(3)
	gShared := gNb + 1
	gSeen := gNb + 2
	sharedWCount := 0
	sharedTri := es.sharedTri[:0]
	liveWU := es.liveWU[:0]
	trisU := s.posTris[u]
	writeU := 0
	for _, ti := range trisU {
		t := &s.tris[ti]
		if t.dead {
			continue
		}
		if compact {
			trisU[writeU] = ti
			writeU++
		}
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
		// The collapse maps at most two of them, so whether there are more than three makes no difference.
		if len(liveWU) < 3 && !slices.Contains(liveWU, wu) {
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
	if compact {
		trisU = trisU[:writeU]
		s.posTris[u] = trisU
	}
	es.sharedTri = sharedTri
	es.liveWU = liveWU
	es.visits += len(trisU) + len(s.posTris[v])
	dissolve := s.strips[u] == stripSide && (ku == vtxBorderCorner || ku == vtxBorder && (kv == vtxSeam || kv == vtxCorner))
	if ku == vtxBorderCorner && !dissolve {
		return false, 0, vec3d{}
	}
	if len(sharedTri) == 0 {
		return false, 0, vec3d{}
	}
	// A border vertex must collapse along an open-border edge (exactly 1 shared triangle) unless it dissolves the strip between the border and a hard edge or seam.
	if ku == vtxBorder && !dissolve && len(sharedTri) != 1 {
		return false, 0, vec3d{}
	}
	// What bounds a strip at a cluster border is only known once the clusters are merged.
	if dissolve && (s.clusterBorder != nil && s.clusterBorder[v] || !s.boundsStrip(u, v, sharedTri)) {
		return false, 0, vec3d{}
	}
	// Never delete all remaining triangles of the mesh.
	if s.liveTris-len(sharedTri) < 1 {
		return false, 0, vec3d{}
	}

	// Pass 1 cross-cluster link-condition guard: when collapsing an interior vertex u onto a
	// cluster-border vertex v, reject if u is also adjacent to another cluster-border vertex
	// w not in S_c(u, v). Otherwise collapsing u -> v would create a new edge (v, w) between
	// two cluster-border vertices that could collide with another cluster on merge.
	if s.clusterBorder != nil && s.clusterBorder[v] {
		for _, ti := range trisU {
			t := &s.tris[ti]
			if t.dead {
				continue
			}
			for k := range 3 {
				w := t.p[k]
				if w != u && w != v && mark[w] != gShared && s.clusterBorder[w] {
					return false, 0, vec3d{}
				}
			}
		}
	}

	// Link condition: N(u) ∩ N(v) == S(u, v) in O(deg(v)) via generation marks.
	mark[u] = 0
	mark[v] = 0
	common := 0
	trisV := s.posTris[v]
	writeV := 0
	rejected := false
	for _, ti := range trisV {
		t := &s.tris[ti]
		if t.dead {
			continue
		}
		if compact {
			trisV[writeV] = ti
			writeV++
		}
		if rejected {
			if !compact {
				break
			}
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
	if compact {
		trisV = trisV[:writeV]
		s.posTris[v] = trisV
	}
	if rejected || common != sharedWCount {
		return false, 0, vec3d{}
	}

	// Prevent tetrahedron-style collapse where a surviving triangle (u, a, b) would duplicate an existing (v, a, b).
	// Every sharedW vertex now carries mark == gSeen.
	if sharedWCount >= 2 {
		for _, ti := range trisU {
			t := &s.tris[ti]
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
				tv := &s.tris[tj]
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
	mapPairs := es.mapPairs[:0]
	for _, ti := range sharedTri {
		t := &s.tris[ti]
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
					es.mapPairs = mapPairs
					return false, 0, vec3d{}
				}
				mapped = true
				break
			}
			if mp.wv == wv {
				es.mapPairs = mapPairs
				return false, 0, vec3d{}
			}
		}
		if !mapped {
			mapPairs = append(mapPairs, wedgePair{wu: wu, wv: wv})
		}
	}
	es.mapPairs = mapPairs
	carry := len(mapPairs) != len(liveWU)
	es.carry, es.dissolve = carry, dissolve

	// Choose candidate placement newPos.
	pu, pv := s.positions[u], s.positions[v]
	qFace := s.faceQ[u].add(s.faceQ[v])
	qOrder := qFace.add(s.borderQ[u]).add(s.borderQ[v])
	areaSum := s.faceArea[u] + s.faceArea[v]
	edgeLenSq := pv.sub(pu).lenSq()
	regTerm := 1e-12 * edgeLenSq / s.diagSq * max(areaSum, 1e-12)

	textured := s.flags.hasUVs
	if textured {
		s.prepareSlide(u, v, carry, es)
	}

	checkGeometry := func(newPos vec3d, qVal float64) (bool, float64) {
		newPos32 := newPos.toVec3()
		// MaxError bound: check area-normalized QEM RMS error and exact BVH distance of the quantized float32 vertex to the source surface.
		if s.maxError > 0 {
			if textured && es.splits {
				// Its planes stand on the seams, so this is the mean squared distance from where they ran.
				b := s.borderQ[u].add(s.borderQ[v])
				if b.eval(newPos) > simplifyChartSlackSq*s.maxErrSq*(b.a00+b.a11+b.a22) {
					return false, 0
				}
			}
			if areaSum > 1e-24 && qFace.eval(newPos)/areaSum > s.maxErrSq {
				return false, 0
			}
			if !s.bvh.withinDistanceSq(vec3ToD(newPos32), s.maxErrSq) {
				return false, 0
			}
			// v stays on the surface in a feature collapse, so what the bound has to hold is the point given up.
			if (carry || dissolve) && !s.staysWithin(u, v, s.maxErrSq) {
				return false, 0
			}
		}
		if !s.ringHolds(u, v, newPos, newPos32) || newPos != pv && !s.ringHolds(v, u, newPos, newPos32) {
			return false, 0
		}
		if textured && es.strict && (s.turnsOver(u, v, u, es) || newPos != pv && s.turnsOver(v, u, u, es)) {
			return false, 0
		}
		return true, qVal + regTerm
	}

	// Evaluate candidates in ascending quadric-error order and short-circuit
	// whenever a candidate's quadric error cannot beat the best valid one.
	switch {
	case carry || dissolve:
		// The seam planes in borderQ hold a vertex to its seam against sliding, so they say little about leaving it. A feature collapse costs the surface error, plus the squared distance each seam edge at u moves times the edge's squared length, plus what dissolveCost adds for a border.
		q := qFace.eval(pv)
		if ku == vtxBorder && !dissolve {
			q = qOrder.eval(pv)
		} else if carry {
			q += s.creaseCost(u, v, es)
		}
		if dissolve {
			q += s.borderQ[v].eval(pv) + s.dissolveCost(u, v, es)
		}
		if textured {
			slide, within := s.slideAt(u, v, pv, false, false, es)
			if !within {
				return false, 0, vec3d{}
			}
			q += slide
		}
		if ok, cost := checkGeometry(pv, q); ok {
			return true, cost, pv
		}
		return false, 0, vec3d{}
	case ku != kv || (ku != vtxInterior && ku != vtxSeam):
		q := qOrder.eval(pv)
		if textured {
			slide, within := s.slideAt(u, v, pv, false, false, es)
			if !within {
				return false, 0, vec3d{}
			}
			q += slide
		}
		if ok, cost := checkGeometry(pv, q); ok {
			return true, cost, pv
		}
		return false, 0, vec3d{}
	case textured:
		return s.placeTextured(u, v, &qOrder, es, checkGeometry)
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

// ringHolds reports whether the triangles around center that a collapse with other leaves keep their winding and an area when center moves to newPos.
func (s *simplifyMeshState) ringHolds(center, other int32, newPos vec3d, newPos32 math3d.Vec3) bool {
	for _, ti := range s.posTris[center] {
		t := &s.tris[ti]
		if t.dead {
			continue
		}
		p0, p1, p2 := t.p[0], t.p[1], t.p[2]
		if p0 == other || p1 == other || p2 == other {
			continue // deleted by this collapse
		}
		a, b, c := s.positions[p0], s.positions[p1], s.positions[p2]
		na, nb, nc := a, b, c
		switch center {
		case p0:
			na = newPos
		case p1:
			nb = newPos
		default:
			nc = newPos
		}
		e1, e2 := b.sub(a), c.sub(a)
		oldN := e1.cross(e2)
		n1, n2 := nb.sub(na), nc.sub(na)
		newN := n1.cross(n2)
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
			// The float32 check below cannot come out otherwise for triangles this large against the rounding of their corners.
			if r := s.roundingSq; r > 0 && newAreaSq > r*(n1.lenSq()+n2.lenSq()) && oldAreaSq > r*(e1.lenSq()+e2.lenSq()) {
				continue
			}
		}
		// Also verify in float32 output precision so compacted triangles never become degenerate or inverted.
		a32, b32, c32 := s.positions32[p0], s.positions32[p1], s.positions32[p2]
		na32, nb32, nc32 := a32, b32, c32
		switch center {
		case p0:
			na32 = newPos32
		case p1:
			nb32 = newPos32
		default:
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

// creaseCost sums, over the seam edges at u that end at v once u collapses there, the squared distance of v from the edge's line times the edge's squared length: zero along a straight edge.
func (s *simplifyMeshState) creaseCost(u, v int32, es *evalScratch) float64 {
	if es.side == nil {
		es.side = make([]int32, len(s.positions))
	}
	g := es.nextMarks(1)
	pu := s.positions[u]
	d := s.positions[v].sub(pu)
	cost := 0.0
	for _, ti := range s.posTris[u] {
		t := &s.tris[ti]
		if t.dead {
			continue
		}
		wu := t.w[slices.Index(t.p[:], u)]
		for _, q := range t.p {
			if q == u || q == v {
				continue
			}
			if es.mark[q] != g {
				es.mark[q], es.side[q] = g, wu
			} else if es.side[q] != wu {
				cost += s.positions[q].sub(pu).cross(d).lenSq()
			}
		}
	}
	return cost
}

// boundsStrip reports whether the triangles around the border vertex u form one strip and v lies on the hard edge that bounds it, so that u can dissolve there. shared holds the triangles u and v share. A border corner may also dissolve along the border, once its neighbor there has reached the hard edge; other edges must cross the strip, since joining two borders would pinch the surface.
func (s *simplifyMeshState) boundsStrip(u, v int32, shared []int32) bool {
	if s.kinds[u] == vtxBorderCorner && (s.kinds[v] == vtxSeam || s.kinds[v] == vtxCorner) != (len(shared) == 2) {
		return false
	}
	strip := s.faceNormal(shared[0])
	for _, ti := range s.posTris[u] {
		if !s.tris[ti].dead && s.faceNormal(ti).dot(strip) < simplifyStripCosLimit {
			return false
		}
	}
	return s.hardAt(v, shared[0])
}

// faceNormal returns the unit normal of triangle ti.
func (s *simplifyMeshState) faceNormal(ti int32) vec3d {
	tp := s.tris[ti].p
	a, b, c := s.positions[tp[0]], s.positions[tp[1]], s.positions[tp[2]]
	n := b.sub(a).cross(c.sub(a))
	return n.scale(1 / math.Sqrt(max(n.lenSq(), 1e-40)))
}

// normalAt returns the normal triangle ti has at its corner p and the wedge there. Authored normals tell a hard edge from a UV seam in a curved sheet; without them the triangle's own has to.
func (s *simplifyMeshState) normalAt(ti, p int32) (vec3d, int32) {
	t := &s.tris[ti]
	w := t.w[slices.Index(t.p[:], p)]
	if !s.flags.hasNormals {
		return s.faceNormal(ti), w
	}
	return s.wedges[w].normal, w
}

// hardAt reports whether another attribute side meets that of triangle ti at p with a normal turned away from it.
func (s *simplifyMeshState) hardAt(p, ti int32) bool {
	n, w := s.normalAt(ti, p)
	for _, tj := range s.posTris[p] {
		if s.tris[tj].dead {
			continue
		}
		if m, wj := s.normalAt(tj, p); wj != w && m.dot(n) < simplifyHardEdgeCosLimit {
			return true
		}
	}
	return false
}

// markStrips finds the open borders of the source mesh that may dissolve. Dropping the side of a band changes little, while the open border of a sheet is its outline, and both look alike to a single collapse in a faceted sheet, where every edge is hard. So the source has to show that a border bounds a strip: all triangles at a vertex there have one normal and reach a hard edge on the far side, and the same holds for the next vertex along the border. Where such a strip ends at a border that crosses it, its last vertex belongs to it as well.
func (s *simplifyMeshState) markStrips() []stripMark {
	marks := make([]stripMark, len(s.positions))
	if s.lockBorder {
		return marks
	}
	// next holds the neighbors of p along the border, and hard counts those on a hard edge.
	type candidate struct {
		p    int32
		next []int32
		hard int
	}
	var candidates []candidate
	fits := make(map[int32]bool)
	for p, k := range s.kinds {
		switch k {
		case vtxLocked:
			marks[p] = stripOutline
		case vtxBorder, vtxBorderCorner:
			marks[p] = stripOutline
			if next, hard, ok := s.stripAt(int32(p)); ok {
				candidates = append(candidates, candidate{int32(p), next, hard})
				fits[int32(p)] = hard == 0 && len(s.posTris[p]) > 1
			}
		}
	}
	for _, c := range candidates {
		if fits[c.p] && slices.ContainsFunc(c.next, func(q int32) bool { return fits[q] }) {
			marks[c.p] = stripSide
		}
	}
	for _, c := range candidates {
		if c.hard == 1 && slices.ContainsFunc(c.next, func(q int32) bool { return fits[q] && marks[q] == stripSide }) {
			marks[c.p] = stripSide
		}
	}
	return marks
}

// stripAt reports whether the triangles around the open-border vertex p have one normal there and every edge that leaves the border ends on a hard edge. It returns the neighbors of p along the border and how many of those lie on a hard edge.
func (s *simplifyMeshState) stripAt(p int32) (next []int32, hard int, ok bool) {
	first, _ := s.normalAt(s.posTris[p][0], p)
	for _, ti := range s.posTris[p] {
		if n, _ := s.normalAt(ti, p); n.dot(first) < simplifyOneNormalCosLimit {
			return nil, 0, false
		}
		for _, q := range s.tris[ti].p {
			if q == p {
				continue
			}
			// An open-border edge belongs to one triangle.
			border := !slices.ContainsFunc(s.posTris[p], func(tj int32) bool { return tj != ti && slices.Contains(s.tris[tj].p[:], q) })
			isHard := s.kinds[q] != vtxInterior && s.hardAt(q, ti)
			if border {
				next = append(next, q)
				if isHard {
					hard++
				}
			} else if !isHard {
				return nil, 0, false
			}
		}
	}
	return next, hard, true
}

// dissolveCost prices the border that u leaves when it collapses to v: the squared distance from the new border, integrated over the triangles between the two, plus the squared distance each border edge at u moves times the edge's squared length.
func (s *simplifyMeshState) dissolveCost(u, v int32, es *evalScratch) float64 {
	pu, pv := s.positions[u], s.positions[v]
	cost := 0.0
	// An open-border edge at u belongs to one triangle, so it is a neighbor met once.
	once, twice := es.nextMarks(2), es.markGen
	for pass := range 2 {
		for _, ti := range s.posTris[u] {
			t := &s.tris[ti]
			if t.dead {
				continue
			}
			for _, q := range t.p {
				switch {
				case q == u || q == v:
				case pass == 0 && es.mark[q] != once:
					es.mark[q] = once
				case pass == 0:
					es.mark[q] = twice
				case es.mark[q] == once:
					pq := s.positions[q]
					// A triangle of area A whose apex is h above its base integrates h*h over it to A*h*h/6.
					area := 0.5 * math.Sqrt(pu.sub(pq).cross(pv.sub(pq)).lenSq())
					if baseSq := pv.sub(pq).lenSq(); baseSq > 0 {
						cost += area * (4 * area * area / baseSq) / 6
					}
					// Its border edge at u turns about pq, so it costs what a seam edge would in creaseCost.
					cost += 4 * area * area
				}
			}
		}
	}
	return cost
}

// dissolveDispEnergy integrates the squared perpendicular displacement of u's dissolved open-border triangles (units: area * distance^2).
func (s *simplifyMeshState) dissolveDispEnergy(u, v int32, es *evalScratch) float64 {
	pu, pv := s.positions[u], s.positions[v]
	energy := 0.0
	once, twice := es.nextMarks(2), es.markGen
	for pass := range 2 {
		for _, ti := range s.posTris[u] {
			t := &s.tris[ti]
			if t.dead {
				continue
			}
			for _, q := range t.p {
				switch {
				case q == u || q == v:
				case pass == 0 && es.mark[q] != once:
					es.mark[q] = once
				case pass == 0:
					es.mark[q] = twice
				case es.mark[q] == once:
					pq := s.positions[q]
					area := 0.5 * math.Sqrt(pu.sub(pq).cross(pv.sub(pq)).lenSq())
					if baseSq := pv.sub(pq).lenSq(); baseSq > 0 {
						energy += area * (4 * area * area / baseSq) / 6
					}
				}
			}
		}
	}
	return energy
}

// staysWithin reports whether the position of u lies within sqrt(maxDistSq) of the triangles that are left around it when u collapses to v.
func (s *simplifyMeshState) staysWithin(u, v int32, maxDistSq float64) bool {
	pu, pv := s.positions[u], s.positions[v]
	if pv.sub(pu).lenSq() <= maxDistSq {
		return true
	}
	for _, center := range [2]int32{u, v} {
		for _, ti := range s.posTris[center] {
			t := &s.tris[ti]
			if t.dead || slices.Contains(t.p[:], u) && slices.Contains(t.p[:], v) {
				continue
			}
			var c [3]vec3d
			for k, q := range t.p {
				if c[k] = s.positions[q]; q == u {
					c[k] = pv
				}
			}
			if pointTriangleDistSq(pu, c[0], c[1], c[2]) <= maxDistSq {
				return true
			}
		}
	}
	return false
}

// costsMore reports whether collapsing u -> v is sure to cost more than cost, without looking at the triangles around u. A corner always moves to v as it is, so its surface error there is the least it costs.
func (s *simplifyMeshState) costsMore(u, v int32, cost float64) bool {
	return s.kinds[u] == vtxCorner && s.faceQ[u].add(s.faceQ[v]).eval(s.positions[v]) > cost
}

func (s *simplifyMeshState) evaluateEdge(a, b int32, es *evalScratch, compact bool) (collapseCandidate, bool) {
	if a > b {
		a, b = b, a
	}
	// When both endpoints are interior without skinning, collapsing a -> b and b -> a are geometrically symmetric.
	if s.kinds[a] == vtxInterior && s.kinds[b] == vtxInterior && !s.flags.hasSkin {
		if ok, cost, _ := s.evaluateDirection(a, b, es, compact); ok {
			return collapseCandidate{cost: cost, u: a, v: b, verU: s.ver[a], verV: s.ver[b]}, true
		}
		return collapseCandidate{}, false
	}
	var okAB, okBA bool
	var costAB, costBA float64
	if len(s.posTris[a]) <= len(s.posTris[b]) {
		okAB, costAB, _ = s.evaluateDirection(a, b, es, compact)
		if !okAB || !s.costsMore(b, a, costAB) {
			okBA, costBA, _ = s.evaluateDirection(b, a, es, compact)
		}
	} else {
		okBA, costBA, _ = s.evaluateDirection(b, a, es, compact)
		if !okBA || !s.costsMore(a, b, costBA) {
			okAB, costAB, _ = s.evaluateDirection(a, b, es, compact)
		}
	}
	if !okAB && !okBA {
		return collapseCandidate{}, false
	}
	if okAB && (!okBA || costAB <= costBA) {
		return collapseCandidate{cost: costAB, u: a, v: b, verU: s.ver[a], verV: s.ver[b]}, true
	}
	return collapseCandidate{cost: costBA, u: b, v: a, verU: s.ver[b], verV: s.ver[a]}, true
}

// appendNeighbors appends the live spatial neighbors of p to dst in ascending order.
func (s *simplifyMeshState) appendNeighbors(dst []int32, p int32) []int32 {
	for _, ti := range s.posTris[p] {
		tr := &s.tris[ti]
		if tr.dead {
			continue
		}
		for _, q := range tr.p {
			if q != p && !s.deadPos[q] {
				dst = append(dst, q)
			}
		}
	}
	slices.SortFunc(dst, cmp.Compare)
	return slices.Compact(dst)
}

// decimate executes lowest-cost edge collapses from h until s.liveTris <= targetTris
// or no valid collapse remains (including up to 2 recovery passes), or until the cheapest one is a feature collapse above s.featureCap.
func (s *simplifyMeshState) decimate(targetTris int, h candidateHeap) {
	numPos := len(s.positions)
	es := evalScratch{mark: make([]uint32, numPos)}
	var (
		fan         fanScratch
		neighborIDs []int32
		execMap     []wedgePair
		initNbs     []int32
		changed     []int32
	)
	f := s.flags

	executeCollapse := func(u, v int32, newPos vec3d) {
		pu, pv := s.positions[u], s.positions[v]
		qCollapse := s.faceQ[u].add(s.faceQ[v])
		areaCollapse := s.faceArea[u] + s.faceArea[v]
		if areaCollapse > 1e-24 {
			errEnergy := qCollapse.eval(newPos)
			if es.dissolve {
				errEnergy += s.dissolveDispEnergy(u, v, &es)
			}
			if rmsSq := errEnergy / areaCollapse; rmsSq > s.maxRmsErrSq {
				s.maxRmsErrSq = rmsSq
			}
		}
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
		execMap = append(execMap[:0], es.mapPairs...)
		dissolve, feature := es.dissolve, es.carry || es.dissolve

		// Interpolate attributes per seam side onto surviving wedges of v (skin data stays with surviving wedge wv).
		if t < 1.0 {
			omt := 1.0 - t
			for _, mp := range execMap {
				su := &s.wedges[mp.wu]
				sv := &s.wedges[mp.wv]
				if f.hasUV2s {
					sv.uv2[0] = omt*su.uv2[0] + t*sv.uv2[0]
					sv.uv2[1] = omt*su.uv2[1] + t*sv.uv2[1]
				}
				if f.hasColors {
					for c := range 4 {
						sv.color[c] = omt*su.color[c] + t*sv.color[c]
					}
				}
				if f.hasLinearColors {
					for c := range 4 {
						if su.linearColor[c] != sv.linearColor[c] {
							sv.linearColor[c] = omt*su.linearColor[c] + t*sv.linearColor[c]
						}
					}
				}
				if f.hasCustom {
					cu := s.wedgeCustom[int(mp.wu)*f.customStride : int(mp.wu+1)*f.customStride]
					cv := s.wedgeCustom[int(mp.wv)*f.customStride : int(mp.wv+1)*f.customStride]
					for c := range cv {
						if cu[c] != cv[c] {
							cv[c] = omt*cu[c] + t*cv[c]
						}
					}
				}
				if f.hasNormals {
					n := su.normal.scale(omt).add(sv.normal.scale(t))
					if nLen := math.Sqrt(n.lenSq()); nLen > 1e-12 {
						sv.normal = n.scale(1.0 / nLen)
					}
				}
				if f.hasTangents && !f.hasUVs {
					tx := omt*su.tangent[0] + t*sv.tangent[0]
					ty := omt*su.tangent[1] + t*sv.tangent[1]
					tz := omt*su.tangent[2] + t*sv.tangent[2]
					if tLen := math.Sqrt(tx*tx + ty*ty + tz*tz); tLen > 1e-12 {
						sv.tangent[0], sv.tangent[1], sv.tangent[2] = tx/tLen, ty/tLen, tz/tLen
					}
				}
			}
		}

		if f.hasUVs {
			for _, mp := range execMap {
				s.wedges[mp.wv].uv = mp.uv
				s.uvQ[mp.wv].add(&s.uvQ[mp.wu])
			}
		}

		// Update spatial vertex v state.
		s.positions[v] = newPos
		s.positions32[v] = newPos.toVec3()
		s.faceQ[v] = s.faceQ[v].add(s.faceQ[u])
		s.faceArea[v] += s.faceArea[u]
		s.borderQ[v] = s.borderQ[v].add(s.borderQ[u])
		if s.clusterBorder != nil && s.clusterBorder[v] {
			s.deltaFaceQ[v] = s.deltaFaceQ[v].add(s.faceQ[u])
			s.deltaFaceArea[v] += s.faceArea[u]
			s.deltaBorderQ[v] = s.deltaBorderQ[v].add(s.borderQ[u])
		}
		if dissolve {
			// The edges across from u that only the dropped triangles joined to the border are the border now, as v is.
			s.strips[v] = max(s.strips[v], stripSide)
			for _, ti := range es.sharedTri {
				for _, q := range s.tris[ti].p {
					if s.strips[q] == stripNone {
						s.strips[q] = stripSide
					}
				}
			}
		} else if s.strips[u] == stripOutline && s.strips[v] == stripSide {
			// The border at v now runs where u was.
			s.strips[v] = stripOutline
		}
		s.deadPos[u] = true
		s.ver[u]++
		s.ver[v]++

		// Compact dead triangles out of posTris[v] first.
		dst := s.posTris[v][:0]
		for _, ti := range s.posTris[v] {
			if !s.tris[ti].dead {
				dst = append(dst, ti)
			}
		}
		s.posTris[v] = dst

		// Process all triangles incident to u: delete shared ones, remap surviving ones to v.
		for _, ti := range s.posTris[u] {
			tr := &s.tris[ti]
			if tr.dead {
				continue
			}
			if tr.p[0] == v || tr.p[1] == v || tr.p[2] == v {
				tr.dead = true
				s.liveTris--
				continue
			}
			for k := range 3 {
				if tr.p[k] == u {
					tr.p[k] = v
					mapped := false
					for _, mp := range execMap {
						if mp.wu == tr.w[k] {
							tr.w[k] = mp.wv
							mapped = true
							break
						}
					}
					if !mapped {
						// The side of u that v lacks moves to v as it is, except that it follows v's joints: sides skinned apart at one position would tear open.
						cw, vw := &s.wedges[tr.w[k]], &s.wedges[execMap[0].wv]
						cw.posID = v
						cw.joints, cw.weights = vw.joints, vw.weights
						if f.hasUVs {
							cw.uv = es.moves.list[es.moves.find(tr.w[k])].uv
						}
					}
				}
			}
			s.appendPosTri(v, ti)
		}
		s.posTris[u] = nil

		// Remove newly dead triangles from posTris[v].
		dst = s.posTris[v][:0]
		for _, ti := range s.posTris[v] {
			if !s.tris[ti].dead {
				dst = append(dst, ti)
			}
		}
		s.posTris[v] = dst

		// Re-check border corner lock on v if its open-border edges bent sharply.
		if !feature && s.kinds[v] == vtxBorder {
			k, _ := s.classifyVertex(v, false, false, &fan)
			if k != vtxBorder {
				s.kinds[v] = k
			}
		}

		// Collect unique live spatial neighbors of v in deterministic sorted order and push updated candidates.
		neighborIDs = s.appendNeighbors(neighborIDs[:0], v)
		// Also re-check open-border neighbors whose incident border edge was redirected from u to v, unless a feature collapse has all of them classified again below.
		for _, nb := range neighborIDs {
			if !feature && s.kinds[nb] == vtxBorder {
				k, _ := s.classifyVertex(nb, false, false, &fan)
				if k != vtxBorder {
					s.kinds[nb] = k
					s.ver[nb]++
				}
			}
		}
		changed = changed[:0]
		if feature {
			// The edges around v may have become or ceased to be seams or open borders, so classify again what they meet, a dissolved border taking its constraint planes from where it now runs.
			for _, p := range append(neighborIDs, v) {
				if s.clusterBorder != nil && s.clusterBorder[p] {
					continue
				}
				k, bq := s.classifyVertex(p, dissolve, dissolve, &fan)
				if p != v && k == s.kinds[p] {
					continue
				}
				s.kinds[p] = k
				if dissolve {
					s.borderQ[p] = bq
				}
				if p != v {
					s.ver[p]++
					changed = append(changed, p)
				}
			}
		}
		es.strict = false
		for _, nb := range neighborIDs {
			if cand, ok := s.evaluateEdge(v, nb, &es, true); ok {
				h.push(cand)
			}
		}
		// A neighbor of another kind collapses differently along all of its edges.
		for _, c := range changed {
			neighborIDs = s.appendNeighbors(neighborIDs[:0], c)
			for _, nb := range neighborIDs {
				if nb == v {
					continue
				}
				if cand, ok := s.evaluateEdge(c, nb, &es, true); ok {
					h.push(cand)
				}
			}
		}
	}

	capped := false
	drainHeap := func() {
		for len(h) > 0 && s.liveTris > targetTris {
			cand := h.pop()
			if s.deadPos[cand.u] || s.deadPos[cand.v] || s.ver[cand.u] != cand.verU || s.ver[cand.v] != cand.verV {
				continue
			}
			// Re-evaluate against current neighbor positions to prevent stale flips or MaxError violations.
			es.strict = true
			ok, cost, pos := s.evaluateDirection(cand.u, cand.v, &es, true)
			if !ok {
				if fresh, okAlt := s.evaluateEdge(cand.u, cand.v, &es, true); okAlt {
					h.push(fresh)
				}
				continue
			}
			if cost > cand.cost*1.0001+1e-15 {
				h.push(collapseCandidate{cost: cost, u: cand.u, v: cand.v, verU: s.ver[cand.u], verV: s.ver[cand.v]})
				continue
			}
			if (es.carry || es.dissolve) && s.featureCap != nil && cost > s.featureCap() {
				capped = true
				return
			}
			executeCollapse(cand.u, cand.v, pos)
		}
	}

	drainHeap()

	// If the heap emptied before reaching targetTris, perform up to 2 recovery passes for edges that became valid after neighbor collapses.
	for pass := 0; pass < 2 && !capped && s.liveTris > targetTris; pass++ {
		pushed := 0
		for a := int32(0); a < int32(numPos); a++ {
			if s.deadPos[a] {
				continue
			}
			initNbs = initNbs[:0]
			for _, ti := range s.posTris[a] {
				tr := &s.tris[ti]
				if tr.dead {
					continue
				}
				for k := range 3 {
					b := tr.p[k]
					if b > a && !s.deadPos[b] && !slices.Contains(initNbs, b) {
						initNbs = append(initNbs, b)
					}
				}
			}
			for _, b := range initNbs {
				if cand, ok := s.evaluateEdge(a, b, &es, true); ok {
					h.push(cand)
					pushed++
				}
			}
		}
		if pushed == 0 {
			break
		}
		before := s.liveTris
		drainHeap()
		if s.liveTris == before {
			break
		}
	}
	s.visits = es.visits + fan.visits
}

// compactOutput deterministically compacts surviving wedges and live triangles into simplifyOutput.
func (s *simplifyMeshState) compactOutput(in simplifyInput, custom simplifyCustom) simplifyOutput {
	f := s.flags
	wedgeUsed := make([]bool, len(s.wedges))
	for ti := range s.tris {
		tr := &s.tris[ti]
		if tr.dead {
			continue
		}
		wedgeUsed[tr.w[0]] = true
		wedgeUsed[tr.w[1]] = true
		wedgeUsed[tr.w[2]] = true
	}
	remap := make([]uint32, len(s.wedges))
	outVerts := 0
	for wi, used := range wedgeUsed {
		if used {
			remap[wi] = uint32(outVerts)
			outVerts++
		}
	}

	out := simplifyOutput{
		visits:    s.visits,
		positions: make([]math3d.Vec3, 0, outVerts),
		indices:   make([]uint32, 0, s.liveTris*3),
		maxError:  float32(math.Sqrt(max(0, s.maxRmsErrSq))),
	}
	if f.hasNormals {
		out.normals = make([]math3d.Vec3, 0, outVerts)
	}
	if f.hasUVs {
		out.uvs = make([]math3d.Vec2, 0, outVerts)
	}
	if f.hasUV2s {
		out.uv2s = make([]math3d.Vec2, 0, outVerts)
	}
	if f.hasColors {
		out.colors = make([]core.Color, 0, outVerts)
	}
	if f.hasLinearColors {
		out.linearColors = make([]math3d.Vec4, 0, outVerts)
	}
	if f.hasTangents {
		out.tangents = make([]math3d.Vec4, 0, outVerts)
	}
	if f.hasSkin {
		out.joints = make([][4]uint16, 0, outVerts)
		out.weights = make([]math3d.Vec4, 0, outVerts)
	}
	var customData [][]float32
	if f.hasCustom {
		customData = make([][]float32, len(custom.names))
		for i, k := range custom.comps {
			customData[i] = make([]float32, 0, outVerts*k)
		}
	}

	for wi, used := range wedgeUsed {
		if !used {
			continue
		}
		sw := &s.wedges[wi]
		out.positions = append(out.positions, s.positions[sw.posID].toVec3())
		if f.hasNormals {
			out.normals = append(out.normals, sw.normal.toVec3())
		}
		if f.hasUVs {
			out.uvs = append(out.uvs, math3d.Vec2{X: float32(sw.uv[0]), Y: float32(sw.uv[1])})
		}
		if f.hasUV2s {
			out.uv2s = append(out.uv2s, math3d.Vec2{X: float32(sw.uv2[0]), Y: float32(sw.uv2[1])})
		}
		if f.hasColors {
			r := simplifyClampByte(sw.color[0])
			g := simplifyClampByte(sw.color[1])
			b := simplifyClampByte(sw.color[2])
			a := simplifyClampByte(sw.color[3])
			out.colors = append(out.colors, core.Color(uint32(r)<<24|uint32(g)<<16|uint32(b)<<8|uint32(a)))
		}
		if f.hasLinearColors {
			out.linearColors = append(out.linearColors, math3d.Vec4{
				X: float32(sw.linearColor[0]),
				Y: float32(sw.linearColor[1]),
				Z: float32(sw.linearColor[2]),
				W: float32(sw.linearColor[3]),
			})
		}
		if f.hasTangents {
			out.tangents = append(out.tangents, math3d.Vec4{X: float32(sw.tangent[0]), Y: float32(sw.tangent[1]), Z: float32(sw.tangent[2]), W: float32(sw.tangent[3])})
		}
		if f.hasSkin {
			out.joints = append(out.joints, sw.joints)
			out.weights = append(out.weights, sw.weights)
		}
		if f.hasCustom {
			vals := s.wedgeCustom[wi*custom.stride : (wi+1)*custom.stride]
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
	if f.hasCustom {
		out.custom = make(map[string]VertexAttribute, len(custom.names))
		for i, name := range custom.names {
			out.custom[name] = VertexAttribute{Format: in.custom[name].Format, Components: custom.comps[i], Data: customData[i]}
		}
	}
	for ti := range s.tris {
		tr := &s.tris[ti]
		if tr.dead {
			continue
		}
		out.indices = append(out.indices, remap[tr.w[0]], remap[tr.w[1]], remap[tr.w[2]])
	}
	return out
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

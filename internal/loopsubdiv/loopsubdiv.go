// Package loopsubdiv is the Loop subdivision surface shared by [github.com/nsgo-dev/nsgo-game/pkg/mesh3d.Mesh.Subdivide] and [github.com/nsgo-dev/nsgo-game/pkg/render3d.SubdivideSkinned], so the skinned variant smooths positions and attributes exactly as the unskinned one does.
package loopsubdiv

import (
	"math"
	"math/bits"
	"sync"
	"sync/atomic"

	"github.com/nsgo-dev/nsgo-game/internal/detmath"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo/core"
)

// MaxJoints bounds the joint indices of [Input].Joints; render3d.MaxBoneTextureJoints, which render3d.SkinnedMesh.Validate enforces, must not exceed it.
const MaxJoints = 4096

// Attribute is a per-vertex attribute of Components float32 values per vertex, vertex i's values being Data[i*Components : (i+1)*Components].
type Attribute struct {
	Components int
	Data       []float32
}

// Input is validated triangle-list geometry: Positions, Indices (empty for a non-indexed mesh) and the optional per-vertex attributes Loop subdivision interpolates. Each of Custom holds one entry per position and from 1 to 4 components. Joints and Weights are either both empty or hold one entry per position, with every joint below [MaxJoints].
type Input struct {
	Positions    []math3d.Vec3
	UVs          []math3d.Vec2
	UV2s         []math3d.Vec2
	Colors       []core.Color
	LinearColors []math3d.Vec4
	Custom       []Attribute
	Indices      []uint32
	Joints       [][4]uint16
	Weights      []math3d.Vec4
}

// Output is the indexed, subdivided geometry with smooth normals. An attribute the input lacks is nil, Custom holds one entry per [Input].Custom in the same order with the same Components, and Joints and Weights are nil for an unskinned input.
type Output struct {
	Positions    []math3d.Vec3
	Normals      []math3d.Vec3
	UVs          []math3d.Vec2
	UV2s         []math3d.Vec2
	Colors       []core.Color
	LinearColors []math3d.Vec4
	Custom       []Attribute
	Indices      []uint32
	Joints       [][4]uint16
	Weights      []math3d.Vec4
}

// maxPooledGeoCap caps the triangle-corner buffer capacity retained in subdivScratchPool
// so an unusually large one-off mesh does not hold huge scratch memory until the next GC.
const maxPooledGeoCap = 4_000_000

// maxRetainedSubdivScratchBytes bounds the single persistent scratch cache slot so
// sequential scene-load calls under tight GOGC avoid repeated sync.Pool eviction churn
// while keeping idle heap bounded to at most 3 MB.
const maxRetainedSubdivScratchBytes = 3 << 20

// subdivScratch holds flat reusable buffers for one Loop subdivision run so
// intermediate topology, attribute midpoint, and weld tables avoid map and slice-growth churn.
// No slice owned by subdivScratch is ever returned in Output.
type subdivScratch struct {
	weldSlots []uint32
	canon     []uint32

	weldOff []uint32

	posBuf  [2][]math3d.Vec3
	geoBuf  [2][]uint32
	attrBuf [2][]uint32
	skinBuf [2][]skinInfluence

	uvBuf          []math3d.Vec2
	uv2Buf         []math3d.Vec2
	colorBuf       []core.Color
	linearColorBuf []math3d.Vec4
	customBuf      [][]float32

	edgeSlots []uint32
	edges     []loopEdgeInfo
	triEdges  []uint32
	sum       []math3d.Vec3
	creaseNb  [][2]uint32
	nbOff     []uint32

	attrMidKeys []uint64
	seamPairs   []uint64
	seamMap     map[uint64]uint32

	acc skinAccum
}

var (
	subdivScratchCache atomic.Pointer[subdivScratch]
	subdivScratchPool  = sync.Pool{New: func() any { return new(subdivScratch) }}
)

func getSubdivScratch() *subdivScratch {
	if sc := subdivScratchCache.Swap(nil); sc != nil {
		return sc
	}
	return subdivScratchPool.Get().(*subdivScratch)
}

func subdivScratchBytes(sc *subdivScratch) int {
	b := (cap(sc.weldSlots)+cap(sc.canon)+cap(sc.weldOff)+
		cap(sc.geoBuf[0])+cap(sc.geoBuf[1])+
		cap(sc.attrBuf[0])+cap(sc.attrBuf[1])+
		cap(sc.edgeSlots)+cap(sc.triEdges)+cap(sc.nbOff))*4 +
		(cap(sc.posBuf[0])+cap(sc.posBuf[1])+cap(sc.sum))*12 +
		(cap(sc.skinBuf[0])+cap(sc.skinBuf[1]))*24 +
		(cap(sc.uvBuf)+cap(sc.uv2Buf)+cap(sc.colorBuf)+cap(sc.creaseNb)+cap(sc.attrMidKeys)+cap(sc.seamPairs))*8 +
		cap(sc.linearColorBuf)*16 +
		cap(sc.edges)*16
	for _, c := range sc.customBuf {
		b += cap(c) * 4
	}
	b += cap(sc.acc.heapW)*8 + cap(sc.acc.heapT)*2
	return b
}

func putSubdivScratch(sc *subdivScratch) {
	if len(sc.seamMap) > 1024 {
		sc.seamMap = nil
	} else {
		clear(sc.seamMap)
	}
	if cap(sc.acc.heapW) > 256 {
		sc.acc.heapW = nil
		sc.acc.heapT = nil
		sc.acc.w = nil
		sc.acc.t = nil
	}
	if subdivScratchBytes(sc) <= maxRetainedSubdivScratchBytes {
		if subdivScratchCache.CompareAndSwap(nil, sc) {
			return
		}
	}
	if cap(sc.geoBuf[0]) <= maxPooledGeoCap && cap(sc.geoBuf[1]) <= maxPooledGeoCap && cap(sc.edgeSlots) <= maxPooledGeoCap {
		subdivScratchPool.Put(sc)
	}
}

// loopBetaTable holds loopBeta for the common valences 1..63.
var loopBetaTable [64]float64

func init() {
	for k := 1; k < len(loopBetaTable); k++ {
		loopBetaTable[k] = loopBeta(float64(k))
	}
}

// loopBeta is Loop's weight of each neighbor of an interior vertex with k of them, (5/8 - (3/8 + 1/4*cos(2*pi/k))^2) / k.
func loopBeta(k float64) float64 {
	c := 0.375 + float64(0.25*detmath.Cos(2*math.Pi/k))
	return (0.625 - float64(c*c)) / k
}

// The vector helpers below round every product before it is added. On arm64 the compiler otherwise fuses a product into the addition that uses it, and which products it fuses depends on the code around them, so the same mesh subdivided on another architecture, or by other code computing the same formula, differed in the last bit.

// blend returns a*wa + b*wb.
func blend(a math3d.Vec3, wa float32, b math3d.Vec3, wb float32) math3d.Vec3 {
	return math3d.Vec3{
		X: float32(a.X*wa) + float32(b.X*wb),
		Y: float32(a.Y*wa) + float32(b.Y*wb),
		Z: float32(a.Z*wa) + float32(b.Z*wb),
	}
}

// triNormal returns the cross product of the triangle's edges from a, whose length is twice its area.
func triNormal(a, b, c math3d.Vec3) math3d.Vec3 {
	u, v := b.Sub(a), c.Sub(a)
	return math3d.Vec3{
		X: float32(u.Y*v.Z) - float32(u.Z*v.Y),
		Y: float32(u.Z*v.X) - float32(u.X*v.Z),
		Z: float32(u.X*v.Y) - float32(u.Y*v.X),
	}
}

func dot(a, b math3d.Vec3) float32 {
	return float32(a.X*b.X) + float32(a.Y*b.Y) + float32(a.Z*b.Z)
}

// unit returns v at length 1, or the zero vector if v has zero length.
func unit(v math3d.Vec3) math3d.Vec3 {
	l := float32(math.Sqrt(float64(dot(v, v))))
	if l == 0 {
		return math3d.Vec3{}
	}
	return v.Scale(1 / l)
}

func resizeZero[T any](buf *[]T, n int) []T {
	if cap(*buf) < n {
		*buf = make([]T, n)
	} else {
		*buf = (*buf)[:n]
		clear(*buf)
	}
	return *buf
}

func resizeNoZero[T any](buf *[]T, n int) []T {
	if cap(*buf) < n {
		*buf = make([]T, n)
	} else {
		*buf = (*buf)[:n]
	}
	return *buf
}

func resetCap[T any](buf *[]T, minCap int) []T {
	if cap(*buf) < minCap {
		*buf = make([]T, 0, minCap)
	} else {
		*buf = (*buf)[:0]
	}
	return *buf
}

func nextPow2(n int) int {
	if n <= 16 {
		return 16
	}
	return 1 << bits.Len(uint(n-1))
}

func hashPair(a, b uint32) uint64 {
	x := (uint64(a) << 32) | uint64(b)
	x ^= x >> 30
	x *= 0xbf58476d1ce4e5b9
	x ^= x >> 27
	x *= 0x94d049bb133111eb
	x ^= x >> 31
	return x
}

type qKey struct{ x, y, z float64 }

func hashQKey(k qKey) uint64 {
	h := math.Float64bits(k.x) * 0x9e3779b97f4a7c15
	h ^= math.Float64bits(k.y) * 0xbf58476d1ce4e5b9
	h ^= math.Float64bits(k.z) * 0x94d049bb133111eb
	h ^= h >> 30
	h *= 0xbf58476d1ce4e5b9
	h ^= h >> 27
	return h
}

// Subdivide returns in smoothed by levels rounds of Loop subdivision. The caller validates in and levels and bounds the result size; mesh3d.Mesh.Subdivide documents the rules it follows.
func Subdivide(in Input, levels int) Output {
	sc := getSubdivScratch()
	defer putSubdivScratch(sc)

	var s loopSurface
	if len(in.Joints) > 0 {
		s = newSkinnedLoopSurface(in, in.Joints, in.Weights, sc)
	} else {
		s = newLoopSurface(in, sc)
	}
	if levels <= 0 {
		return s.buildMesh(sc)
	}
	// Pre-size shared topology scratch for the final (largest) subdivision level when levels > 1
	// so intermediate rounds do not allocate smaller slices that the final round immediately discards.
	if levels > 1 {
		baseTris := len(s.geo) / 3
		finalTris := baseTris << (2 * (levels - 1))
		finalEstEdges := finalTris*3/2 + finalTris/16 + 16
		// Vertices at start of the final level: V_0 + sum_{k=0}^{levels-2} E_k ≈ V_0 + (finalTris - baseTris)/2.
		finalEstVerts := len(s.pos) + (finalTris-baseTris)/2 + 16
		if cap(sc.edgeSlots) < nextPow2(finalEstEdges*3/2+2) {
			sc.edgeSlots = make([]uint32, 0, nextPow2(finalEstEdges*3/2+2))
		}
		if cap(sc.edges) < finalEstEdges {
			sc.edges = make([]loopEdgeInfo, 0, finalEstEdges)
		}
		if cap(sc.triEdges) < finalTris*3 {
			sc.triEdges = make([]uint32, 0, finalTris*3)
		}
		sumCap := finalEstVerts
		if s.attr != nil {
			sumCap = finalEstVerts + finalEstEdges
		}
		if cap(sc.sum) < sumCap {
			sc.sum = make([]math3d.Vec3, 0, sumCap)
		}
		if cap(sc.creaseNb) < finalEstVerts {
			sc.creaseNb = make([][2]uint32, 0, finalEstVerts)
		}
		if s.attr != nil {
			if cap(sc.attrMidKeys) < finalEstEdges {
				sc.attrMidKeys = make([]uint64, 0, finalEstEdges)
			}
		}
		if len(s.skin) > 0 {
			if cap(sc.nbOff) < finalEstVerts+1 {
				sc.nbOff = make([]uint32, 0, finalEstVerts+1)
			}
			if cap(sc.edgeSlots) < finalEstEdges*2 {
				sc.edgeSlots = make([]uint32, 0, finalEstEdges*2)
			}
		}
	}
	dstSlot := 1
	for range levels - 1 {
		s = s.subdivide(sc, dstSlot)
		dstSlot ^= 1
	}
	return s.subdivideFinal(sc, dstSlot)
}

// TriangleCount returns the number of triangles of in: len(Indices)/3, or len(Positions)/3 when in has no indices.
func TriangleCount(in Input) int {
	if len(in.Indices) > 0 {
		return len(in.Indices) / 3
	}
	return len(in.Positions) / 3
}

// NormalizeWeights normalizes non-negative joint weights so their sum equals 1, as render3d.NormalizeSkinWeights documents: the weights are divided by their largest component before summing, and a non-finite weight or a sum that is zero or negative gives (1, 0, 0, 0).
func NormalizeWeights(w math3d.Vec4) math3d.Vec4 {
	if !finite(w.X) || !finite(w.Y) || !finite(w.Z) || !finite(w.W) {
		return math3d.Vec4{X: 1}
	}
	largest := max(w.X, w.Y, w.Z, w.W)
	if largest <= 0 {
		return math3d.Vec4{X: 1}
	}
	x, y, z, ww := w.X/largest, w.Y/largest, w.Z/largest, w.W/largest
	sum := x + y + z + ww
	if sum <= 0 {
		return math3d.Vec4{X: 1}
	}
	inv := 1 / sum
	return math3d.Vec4{X: x * inv, Y: y * inv, Z: z * inv, W: ww * inv}
}

func finite(f float32) bool { return !math.IsNaN(float64(f)) && !math.IsInf(float64(f), 0) }

// subdivideWeldQuant is the weld grid of [Subdivide]: positions that round to the same multiple of 1/subdivideWeldQuant on every axis are one vertex of the surface.
const subdivideWeldQuant = 1e5

// subdivideCornerCos is the cosine of the angle below which the two boundary edges at a boundary vertex make a corner that Loop's boundary rule keeps in place: 135 degrees, so a boundary that turns by more than 45 degrees there keeps its corner.
const subdivideCornerCos = -0.70710678

// skinInfluence holds one vertex's canonicalized top-4 skinning influences: sorted by descending weight (ties by ascending joint index), normalized, with joint 0 in zero-weight slots.
type skinInfluence struct {
	joints  [4]uint16
	weights math3d.Vec4
}

// skinAccum accumulates joint weights in float64 across a vertex neighborhood in O(1) time.
// An inline 64-joint table handles typical rigged meshes with zero heap allocation, spilling to
// a dynamically sized slice only when a mesh references joint indices >= 64.
type skinAccum struct {
	inlineW [64]float64
	inlineT [64]uint16
	heapW   []float64
	heapT   []uint16
	w       []float64
	t       []uint16
	count   int
}

func (a *skinAccum) prepare(numJoints int) {
	a.count = 0
	if numJoints <= len(a.inlineW) {
		a.w = a.inlineW[:numJoints]
		clear(a.w)
		a.t = a.inlineT[:numJoints]
		return
	}
	a.w = resizeZero(&a.heapW, numJoints)
	a.t = resizeNoZero(&a.heapT, numJoints)
}

func (a *skinAccum) reset() {
	if len(a.w) == 0 {
		a.prepare(MaxJoints)
		return
	}
	w, t := a.w, a.t
	for i := range a.count {
		w[t[i]] = 0
	}
	a.count = 0
}

func (a *skinAccum) add(inf skinInfluence, scale float64) {
	if scale <= 0 {
		return
	}
	w, t := a.w, a.t
	if v := float64(float64(inf.weights.X) * scale); v > 0 {
		j := inf.joints[0]
		if w[j] == 0 {
			t[a.count] = j
			a.count++
		}
		w[j] += v
	}
	if v := float64(float64(inf.weights.Y) * scale); v > 0 {
		j := inf.joints[1]
		if w[j] == 0 {
			t[a.count] = j
			a.count++
		}
		w[j] += v
	}
	if v := float64(float64(inf.weights.Z) * scale); v > 0 {
		j := inf.joints[2]
		if w[j] == 0 {
			t[a.count] = j
			a.count++
		}
		w[j] += v
	}
	if v := float64(float64(inf.weights.W) * scale); v > 0 {
		j := inf.joints[3]
		if w[j] == 0 {
			t[a.count] = j
			a.count++
		}
		w[j] += v
	}
}

func (a *skinAccum) finish(fallbackJoint uint16) skinInfluence {
	var topJ [4]uint16
	var topW [4]float64
	n := 0
	weights, touched := a.w, a.t
	for i := range a.count {
		j := touched[i]
		w := weights[j]
		if w <= 0 {
			continue
		}
		pos := n
		for pos > 0 && (w > topW[pos-1] || (w == topW[pos-1] && j < topJ[pos-1])) {
			pos--
		}
		if pos >= 4 {
			continue
		}
		if n < 4 {
			n++
		}
		for k := n - 1; k > pos; k-- {
			topJ[k] = topJ[k-1]
			topW[k] = topW[k-1]
		}
		topJ[pos] = j
		topW[pos] = w
	}
	if n == 0 {
		return skinInfluence{
			joints:  [4]uint16{fallbackJoint},
			weights: math3d.Vec4{X: 1},
		}
	}
	// Divide by the largest weight before summing to prevent overflow/underflow for extreme weights.
	largest := topW[0]
	ratios := [4]float64{1, topW[1] / largest, topW[2] / largest, topW[3] / largest}
	inv := 1.0 / (ratios[0] + ratios[1] + ratios[2] + ratios[3])
	var outJ [4]uint16
	var outW [4]float32
	for k := range n {
		w := float32(ratios[k] * inv)
		if w > 0 {
			outJ[k] = topJ[k]
			outW[k] = w
		}
	}
	nw := NormalizeWeights(math3d.Vec4{X: outW[0], Y: outW[1], Z: outW[2], W: outW[3]})
	ws := [4]float32{nw.X, nw.Y, nw.Z, nw.W}
	for k := range 4 {
		if ws[k] == 0 {
			outJ[k] = 0
		}
	}
	// Keep ascending joint order when float64->float32 rounding turns close weights into a tie.
	for i := 1; i < 4; i++ {
		for k := i; k > 0 && ws[k] > 0 && ws[k-1] == ws[k] && outJ[k] < outJ[k-1]; k-- {
			outJ[k-1], outJ[k] = outJ[k], outJ[k-1]
		}
	}
	return skinInfluence{
		joints:  outJ,
		weights: math3d.Vec4{X: ws[0], Y: ws[1], Z: ws[2], W: ws[3]},
	}
}

// loopSurface is a triangle mesh during Loop subdivision: welded positions for the topology and, per triangle corner, an index into separate attribute arrays.
type loopSurface struct {
	pos []math3d.Vec3
	// geo holds three welded position indices per triangle.
	geo []uint32
	// attr holds three attribute indices per triangle, into uv, uv2, color, linearColor and custom; it is nil when the mesh has no attributes.
	attr        []uint32
	uv          []math3d.Vec2
	uv2         []math3d.Vec2
	color       []core.Color
	linearColor []math3d.Vec4
	custom      []Attribute
	// ownsAttrs reports whether uv, uv2, color, linearColor, and custom.Data are scratch-owned
	// buffers (true after level 1) rather than aliases of Input's slices.
	ownsAttrs bool
	// skin holds one canonicalized influence per welded vertex in pos; nil for unskinned meshes.
	skin []skinInfluence
}

func quantizeWeld(v float32) float64 {
	r := math.Round(float64(v) * subdivideWeldQuant)
	if r == 0 {
		return 0
	}
	return r
}

func qKeyOf(p math3d.Vec3) qKey {
	return qKey{quantizeWeld(p.X), quantizeWeld(p.Y), quantizeWeld(p.Z)}
}

// newLoopSurface welds the positions of the validated mesh m.
func newLoopSurface(m Input, sc *subdivScratch) loopSurface {
	s, _ := newLoopSurfaceWithCanon(m, sc)
	return s
}

func newLoopSurfaceWithCanon(m Input, sc *subdivScratch) (loopSurface, []uint32) {
	nPos := len(m.Positions)
	nTri := TriangleCount(m)
	nCorners := nTri * 3

	// Load factor <= 0.5 is guaranteed because len(pos) <= nPos <= len(weldSlots)/2.
	slots := resizeZero(&sc.weldSlots, nextPow2(nPos*2))
	mask := uint64(len(slots) - 1)
	canon := resizeNoZero(&sc.canon, nPos)
	pos := resetCap(&sc.posBuf[0], nPos)

	for i, p := range m.Positions {
		k := qKeyOf(p)
		h := hashQKey(k) & mask
		var c uint32
		for {
			entry := slots[h]
			if entry == 0 {
				c = uint32(len(pos))
				slots[h] = c + 1
				pos = append(pos, p)
				break
			}
			if qKeyOf(pos[entry-1]) == k {
				c = entry - 1
				break
			}
			h = (h + 1) & mask
		}
		canon[i] = c
	}
	sc.posBuf[0] = pos

	geo := resizeNoZero(&sc.geoBuf[0], nCorners)
	hasAttr := len(m.UVs) > 0 || len(m.UV2s) > 0 || len(m.Colors) > 0 || len(m.LinearColors) > 0 || len(m.Custom) > 0
	var attr []uint32
	if len(m.Indices) > 0 {
		idx := m.Indices[:nCorners]
		for i := 0; i < nCorners; i += 3 {
			geo[i] = canon[idx[i]]
			geo[i+1] = canon[idx[i+1]]
			geo[i+2] = canon[idx[i+2]]
		}
		if hasAttr {
			// Read-only view of the input indices; subdivideAttrs never mutates s.attr.
			attr = idx
		}
	} else {
		for i := range nCorners {
			geo[i] = canon[i]
		}
		if hasAttr {
			attr = resizeNoZero(&sc.attrBuf[0], nCorners)
			for i := range nCorners {
				attr[i] = uint32(i)
			}
		}
	}

	s := loopSurface{
		pos:         pos,
		geo:         geo,
		attr:        attr,
		uv:          m.UVs,
		uv2:         m.UV2s,
		color:       m.Colors,
		linearColor: m.LinearColors,
		custom:      m.Custom,
	}
	return s, canon
}

// newSkinnedLoopSurface welds positions of m and averages normalized skin influences across vertices that weld to the same topological position.
func newSkinnedLoopSurface(m Input, joints [][4]uint16, weights []math3d.Vec4, sc *subdivScratch) loopSurface {
	s, canon := newLoopSurfaceWithCanon(m, sc)
	nv := len(s.pos)
	skin := resizeNoZero(&sc.skinBuf[0], nv)
	var maxJoint uint16
	for _, js := range joints {
		maxJoint = max(maxJoint, max(js[0], js[1]), max(js[2], js[3]))
	}
	acc := &sc.acc
	acc.prepare(int(maxJoint) + 1)
	if nv == len(canon) {
		// No positions welded, so canon[i] == i for every vertex.
		for c := range nv {
			acc.reset()
			w := NormalizeWeights(weights[c])
			acc.add(skinInfluence{joints: joints[c], weights: w}, 1.0)
			skin[c] = acc.finish(joints[c][0])
		}
		s.skin = skin
		return s
	}

	weldOff := resizeZero(&sc.weldOff, nv+1)
	for _, c := range canon {
		weldOff[c+1]++
	}
	for c := range nv {
		weldOff[c+1] += weldOff[c]
	}
	// Reuse dead weldSlots for cursor and unused geoBuf[1] for weldVerts.
	weldVerts := resizeNoZero(&sc.geoBuf[1], len(canon))
	cursor := resizeNoZero(&sc.weldSlots, nv)
	copy(cursor, weldOff[:nv])
	for i, c := range canon {
		weldVerts[cursor[c]] = uint32(i)
		cursor[c]++
	}
	for c := range nv {
		acc.reset()
		verts := weldVerts[weldOff[c]:weldOff[c+1]]
		for _, idx := range verts {
			w := NormalizeWeights(weights[idx])
			acc.add(skinInfluence{joints: joints[idx], weights: w}, 1.0)
		}
		skin[c] = acc.finish(joints[verts[0]][0])
	}
	s.skin = skin
	return s
}

// loopEdge is an undirected edge between welded vertices, a <= b.
type loopEdge struct{ a, b uint32 }

func makeLoopEdge(a, b uint32) loopEdge {
	if a > b {
		a, b = b, a
	}
	return loopEdge{a, b}
}

const (
	edgeOneFace   = math.MaxUint32
	edgeMultiFace = math.MaxUint32 - 1
)

// loopEdgeInfo collects the triangles around one edge in 16 bytes (power-of-2 stride):
// opp1 is edgeOneFace when 1 triangle uses the edge, the second opposite vertex when 2 do,
// and edgeMultiFace when 3 or more triangles share the edge.
type loopEdgeInfo struct {
	e    loopEdge
	opp0 uint32
	opp1 uint32
}

func rehashEdges(slots *[]uint32, edges []loopEdgeInfo) []uint32 {
	newSlots := resizeZero(slots, len(*slots)*2)
	mask := uint64(len(newSlots) - 1)
	for i := range edges {
		e := edges[i].e
		h := hashPair(e.a, e.b) & mask
		for newSlots[h] != 0 {
			h = (h + 1) & mask
		}
		newSlots[h] = uint32(i) + 1
	}
	return newSlots
}

// subdivideTopology computes the refined even/odd vertex positions (and skin influences when present)
// and per-triangle edge indices for one round of Loop subdivision. When directOutput is true, refined
// positions (and skin influences when present) are allocated directly as final Output slices instead
// of growing sc's intermediate position/skin buffers.
func (s loopSurface) subdivideTopology(sc *subdivScratch, dstSlot int, directOutput bool) ([]math3d.Vec3, []skinInfluence, [][4]uint16, []math3d.Vec4, []uint32, int) {
	nTri := len(s.geo) / 3
	estEdges := nTri*3/2 + nTri/16 + 16
	edgeSlots := resizeZero(&sc.edgeSlots, nextPow2(estEdges*3/2+2))
	mask := uint64(len(edgeSlots) - 1)
	edges := resetCap(&sc.edges, estEdges)
	triEdges := resizeNoZero(&sc.triEdges, len(s.geo))

	for t := range nTri {
		base := t * 3
		g0, g1, g2 := s.geo[base], s.geo[base+1], s.geo[base+2]
		corners := [3][3]uint32{{g0, g1, g2}, {g1, g2, g0}, {g2, g0, g1}}
		for k := range 3 {
			e := makeLoopEdge(corners[k][0], corners[k][1])
			h := hashPair(e.a, e.b) & mask
			var i uint32
			for {
				entry := edgeSlots[h]
				if entry == 0 {
					if (len(edges)+1)*3 >= len(edgeSlots)*2 {
						edgeSlots = rehashEdges(&sc.edgeSlots, edges)
						mask = uint64(len(edgeSlots) - 1)
						h = hashPair(e.a, e.b) & mask
						for edgeSlots[h] != 0 {
							h = (h + 1) & mask
						}
					}
					i = uint32(len(edges))
					edgeSlots[h] = i + 1
					edges = append(edges, loopEdgeInfo{e: e, opp0: corners[k][2], opp1: edgeOneFace})
					break
				}
				if edges[entry-1].e == e {
					i = entry - 1
					info := &edges[i]
					if info.opp1 == edgeOneFace {
						info.opp1 = corners[k][2]
					} else {
						info.opp1 = edgeMultiFace
					}
					break
				}
				h = (h + 1) & mask
			}
			triEdges[base+k] = i
		}
	}
	sc.edges = edges
	numEdges := len(edges)

	// Even (old) vertices: Loop's weights over interior neighbors, or the boundary rule over crease neighbors.
	nv := len(s.pos)
	totalVerts := nv + numEdges
	var sum []math3d.Vec3
	if !directOutput && cap(sc.sum) < totalVerts {
		sc.sum = make([]math3d.Vec3, nv, totalVerts)
		sum = sc.sum
	} else {
		sum = resizeZero(&sc.sum, nv)
	}
	// Reuse dead canon for valence and dead weldSlots for creases.
	valence := resizeZero(&sc.canon, nv)
	creases := resizeZero(&sc.weldSlots, nv)
	creaseNb := resizeNoZero(&sc.creaseNb, nv)
	for i := range edges {
		info := &edges[i]
		a, b := info.e.a, info.e.b
		if a == b {
			continue
		}
		if info.opp1 < edgeMultiFace {
			sum[a] = sum[a].Add(s.pos[b])
			sum[b] = sum[b].Add(s.pos[a])
			valence[a]++
			valence[b]++
			continue
		}
		if ca := creases[a]; ca < 2 {
			creaseNb[a][ca] = b
		}
		creases[a]++
		if cb := creases[b]; cb < 2 {
			creaseNb[b][cb] = a
		}
		creases[b]++
	}

	var nextPos []math3d.Vec3
	if directOutput {
		nextPos = make([]math3d.Vec3, totalVerts)
	} else {
		nextPos = resizeNoZero(&sc.posBuf[dstSlot], totalVerts)
	}
	hasSkin := len(s.skin) > 0
	var nbOff []uint32
	var nbVerts []uint32
	var nextSkin []skinInfluence
	var outJoints [][4]uint16
	var outWeights []math3d.Vec4
	var acc *skinAccum
	if hasSkin {
		nbOff = resizeNoZero(&sc.nbOff, nv+1)
		nbOff[0] = 0
		for v := range nv {
			nbOff[v+1] = nbOff[v] + valence[v]
		}
		// sc.edgeSlots is dead after the edge loop; reuse it for nbVerts, and sc.weldOff for cursor.
		nbVerts = resizeNoZero(&sc.edgeSlots, int(nbOff[nv]))
		cursor := resizeNoZero(&sc.weldOff, nv)
		copy(cursor, nbOff[:nv])
		for i := range edges {
			info := &edges[i]
			a, b := info.e.a, info.e.b
			if a == b || info.opp1 >= edgeMultiFace {
				continue
			}
			nbVerts[cursor[a]] = b
			cursor[a]++
			nbVerts[cursor[b]] = a
			cursor[b]++
		}
		if directOutput {
			outJoints = make([][4]uint16, totalVerts)
			outWeights = make([]math3d.Vec4, totalVerts)
		} else {
			nextSkin = resizeNoZero(&sc.skinBuf[dstSlot], totalVerts)
		}
		acc = &sc.acc
	}
	for v, p := range s.pos {
		switch {
		case creases[v] == 2:
			n0, n1 := s.pos[creaseNb[v][0]], s.pos[creaseNb[v][1]]
			if dot(unit(n0.Sub(p)), unit(n1.Sub(p))) > subdivideCornerCos {
				nextPos[v] = p
				if hasSkin {
					sk := s.skin[v]
					if directOutput {
						outJoints[v], outWeights[v] = sk.joints, sk.weights
					} else {
						nextSkin[v] = sk
					}
				}
				continue
			}
			nextPos[v] = blend(p, 0.75, n0.Add(n1), 0.125)
			if hasSkin {
				acc.reset()
				acc.add(s.skin[v], 0.75)
				acc.add(s.skin[creaseNb[v][0]], 0.125)
				acc.add(s.skin[creaseNb[v][1]], 0.125)
				sk := acc.finish(s.skin[v].joints[0])
				if directOutput {
					outJoints[v], outWeights[v] = sk.joints, sk.weights
				} else {
					nextSkin[v] = sk
				}
			}
		case creases[v] > 0 || valence[v] == 0:
			nextPos[v] = p
			if hasSkin {
				sk := s.skin[v]
				if directOutput {
					outJoints[v], outWeights[v] = sk.joints, sk.weights
				} else {
					nextSkin[v] = sk
				}
			}
		default:
			kv := valence[v]
			k := float64(kv)
			var beta64 float64
			if int(kv) < len(loopBetaTable) {
				beta64 = loopBetaTable[kv]
			} else {
				beta64 = loopBeta(k)
			}
			beta := float32(beta64)
			nextPos[v] = blend(p, 1-float32(float32(k)*beta), sum[v], beta)
			if hasSkin {
				acc.reset()
				acc.add(s.skin[v], 1-float64(k*beta64))
				for _, nb := range nbVerts[nbOff[v]:nbOff[v+1]] {
					acc.add(s.skin[nb], beta64)
				}
				sk := acc.finish(s.skin[v].joints[0])
				if directOutput {
					outJoints[v], outWeights[v] = sk.joints, sk.weights
				} else {
					nextSkin[v] = sk
				}
			}
		}
	}
	// Odd (new) vertices, one per edge.
	for ei := range edges {
		info := &edges[ei]
		a, b := s.pos[info.e.a], s.pos[info.e.b]
		dst := nv + ei
		if info.opp1 < edgeMultiFace && info.e.a != info.e.b {
			o0, o1 := s.pos[info.opp0], s.pos[info.opp1]
			nextPos[dst] = blend(a.Add(b), 0.375, o0.Add(o1), 0.125)
			if hasSkin {
				acc.reset()
				acc.add(s.skin[info.e.a], 0.375)
				acc.add(s.skin[info.e.b], 0.375)
				acc.add(s.skin[info.opp0], 0.125)
				acc.add(s.skin[info.opp1], 0.125)
				sk := acc.finish(s.skin[info.e.a].joints[0])
				if directOutput {
					outJoints[dst], outWeights[dst] = sk.joints, sk.weights
				} else {
					nextSkin[dst] = sk
				}
			}
			continue
		}
		nextPos[dst] = a.Add(b).Scale(0.5)
		if hasSkin {
			acc.reset()
			acc.add(s.skin[info.e.a], 0.5)
			acc.add(s.skin[info.e.b], 0.5)
			sk := acc.finish(s.skin[info.e.a].joints[0])
			if directOutput {
				outJoints[dst], outWeights[dst] = sk.joints, sk.weights
			} else {
				nextSkin[dst] = sk
			}
		}
	}
	return nextPos, nextSkin, outJoints, outWeights, triEdges, numEdges
}

// subdivide returns s after one round of Loop subdivision. Each triangle becomes four, in its place in the triangle order: one at each of its corners, then the middle one.
func (s loopSurface) subdivide(sc *subdivScratch, dstSlot int) loopSurface {
	nextPos, nextSkin, _, _, triEdges, numEdges := s.subdivideTopology(sc, dstSlot, false)
	next := loopSurface{pos: nextPos, skin: nextSkin}
	nTri := len(s.geo) / 3
	nextGeo := resizeNoZero(&sc.geoBuf[dstSlot], len(s.geo)*4)
	nv32 := uint32(len(s.pos))
	for t := range nTri {
		tb := t * 3
		ob := t * 12
		a, b, c := s.geo[tb], s.geo[tb+1], s.geo[tb+2]
		ab, bc, ca := nv32+triEdges[tb], nv32+triEdges[tb+1], nv32+triEdges[tb+2]
		nextGeo[ob] = a
		nextGeo[ob+1] = ab
		nextGeo[ob+2] = ca
		nextGeo[ob+3] = ab
		nextGeo[ob+4] = b
		nextGeo[ob+5] = bc
		nextGeo[ob+6] = ca
		nextGeo[ob+7] = bc
		nextGeo[ob+8] = c
		nextGeo[ob+9] = ab
		nextGeo[ob+10] = bc
		nextGeo[ob+11] = ca
	}
	next.geo = nextGeo
	if s.attr != nil {
		next.subdivideAttrs(s, triEdges, numEdges, sc, dstSlot)
	}
	return next
}

// accumulateSubdivNormals computes smooth vertex normals over the 4 child triangles of each parent triangle
// without materializing the 4x child geometry index buffer, matching buildMesh's cross-product evaluation order.
func accumulateSubdivNormals(normals, pos []math3d.Vec3, geo, triEdges []uint32, nv32 uint32) {
	nTri := len(geo) / 3
	for t := range nTri {
		tb := t * 3
		a, b, c := geo[tb], geo[tb+1], geo[tb+2]
		ab, bc, ca := nv32+triEdges[tb], nv32+triEdges[tb+1], nv32+triEdges[tb+2]
		tris := [4][3]uint32{{a, ab, ca}, {ab, b, bc}, {ca, bc, c}, {ab, bc, ca}}
		for _, tri := range tris {
			i0, i1, i2 := tri[0], tri[1], tri[2]
			n := triNormal(pos[i0], pos[i1], pos[i2])
			normals[i0] = normals[i0].Add(n)
			normals[i1] = normals[i1].Add(n)
			normals[i2] = normals[i2].Add(n)
		}
	}
	for i := range normals {
		normals[i] = unit(normals[i])
	}
}

// resolveFinalMidpoint returns the attribute midpoint ID for unordered attribute pair {a, b}
// lying on geometry edge ei; kept tiny so Go inlines the non-seam fast path.
func (sc *subdivScratch) resolveFinalMidpoint(edgeMidKey []uint64, n, baseSeam, ei, a, b uint32) uint32 {
	if a == b {
		return a
	}
	if a > b {
		a, b = b, a
	}
	key := (uint64(a) << 32) | uint64(b)
	if ek := edgeMidKey[ei]; ek == key {
		return n + ei
	} else if ek == 0 {
		edgeMidKey[ei] = key
		return n + ei
	}
	return sc.resolveFinalSeamMidpoint(baseSeam, key)
}

func (sc *subdivScratch) resolveFinalSeamMidpoint(baseSeam uint32, key uint64) uint32 {
	if idx, ok := sc.seamMap[key]; ok {
		return idx
	}
	if sc.seamMap == nil {
		sc.seamMap = make(map[uint64]uint32, 64)
	}
	idx := baseSeam + uint32(len(sc.seamPairs))
	sc.seamPairs = append(sc.seamPairs, key)
	sc.seamMap[key] = idx
	return idx
}

// subdivideFinal fuses the last Loop subdivision round with Output mesh assembly so the final
// 4x triangle-corner geometry and attribute index buffers never need to be allocated in scratch.
func (s loopSurface) subdivideFinal(sc *subdivScratch, dstSlot int) Output {
	nTri := len(s.geo) / 3
	nv32 := uint32(len(s.pos))

	if s.attr == nil {
		outPos, _, outJoints, outWeights, triEdges, _ := s.subdivideTopology(sc, dstSlot, true)
		outIndices := make([]uint32, len(s.geo)*4)
		for t := range nTri {
			tb := t * 3
			ob := t * 12
			a, b, c := s.geo[tb], s.geo[tb+1], s.geo[tb+2]
			ab, bc, ca := nv32+triEdges[tb], nv32+triEdges[tb+1], nv32+triEdges[tb+2]
			outIndices[ob] = a
			outIndices[ob+1] = ab
			outIndices[ob+2] = ca
			outIndices[ob+3] = ab
			outIndices[ob+4] = b
			outIndices[ob+5] = bc
			outIndices[ob+6] = ca
			outIndices[ob+7] = bc
			outIndices[ob+8] = c
			outIndices[ob+9] = ab
			outIndices[ob+10] = bc
			outIndices[ob+11] = ca
		}
		normals := make([]math3d.Vec3, len(outPos))
		accumulateSubdivNormals(normals, outPos, s.geo, triEdges, nv32)
		return Output{
			Positions: outPos,
			Normals:   normals,
			Indices:   outIndices,
			Joints:    outJoints,
			Weights:   outWeights,
		}
	}

	nextPos, nextSkin, _, _, triEdges, numEdges := s.subdivideTopology(sc, dstSlot, false)
	totalVerts := len(nextPos)
	// sc.sum is dead after subdivideTopology; reuse it for smooth vertex normals.
	normals := resizeZero(&sc.sum, totalVerts)
	accumulateSubdivNormals(normals, nextPos, s.geo, triEdges, nv32)

	n := uint32(max(len(s.uv), len(s.uv2), len(s.color), len(s.linearColor)))
	for _, a := range s.custom {
		n = max(n, uint32(len(a.Data)/a.Components))
	}
	baseSeam := n + uint32(numEdges)
	needCap := int(baseSeam) + numEdges/8 + 64

	hasUV := len(s.uv) > 0
	hasUV2 := len(s.uv2) > 0
	hasColor := len(s.color) > 0
	hasLinColor := len(s.linearColor) > 0
	hasCustom := len(s.custom) > 0
	hasSkin := len(nextSkin) > 0

	// Every distinct unordered attribute edge {a, b} (a != b) lies on one unique geometry edge ei
	// because attribute indices strictly refine welded geometry indices at every level.
	// Store the first attribute pair directly at edgeMidKey[ei] with midpoint ID (n + ei), and
	// spill only UV/attribute seam edges to seamPairs/seamMap with ID (n + numEdges + seamIdx).
	// Midpoint attribute values are interpolated directly into Output, eliminating all intermediate
	// midpoint attribute buffers.
	edgeMidKey := resizeZero(&sc.attrMidKeys, numEdges)
	sc.seamPairs = sc.seamPairs[:0]
	clear(sc.seamMap)

	// sc.edgeSlots and sc.weldSlots are dead after subdivideTopology; reuse them for attrVert and attrGeo.
	attrVert := resizeZero(&sc.edgeSlots, needCap)
	attrGeo := resizeNoZero(&sc.weldSlots, needCap)
	// Reuse dstSlot buffers to record each unique output vertex's (geo, attr) pair (size nOut, ~6x smaller than 4*len(s.geo)).
	outGeo := resetCap(&sc.geoBuf[dstSlot], needCap)
	outAttr := resetCap(&sc.attrBuf[dstSlot], needCap)
	var overflow map[[2]uint32]uint32
	outIndices := make([]uint32, len(s.geo)*4)

	for t := range nTri {
		tb := t * 3
		ob := t * 12
		ga, gb, gc := s.geo[tb], s.geo[tb+1], s.geo[tb+2]
		e0, e1, e2 := triEdges[tb], triEdges[tb+1], triEdges[tb+2]
		gab, gbc, gca := nv32+e0, nv32+e1, nv32+e2
		aa, ab, ac := s.attr[tb], s.attr[tb+1], s.attr[tb+2]
		aab := sc.resolveFinalMidpoint(edgeMidKey, n, baseSeam, e0, aa, ab)
		abc := sc.resolveFinalMidpoint(edgeMidKey, n, baseSeam, e1, ab, ac)
		aca := sc.resolveFinalMidpoint(edgeMidKey, n, baseSeam, e2, ac, aa)

		gs := [12]uint32{ga, gab, gca, gab, gb, gbc, gca, gbc, gc, gab, gbc, gca}
		as := [12]uint32{aa, aab, aca, aab, ab, abc, aca, abc, ac, aab, abc, aca}
		for c := range 12 {
			g, a := gs[c], as[c]
			if int(a) >= len(attrVert) {
				newLen := max(int(a)+1, len(attrVert)*2)
				if cap(attrVert) >= newLen {
					oldLen := len(attrVert)
					attrVert = attrVert[:newLen]
					clear(attrVert[oldLen:])
				} else {
					grown := make([]uint32, newLen)
					copy(grown, attrVert)
					attrVert = grown
				}
				if cap(attrGeo) >= newLen {
					attrGeo = attrGeo[:newLen]
				} else {
					grown := make([]uint32, newLen)
					copy(grown, attrGeo)
					attrGeo = grown
				}
			}
			if vp1 := attrVert[a]; vp1 == 0 {
				v := uint32(len(outGeo))
				attrVert[a] = v + 1
				attrGeo[a] = g
				outGeo = append(outGeo, g)
				outAttr = append(outAttr, a)
				outIndices[ob+c] = v
			} else if attrGeo[a] == g {
				outIndices[ob+c] = vp1 - 1
			} else {
				key := [2]uint32{g, a}
				v, ok := overflow[key]
				if !ok {
					if overflow == nil {
						overflow = make(map[[2]uint32]uint32)
					}
					v = uint32(len(outGeo))
					overflow[key] = v
					outGeo = append(outGeo, g)
					outAttr = append(outAttr, a)
				}
				outIndices[ob+c] = v
			}
		}
	}

	sc.edgeSlots = attrVert
	sc.weldSlots = attrGeo
	sc.geoBuf[dstSlot] = outGeo
	sc.attrBuf[dstSlot] = outAttr
	seamPairs := sc.seamPairs

	out := Output{Indices: outIndices}
	if hasCustom {
		out.Custom = make([]Attribute, len(s.custom))
		for ci, ca := range s.custom {
			out.Custom[ci].Components = ca.Components
		}
	}
	nOut := len(outGeo)
	if nOut == 0 {
		return out
	}

	outPos := make([]math3d.Vec3, nOut)
	outNrm := make([]math3d.Vec3, nOut)
	for v, g := range outGeo {
		outPos[v] = nextPos[g]
		outNrm[v] = normals[g]
	}
	out.Positions = outPos
	out.Normals = outNrm

	if hasUV && !hasUV2 && !hasColor && !hasLinColor && !hasCustom {
		outUV := make([]math3d.Vec2, nOut)
		sUV := s.uv
		for v, a := range outAttr {
			if a < n {
				outUV[v] = sUV[a]
			} else {
				var key uint64
				if a < baseSeam {
					key = edgeMidKey[a-n]
				} else {
					key = seamPairs[a-baseSeam]
				}
				outUV[v] = sUV[uint32(key>>32)].Add(sUV[uint32(key)]).Scale(0.5)
			}
		}
		out.UVs = outUV
	} else {
		var outUV, outUV2 []math3d.Vec2
		var outCol []core.Color
		var outLin []math3d.Vec4
		if hasUV {
			outUV = make([]math3d.Vec2, nOut)
		}
		if hasUV2 {
			outUV2 = make([]math3d.Vec2, nOut)
		}
		if hasColor {
			outCol = make([]core.Color, nOut)
		}
		if hasLinColor {
			outLin = make([]math3d.Vec4, nOut)
		}
		for ci, ca := range s.custom {
			out.Custom[ci].Data = make([]float32, nOut*ca.Components)
		}
		for v, a := range outAttr {
			if a < n {
				if hasUV {
					outUV[v] = s.uv[a]
				}
				if hasUV2 {
					outUV2[v] = s.uv2[a]
				}
				if hasColor {
					outCol[v] = s.color[a]
				}
				if hasLinColor {
					outLin[v] = s.linearColor[a]
				}
				for ci, ca := range s.custom {
					k := ca.Components
					copy(out.Custom[ci].Data[v*k:v*k+k], ca.Data[int(a)*k:int(a)*k+k])
				}
			} else {
				var key uint64
				if a < baseSeam {
					key = edgeMidKey[a-n]
				} else {
					key = seamPairs[a-baseSeam]
				}
				pa, pb := uint32(key>>32), uint32(key)
				if hasUV {
					outUV[v] = s.uv[pa].Add(s.uv[pb]).Scale(0.5)
				}
				if hasUV2 {
					outUV2[v] = s.uv2[pa].Add(s.uv2[pb]).Scale(0.5)
				}
				if hasColor {
					outCol[v] = midColor(s.color[pa], s.color[pb])
				}
				if hasLinColor {
					outLin[v] = midLinearColor(s.linearColor[pa], s.linearColor[pb])
				}
				for ci, ca := range s.custom {
					k := ca.Components
					src := ca.Data
					dst := out.Custom[ci].Data
					vo, ai, bi := v*k, int(pa)*k, int(pb)*k
					for j := range k {
						dst[vo+j] = float32(0.5 * (float64(src[ai+j]) + float64(src[bi+j])))
					}
				}
			}
		}
		out.UVs = outUV
		out.UV2s = outUV2
		out.Colors = outCol
		out.LinearColors = outLin
	}
	if hasSkin {
		outJoints := make([][4]uint16, nOut)
		outWeights := make([]math3d.Vec4, nOut)
		for v, g := range outGeo {
			sk := nextSkin[g]
			outJoints[v] = sk.joints
			outWeights[v] = sk.weights
		}
		out.Joints = outJoints
		out.Weights = outWeights
	}
	return out
}

func growAttrSlice[T any](buf *[]T, src []T, owns bool, needCap int) []T {
	if len(src) == 0 {
		return nil
	}
	if !owns {
		if cap(*buf) < needCap {
			*buf = make([]T, len(src), needCap)
		} else {
			*buf = (*buf)[:len(src)]
		}
		copy(*buf, src)
		return *buf
	}
	if cap(*buf) < needCap {
		grown := make([]T, len(src), needCap)
		copy(grown, src)
		*buf = grown
	}
	return *buf
}

// subdivideAttrs fills next's attributes from s: each corner keeps its attribute, and each edge of a triangle gets the midpoint of its two corners' attributes, shared by the triangles whose corners on that edge share both attributes.
func (next *loopSurface) subdivideAttrs(s loopSurface, triEdges []uint32, numGeoEdges int, sc *subdivScratch, dstSlot int) {
	n := uint32(max(len(s.uv), len(s.uv2), len(s.color), len(s.linearColor)))
	for _, a := range s.custom {
		n = max(n, uint32(len(a.Data)/a.Components))
	}
	estNew := numGeoEdges + numGeoEdges/8 + 64
	needCap := int(n) + estNew

	uv := growAttrSlice(&sc.uvBuf, s.uv, s.ownsAttrs, needCap)
	uv2 := growAttrSlice(&sc.uv2Buf, s.uv2, s.ownsAttrs, needCap)
	col := growAttrSlice(&sc.colorBuf, s.color, s.ownsAttrs, needCap)
	linCol := growAttrSlice(&sc.linearColorBuf, s.linearColor, s.ownsAttrs, needCap)

	var custom []Attribute
	if len(s.custom) > 0 {
		if len(sc.customBuf) < len(s.custom) {
			grown := make([][]float32, len(s.custom))
			copy(grown, sc.customBuf)
			sc.customBuf = grown
		}
		custom = make([]Attribute, len(s.custom))
		for i, a := range s.custom {
			data := growAttrSlice(&sc.customBuf[i], a.Data, s.ownsAttrs, needCap*a.Components)
			custom[i] = Attribute{Components: a.Components, Data: data}
		}
	}

	hasUV := len(uv) > 0
	hasUV2 := len(uv2) > 0
	hasColor := len(col) > 0
	hasLinColor := len(linCol) > 0
	hasCustom := len(custom) > 0

	edgeMidKey := resizeZero(&sc.attrMidKeys, numGeoEdges)
	// sc.weldSlots is dead during subdivideAttrs; reuse it for edgeMidIdx.
	edgeMidIdx := resizeNoZero(&sc.weldSlots, numGeoEdges)
	clear(sc.seamMap)
	var midCount uint32

	appendMid := func(a, b uint32) {
		if hasUV {
			uv = append(uv, uv[a].Add(uv[b]).Scale(0.5))
		}
		if hasUV2 {
			uv2 = append(uv2, uv2[a].Add(uv2[b]).Scale(0.5))
		}
		if hasColor {
			col = append(col, midColor(col[a], col[b]))
		}
		if hasLinColor {
			linCol = append(linCol, midLinearColor(linCol[a], linCol[b]))
		}
		if hasCustom {
			for ci := range custom {
				c := &custom[ci]
				k := c.Components
				ai, bi := int(a)*k, int(b)*k
				for j := range k {
					c.Data = append(c.Data, float32(0.5*(float64(c.Data[ai+j])+float64(c.Data[bi+j]))))
				}
			}
		}
	}

	midpoint := func(ei, a, b uint32) uint32 {
		if a == b {
			return a
		}
		if a > b {
			a, b = b, a
		}
		key := (uint64(a) << 32) | uint64(b)
		if ek := edgeMidKey[ei]; ek == key {
			return edgeMidIdx[ei]
		} else if ek == 0 {
			idx := n + midCount
			midCount++
			edgeMidKey[ei] = key
			edgeMidIdx[ei] = idx
			appendMid(a, b)
			return idx
		}
		if idx, ok := sc.seamMap[key]; ok {
			return idx
		}
		if sc.seamMap == nil {
			sc.seamMap = make(map[uint64]uint32, 64)
		}
		idx := n + midCount
		midCount++
		sc.seamMap[key] = idx
		appendMid(a, b)
		return idx
	}

	nextAttr := resizeNoZero(&sc.attrBuf[dstSlot], len(s.attr)*4)
	for t := 0; t < len(s.attr); t += 3 {
		a, b, c := s.attr[t], s.attr[t+1], s.attr[t+2]
		ab, bc, ca := midpoint(triEdges[t], a, b), midpoint(triEdges[t+1], b, c), midpoint(triEdges[t+2], c, a)
		ob := t * 4
		nextAttr[ob] = a
		nextAttr[ob+1] = ab
		nextAttr[ob+2] = ca
		nextAttr[ob+3] = ab
		nextAttr[ob+4] = b
		nextAttr[ob+5] = bc
		nextAttr[ob+6] = ca
		nextAttr[ob+7] = bc
		nextAttr[ob+8] = c
		nextAttr[ob+9] = ab
		nextAttr[ob+10] = bc
		nextAttr[ob+11] = ca
	}

	if hasUV {
		sc.uvBuf = uv
	}
	if hasUV2 {
		sc.uv2Buf = uv2
	}
	if hasColor {
		sc.colorBuf = col
	}
	if hasLinColor {
		sc.linearColorBuf = linCol
	}
	for ci := range custom {
		sc.customBuf[ci] = custom[ci].Data
	}

	next.attr = nextAttr
	next.uv = uv
	next.uv2 = uv2
	next.color = col
	next.linearColor = linCol
	next.custom = custom
	next.ownsAttrs = true
}

// midColor returns the channel-wise average of the packed 0xRRGGBBAA colors a and b, rounding halves up.
func midColor(a, b core.Color) core.Color {
	var out core.Color
	for shift := 0; shift < 32; shift += 8 {
		ca, cb := (a>>shift)&0xFF, (b>>shift)&0xFF
		out |= ((ca + cb + 1) / 2) << shift
	}
	return out
}

// midLinearColor returns the channel-wise linear midpoint of a and b in float64 precision.
func midLinearColor(a, b math3d.Vec4) math3d.Vec4 {
	return math3d.Vec4{
		X: float32(0.5 * (float64(a.X) + float64(b.X))),
		Y: float32(0.5 * (float64(a.Y) + float64(b.Y))),
		Z: float32(0.5 * (float64(a.Z) + float64(b.Z))),
		W: float32(0.5 * (float64(a.W) + float64(b.W))),
	}
}

// buildMesh returns s as indexed geometry with smooth normals averaged over the welded surface and, for a skinned surface, its welded skin influences.
func (s loopSurface) buildMesh(sc *subdivScratch) Output {
	var normals []math3d.Vec3
	if s.attr == nil {
		normals = make([]math3d.Vec3, len(s.pos))
	} else {
		normals = resizeZero(&sc.sum, len(s.pos))
	}
	for t := 0; t < len(s.geo); t += 3 {
		a, b, c := s.geo[t], s.geo[t+1], s.geo[t+2]
		n := triNormal(s.pos[a], s.pos[b], s.pos[c])
		normals[a] = normals[a].Add(n)
		normals[b] = normals[b].Add(n)
		normals[c] = normals[c].Add(n)
	}
	for i := range normals {
		normals[i] = unit(normals[i])
	}

	hasSkin := len(s.skin) > 0
	var out Output
	out.Indices = make([]uint32, len(s.geo))

	if s.attr == nil {
		out.Positions = make([]math3d.Vec3, len(s.pos))
		copy(out.Positions, s.pos)
		out.Normals = normals
		copy(out.Indices, s.geo)
		if hasSkin {
			out.Joints = make([][4]uint16, len(s.pos))
			out.Weights = make([]math3d.Vec4, len(s.pos))
			for i, sk := range s.skin {
				out.Joints[i] = sk.joints
				out.Weights[i] = sk.weights
			}
		}
		return out
	}

	nAttr := max(len(s.uv), len(s.uv2), len(s.color), len(s.linearColor))
	for _, a := range s.custom {
		nAttr = max(nAttr, len(a.Data)/a.Components)
	}

	// Pass 1: assign unique output vertex indices in exact first-encounter order.
	// Each attribute index pairs with a single welded position except on degenerate triangles,
	// so a flat direct-indexed array handles the fast path and overflow handles collisions.
	attrVert := resizeZero(&sc.edgeSlots, nAttr)
	attrGeo := resizeNoZero(&sc.weldSlots, nAttr)
	var overflow map[[2]uint32]uint32
	var vertCount uint32
	for i, g := range s.geo {
		a := s.attr[i]
		if vp1 := attrVert[a]; vp1 == 0 {
			v := vertCount
			vertCount++
			attrVert[a] = v + 1
			attrGeo[a] = g
			out.Indices[i] = v
		} else if attrGeo[a] == g {
			out.Indices[i] = vp1 - 1
		} else {
			key := [2]uint32{g, a}
			v, ok := overflow[key]
			if !ok {
				if overflow == nil {
					overflow = make(map[[2]uint32]uint32)
				}
				v = vertCount
				vertCount++
				overflow[key] = v
			}
			out.Indices[i] = v
		}
	}

	// Pass 2: allocate output slices at exact final length and populate in first-encounter order.
	nOut := int(vertCount)
	if len(s.custom) > 0 {
		out.Custom = make([]Attribute, len(s.custom))
		for ci, ca := range s.custom {
			out.Custom[ci].Components = ca.Components
		}
	}
	if nOut == 0 {
		return out
	}
	out.Positions = make([]math3d.Vec3, nOut)
	out.Normals = make([]math3d.Vec3, nOut)
	hasUV := len(s.uv) > 0
	hasUV2 := len(s.uv2) > 0
	hasColor := len(s.color) > 0
	hasLinColor := len(s.linearColor) > 0
	if hasUV {
		out.UVs = make([]math3d.Vec2, nOut)
	}
	if hasUV2 {
		out.UV2s = make([]math3d.Vec2, nOut)
	}
	if hasColor {
		out.Colors = make([]core.Color, nOut)
	}
	if hasLinColor {
		out.LinearColors = make([]math3d.Vec4, nOut)
	}
	for ci, ca := range s.custom {
		out.Custom[ci].Data = make([]float32, nOut*ca.Components)
	}
	if hasSkin {
		out.Joints = make([][4]uint16, nOut)
		out.Weights = make([]math3d.Vec4, nOut)
	}

	var written uint32
	for i, v := range out.Indices {
		if v < written {
			continue
		}
		g := s.geo[i]
		a := s.attr[i]
		out.Positions[v] = s.pos[g]
		out.Normals[v] = normals[g]
		if hasUV {
			out.UVs[v] = s.uv[a]
		}
		if hasUV2 {
			out.UV2s[v] = s.uv2[a]
		}
		if hasColor {
			out.Colors[v] = s.color[a]
		}
		if hasLinColor {
			out.LinearColors[v] = s.linearColor[a]
		}
		for ci, ca := range s.custom {
			k := ca.Components
			copy(out.Custom[ci].Data[int(v)*k:int(v)*k+k], ca.Data[int(a)*k:int(a)*k+k])
		}
		if hasSkin {
			out.Joints[v] = s.skin[g].joints
			out.Weights[v] = s.skin[g].weights
		}
		written++
		if written == vertCount {
			break
		}
	}
	return out
}

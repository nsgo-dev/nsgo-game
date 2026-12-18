package render3d

import (
	"errors"
	"fmt"
	"math"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo/core"
)

// Limits of [Mesh.Subdivide].
const (
	// MaxSubdivideLevels is the largest number of levels [Mesh.Subdivide] accepts.
	MaxSubdivideLevels = 3
	// MaxSubdivideTriangles is the largest triangle count [Mesh.Subdivide] produces; each level multiplies the count by 4, so a mesh of more than MaxSubdivideTriangles / 4^levels triangles is refused with [ErrSubdivideTooLarge] before anything is allocated.
	MaxSubdivideTriangles = 1 << 19
)

// ErrSubdivideTooLarge is wrapped by the error [Mesh.Subdivide] returns when the result would exceed [MaxSubdivideTriangles] triangles.
var ErrSubdivideTooLarge = errors.New("render3d: subdivided mesh too large")

// subdivideWeldQuant is the weld grid of [Mesh.Subdivide]: positions that round to the same multiple of 1/subdivideWeldQuant on every axis are one vertex of the surface.
const subdivideWeldQuant = 1e5

// subdivideCornerCos is the cosine of the angle below which the two boundary edges at a boundary vertex make a corner that Loop's boundary rule keeps in place: 135 degrees, so a boundary that turns by more than 45 degrees there keeps its corner.
const subdivideCornerCos = -0.70710678

// Subdivide returns m smoothed by levels rounds of Loop subdivision, from 1 to [MaxSubdivideLevels]; m is left unchanged.
//
// Topology is built after welding positions on a fixed grid, so a mesh whose faces have their own vertices (a flat-shaded box) subdivides as one connected surface. An edge shared by exactly two triangles is smoothed with Loop's interior rules; any other edge (an open border, an unhealed seam or a non-manifold edge) is a crease that follows Loop's boundary rules, and a vertex on more or fewer than two creases, or where the two creases turn by more than 45 degrees, stays in place, so a plane keeps its outline and corners.
//
// UVs, UV2s, Colors and LinearColors are interpolated per triangle corner, linearly within each input triangle, so UV and color seams stay where they are (LinearColors are interpolated directly in linear floating-point space without 8-bit quantization). The result is indexed: its vertices are shared where both position and attributes are, and its normals are smooth across the welded surface, seams included. Tangents are regenerated when m has them. Triangle i of the result lies in triangle i / 4^levels of m, in m's triangle order, so per-triangle data such as material IDs carries over by that division. The output depends only on m and levels.
//
// It returns an error wrapping [ErrInvalidMesh] for a mesh [Mesh.Validate] refuses or levels out of range, and one wrapping [ErrSubdivideTooLarge] when the result would have more than [MaxSubdivideTriangles] triangles.
func (m Mesh) Subdivide(levels int) (Mesh, error) {
	if levels < 1 || levels > MaxSubdivideLevels {
		return Mesh{}, fmt.Errorf("%w: subdivision levels %d must be in [1, %d]", ErrInvalidMesh, levels, MaxSubdivideLevels)
	}
	if err := m.Validate(); err != nil {
		return Mesh{}, err
	}
	tris := triangleCount(m)
	if tris > MaxSubdivideTriangles>>(2*levels) {
		return Mesh{}, fmt.Errorf("%w: %d triangles subdivided %d times exceed %d", ErrSubdivideTooLarge, tris, levels, MaxSubdivideTriangles)
	}
	s := newLoopSurface(m)
	for range levels {
		s = s.subdivide()
	}
	out := s.mesh()
	if len(m.Tangents) > 0 && len(out.UVs) > 0 {
		if err := out.GenerateTangents(); err != nil {
			return Mesh{}, err
		}
	}
	return out, nil
}

// SubdivideSkinned returns m smoothed by levels rounds of Loop subdivision, from 1 to [MaxSubdivideLevels], carrying joint indices and weights across the subdivided surface; m is left unchanged.
//
// Positions, normals, UVs, UV2s, Colors, LinearColors, Tangents and triangle ordering follow [Mesh.Subdivide] identically: positions are welded on the same grid before building edges, UVs, UV2s, Colors and LinearColors interpolate linearly per triangle corner so their seams stay in place, smooth normals are averaged over the welded surface, tangents are regenerated with [Mesh.GenerateTangents] when m has tangents and UVs, and output triangle i lies in input triangle i / 4^levels.
//
// Skin influences are welded and interpolated on the topological (welded) vertices using the same Loop stencils as positions (Loop's beta weights on interior vertices, 3/4-1/8-1/8 on smooth creases, fixed on corners and non-manifold junctions, 3/8-3/8-1/8-1/8 on interior edges, and 1/2-1/2 on boundary edges). Coincident vertices split on UV or normal seams share one welded vertex and therefore receive bit-identical Joints and Weights, keeping deformed seams watertight. At each step duplicate joint indices are merged, the top four influences are kept in descending weight order (breaking ties by ascending joint index), weights are normalized via [NormalizeSkinWeights], and zero-weight slots are assigned joint index 0. JointCount is preserved. The output depends only on m and levels.
//
// It returns an error wrapping [ErrInvalidMesh] for invalid geometry or levels out of range, one wrapping [ErrInvalidSkin] for invalid skinning attributes, and one wrapping [ErrSubdivideTooLarge] when the result would have more than [MaxSubdivideTriangles] triangles.
func SubdivideSkinned(m SkinnedMesh, levels int) (SkinnedMesh, error) {
	if levels < 1 || levels > MaxSubdivideLevels {
		return SkinnedMesh{}, fmt.Errorf("%w: subdivision levels %d must be in [1, %d]", ErrInvalidMesh, levels, MaxSubdivideLevels)
	}
	if err := m.Validate(); err != nil {
		return SkinnedMesh{}, err
	}
	base := Mesh{
		Positions:    m.Positions,
		Normals:      m.Normals,
		UVs:          m.UVs,
		UV2s:         m.UV2s,
		Colors:       m.Colors,
		LinearColors: m.LinearColors,
		Indices:      m.Indices,
	}
	tris := triangleCount(base)
	if tris > MaxSubdivideTriangles>>(2*levels) {
		return SkinnedMesh{}, fmt.Errorf("%w: %d triangles subdivided %d times exceed %d", ErrSubdivideTooLarge, tris, levels, MaxSubdivideTriangles)
	}
	s := newSkinnedLoopSurface(base, m.Joints, m.Weights)
	for range levels {
		s = s.subdivide()
	}
	out := s.skinnedMesh(m.JointCount)
	if len(m.Tangents) > 0 && len(out.UVs) > 0 {
		tm := Mesh{Positions: out.Positions, Normals: out.Normals, UVs: out.UVs, Indices: out.Indices}
		if err := tm.GenerateTangents(); err != nil {
			return SkinnedMesh{}, err
		}
		out.Tangents = tm.Tangents
	}
	return out, nil
}

// triangleCount returns the number of triangles of m: len(Indices)/3, or len(Positions)/3 when m has no indices.
func triangleCount(m Mesh) int {
	if len(m.Indices) > 0 {
		return len(m.Indices) / 3
	}
	return len(m.Positions) / 3
}

// skinInfluence holds one vertex's canonicalized top-4 skinning influences: sorted by descending weight (ties by ascending joint index), normalized, with joint 0 in zero-weight slots.
type skinInfluence struct {
	joints  [4]uint16
	weights math3d.Vec4
}

// skinAccum accumulates joint weights in float64 across a vertex neighborhood without heap allocations.
type skinAccum struct {
	weights [MaxSkinJoints]float64
	touched [MaxSkinJoints]uint16
	count   int
}

func (a *skinAccum) reset() {
	for i := range a.count {
		a.weights[a.touched[i]] = 0
	}
	a.count = 0
}

func (a *skinAccum) add(inf skinInfluence, scale float64) {
	if scale <= 0 {
		return
	}
	ws := [4]float32{inf.weights.X, inf.weights.Y, inf.weights.Z, inf.weights.W}
	for k := range 4 {
		w := float64(ws[k]) * scale
		if w <= 0 {
			continue
		}
		j := inf.joints[k]
		if a.weights[j] == 0 {
			a.touched[a.count] = j
			a.count++
		}
		a.weights[j] += w
	}
}

func (a *skinAccum) finish(fallbackJoint uint16) skinInfluence {
	var topJ [4]uint16
	var topW [4]float64
	n := 0
	for i := range a.count {
		j := a.touched[i]
		w := a.weights[j]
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
	nw := NormalizeSkinWeights(math3d.Vec4{X: outW[0], Y: outW[1], Z: outW[2], W: outW[3]})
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
	// attr holds three attribute indices per triangle, into uv, uv2, color and linearColor; it is nil when the mesh has no attributes.
	attr        []uint32
	uv          []math3d.Vec2
	uv2         []math3d.Vec2
	color       []core.Color
	linearColor []math3d.Vec4
	// skin holds one canonicalized influence per welded vertex in pos; nil for unskinned meshes.
	skin []skinInfluence
}

// newLoopSurface welds the positions of the validated mesh m.
func newLoopSurface(m Mesh) loopSurface {
	s, _ := newLoopSurfaceWithCanon(m)
	return s
}

func newLoopSurfaceWithCanon(m Mesh) (loopSurface, []uint32) {
	type qKey struct{ x, y, z float64 }
	q := func(v float32) float64 {
		r := math.Round(float64(v) * subdivideWeldQuant)
		if r == 0 {
			return 0
		}
		return r
	}
	weld := make(map[qKey]uint32, len(m.Positions))
	canon := make([]uint32, len(m.Positions))
	s := loopSurface{uv: m.UVs, uv2: m.UV2s, color: m.Colors, linearColor: m.LinearColors}
	for i, p := range m.Positions {
		k := qKey{q(p.X), q(p.Y), q(p.Z)}
		c, ok := weld[k]
		if !ok {
			c = uint32(len(s.pos))
			weld[k] = c
			s.pos = append(s.pos, p)
		}
		canon[i] = c
	}
	hasAttr := len(m.UVs) > 0 || len(m.UV2s) > 0 || len(m.Colors) > 0 || len(m.LinearColors) > 0
	m.eachTriangle(func(a, b, c uint32) {
		s.geo = append(s.geo, canon[a], canon[b], canon[c])
		if hasAttr {
			s.attr = append(s.attr, a, b, c)
		}
	})
	return s, canon
}

// newSkinnedLoopSurface welds positions of m and averages normalized skin influences across vertices that weld to the same topological position.
func newSkinnedLoopSurface(m Mesh, joints [][4]uint16, weights []math3d.Vec4) loopSurface {
	s, canon := newLoopSurfaceWithCanon(m)
	nv := len(s.pos)
	weldCount := make([]int, nv)
	for _, c := range canon {
		weldCount[c]++
	}
	weldOff := make([]int, nv+1)
	for c := range nv {
		weldOff[c+1] = weldOff[c] + weldCount[c]
	}
	weldVerts := make([]int, len(canon))
	cursor := make([]int, nv)
	copy(cursor, weldOff[:nv])
	for i, c := range canon {
		weldVerts[cursor[c]] = i
		cursor[c]++
	}
	s.skin = make([]skinInfluence, nv)
	var acc skinAccum
	for c := range nv {
		acc.reset()
		verts := weldVerts[weldOff[c]:weldOff[c+1]]
		for _, idx := range verts {
			w := NormalizeSkinWeights(weights[idx])
			acc.add(skinInfluence{joints: joints[idx], weights: w}, 1.0)
		}
		s.skin[c] = acc.finish(joints[verts[0]][0])
	}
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

// loopEdgeInfo collects the triangles around one edge.
type loopEdgeInfo struct {
	e     loopEdge
	faces int
	// opp holds the vertex opposite the edge in its first two triangles.
	opp [2]uint32
}

// subdivide returns s after one round of Loop subdivision. Each triangle becomes four, in its place in the triangle order: one at each of its corners, then the middle one.
func (s loopSurface) subdivide() loopSurface {
	nTri := len(s.geo) / 3
	edgeIdx := make(map[loopEdge]uint32, nTri*3/2+1)
	edges := make([]loopEdgeInfo, 0, nTri*3/2+1)
	triEdges := make([]uint32, 0, len(s.geo))
	for t := range nTri {
		g := s.geo[t*3 : t*3+3]
		for k := range 3 {
			e := makeLoopEdge(g[k], g[(k+1)%3])
			i, ok := edgeIdx[e]
			if !ok {
				i = uint32(len(edges))
				edgeIdx[e] = i
				edges = append(edges, loopEdgeInfo{e: e})
			}
			info := &edges[i]
			if info.faces < 2 {
				info.opp[info.faces] = g[(k+2)%3]
			}
			info.faces++
			triEdges = append(triEdges, i)
		}
	}

	// Even (old) vertices: Loop's weights over interior neighbors, or the boundary rule over crease neighbors.
	nv := len(s.pos)
	sum := make([]math3d.Vec3, nv)
	valence := make([]int, nv)
	creases := make([]int, nv)
	creaseNb := make([][2]uint32, nv)
	for _, info := range edges {
		a, b := info.e.a, info.e.b
		if a == b {
			continue
		}
		if info.faces == 2 {
			sum[a] = sum[a].Add(s.pos[b])
			sum[b] = sum[b].Add(s.pos[a])
			valence[a]++
			valence[b]++
			continue
		}
		for _, v := range [2][2]uint32{{a, b}, {b, a}} {
			if creases[v[0]] < 2 {
				creaseNb[v[0]][creases[v[0]]] = v[1]
			}
			creases[v[0]]++
		}
	}
	next := loopSurface{pos: make([]math3d.Vec3, nv, nv+len(edges))}
	hasSkin := len(s.skin) > 0
	var nbOff []int
	var nbVerts []uint32
	if hasSkin {
		nbOff = make([]int, nv+1)
		for v := range nv {
			nbOff[v+1] = nbOff[v] + valence[v]
		}
		nbVerts = make([]uint32, nbOff[nv])
		cursor := make([]int, nv)
		copy(cursor, nbOff[:nv])
		for _, info := range edges {
			a, b := info.e.a, info.e.b
			if a == b || info.faces != 2 {
				continue
			}
			nbVerts[cursor[a]] = b
			cursor[a]++
			nbVerts[cursor[b]] = a
			cursor[b]++
		}
		next.skin = make([]skinInfluence, nv, nv+len(edges))
	}
	var acc skinAccum
	for v, p := range s.pos {
		switch {
		case creases[v] == 2:
			n0, n1 := s.pos[creaseNb[v][0]], s.pos[creaseNb[v][1]]
			if n0.Sub(p).Norm().Dot(n1.Sub(p).Norm()) > subdivideCornerCos {
				next.pos[v] = p
				if hasSkin {
					next.skin[v] = s.skin[v]
				}
				continue
			}
			next.pos[v] = p.Scale(0.75).Add(n0.Add(n1).Scale(0.125))
			if hasSkin {
				acc.reset()
				acc.add(s.skin[v], 0.75)
				acc.add(s.skin[creaseNb[v][0]], 0.125)
				acc.add(s.skin[creaseNb[v][1]], 0.125)
				next.skin[v] = acc.finish(s.skin[v].joints[0])
			}
		case creases[v] > 0 || valence[v] == 0:
			next.pos[v] = p
			if hasSkin {
				next.skin[v] = s.skin[v]
			}
		default:
			k := float64(valence[v])
			c := 0.375 + 0.25*math.Cos(2*math.Pi/k)
			beta64 := (0.625 - c*c) / k
			beta := float32(beta64)
			next.pos[v] = p.Scale(1 - float32(k)*beta).Add(sum[v].Scale(beta))
			if hasSkin {
				acc.reset()
				acc.add(s.skin[v], 1-k*beta64)
				for _, nb := range nbVerts[nbOff[v]:nbOff[v+1]] {
					acc.add(s.skin[nb], beta64)
				}
				next.skin[v] = acc.finish(s.skin[v].joints[0])
			}
		}
	}
	// Odd (new) vertices, one per edge.
	for _, info := range edges {
		a, b := s.pos[info.e.a], s.pos[info.e.b]
		if info.faces == 2 && info.e.a != info.e.b {
			o0, o1 := s.pos[info.opp[0]], s.pos[info.opp[1]]
			next.pos = append(next.pos, a.Add(b).Scale(0.375).Add(o0.Add(o1).Scale(0.125)))
			if hasSkin {
				acc.reset()
				acc.add(s.skin[info.e.a], 0.375)
				acc.add(s.skin[info.e.b], 0.375)
				acc.add(s.skin[info.opp[0]], 0.125)
				acc.add(s.skin[info.opp[1]], 0.125)
				next.skin = append(next.skin, acc.finish(s.skin[info.e.a].joints[0]))
			}
			continue
		}
		next.pos = append(next.pos, a.Add(b).Scale(0.5))
		if hasSkin {
			acc.reset()
			acc.add(s.skin[info.e.a], 0.5)
			acc.add(s.skin[info.e.b], 0.5)
			next.skin = append(next.skin, acc.finish(s.skin[info.e.a].joints[0]))
		}
	}

	next.geo = make([]uint32, 0, len(s.geo)*4)
	odd := func(t, k int) uint32 { return uint32(nv) + triEdges[t*3+k] }
	for t := range nTri {
		a, b, c := s.geo[t*3], s.geo[t*3+1], s.geo[t*3+2]
		ab, bc, ca := odd(t, 0), odd(t, 1), odd(t, 2)
		next.geo = append(next.geo, a, ab, ca, ab, b, bc, ca, bc, c, ab, bc, ca)
	}
	if s.attr != nil {
		next.subdivideAttrs(s)
	}
	return next
}

// subdivideAttrs fills next's attributes from s: each corner keeps its attribute, and each edge of a triangle gets the midpoint of its two corners' attributes, shared by the triangles whose corners on that edge share both attributes.
func (next *loopSurface) subdivideAttrs(s loopSurface) {
	// Clones, so appending midpoints never writes into the arrays of s, which may be the input mesh's.
	next.uv = append([]math3d.Vec2(nil), s.uv...)
	next.uv2 = append([]math3d.Vec2(nil), s.uv2...)
	next.color = append([]core.Color(nil), s.color...)
	next.linearColor = append([]math3d.Vec4(nil), s.linearColor...)
	n := uint32(max(len(s.uv), len(s.uv2), len(s.color), len(s.linearColor)))
	mid := make(map[[2]uint32]uint32, len(s.attr))
	midpoint := func(a, b uint32) uint32 {
		if a > b {
			a, b = b, a
		}
		if a == b {
			return a
		}
		if i, ok := mid[[2]uint32{a, b}]; ok {
			return i
		}
		i := n
		n++
		mid[[2]uint32{a, b}] = i
		if len(next.uv) > 0 {
			next.uv = append(next.uv, next.uv[a].Add(next.uv[b]).Scale(0.5))
		}
		if len(next.uv2) > 0 {
			next.uv2 = append(next.uv2, next.uv2[a].Add(next.uv2[b]).Scale(0.5))
		}
		if len(next.color) > 0 {
			next.color = append(next.color, midColor(next.color[a], next.color[b]))
		}
		if len(next.linearColor) > 0 {
			next.linearColor = append(next.linearColor, midLinearColor(next.linearColor[a], next.linearColor[b]))
		}
		return i
	}
	next.attr = make([]uint32, 0, len(s.attr)*4)
	for t := 0; t < len(s.attr); t += 3 {
		a, b, c := s.attr[t], s.attr[t+1], s.attr[t+2]
		ab, bc, ca := midpoint(a, b), midpoint(b, c), midpoint(c, a)
		next.attr = append(next.attr, a, ab, ca, ab, b, bc, ca, bc, c, ab, bc, ca)
	}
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

// mesh returns s as an indexed Mesh with smooth normals averaged over the welded surface.
func (s loopSurface) mesh() Mesh {
	out, _, _ := s.buildMesh()
	return out
}

// skinnedMesh returns s as an indexed SkinnedMesh with smooth normals and welded skin influences.
func (s loopSurface) skinnedMesh(jointCount int) SkinnedMesh {
	out, joints, weights := s.buildMesh()
	return SkinnedMesh{
		Positions:    out.Positions,
		Normals:      out.Normals,
		UVs:          out.UVs,
		UV2s:         out.UV2s,
		Colors:       out.Colors,
		LinearColors: out.LinearColors,
		Joints:       joints,
		Weights:      weights,
		Indices:      out.Indices,
		JointCount:   jointCount,
	}
}

func (s loopSurface) buildMesh() (Mesh, [][4]uint16, []math3d.Vec4) {
	normals := make([]math3d.Vec3, len(s.pos))
	for t := 0; t < len(s.geo); t += 3 {
		a, b, c := s.geo[t], s.geo[t+1], s.geo[t+2]
		n := s.pos[b].Sub(s.pos[a]).Cross(s.pos[c].Sub(s.pos[a]))
		normals[a] = normals[a].Add(n)
		normals[b] = normals[b].Add(n)
		normals[c] = normals[c].Add(n)
	}
	for i := range normals {
		normals[i] = normals[i].Norm()
	}
	hasSkin := len(s.skin) > 0
	var out Mesh
	var joints [][4]uint16
	var weights []math3d.Vec4
	out.Indices = make([]uint32, len(s.geo))
	if s.attr == nil {
		out.Positions = s.pos
		out.Normals = normals
		copy(out.Indices, s.geo)
		if hasSkin {
			joints = make([][4]uint16, len(s.pos))
			weights = make([]math3d.Vec4, len(s.pos))
			for i, sk := range s.skin {
				joints[i] = sk.joints
				weights[i] = sk.weights
			}
		}
		return out, joints, weights
	}
	verts := make(map[[2]uint32]uint32, len(s.pos))
	for i, g := range s.geo {
		key := [2]uint32{g, s.attr[i]}
		v, ok := verts[key]
		if !ok {
			v = uint32(len(out.Positions))
			verts[key] = v
			out.Positions = append(out.Positions, s.pos[g])
			out.Normals = append(out.Normals, normals[g])
			if len(s.uv) > 0 {
				out.UVs = append(out.UVs, s.uv[key[1]])
			}
			if len(s.uv2) > 0 {
				out.UV2s = append(out.UV2s, s.uv2[key[1]])
			}
			if len(s.color) > 0 {
				out.Colors = append(out.Colors, s.color[key[1]])
			}
			if len(s.linearColor) > 0 {
				out.LinearColors = append(out.LinearColors, s.linearColor[key[1]])
			}
			if hasSkin {
				joints = append(joints, s.skin[g].joints)
				weights = append(weights, s.skin[g].weights)
			}
		}
		out.Indices[i] = v
	}
	return out, joints, weights
}

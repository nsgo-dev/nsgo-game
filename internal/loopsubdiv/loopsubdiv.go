// Package loopsubdiv is the Loop subdivision surface shared by [github.com/nsgo-dev/nsgo-game/pkg/mesh3d.Mesh.Subdivide] and [github.com/nsgo-dev/nsgo-game/pkg/render3d.SubdivideSkinned], so the skinned variant smooths positions and attributes exactly as the unskinned one does.
package loopsubdiv

import (
	"math"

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

// Subdivide returns in smoothed by levels rounds of Loop subdivision. The caller validates in and levels and bounds the result size; mesh3d.Mesh.Subdivide documents the rules it follows.
func Subdivide(in Input, levels int) Output {
	var s loopSurface
	if len(in.Joints) > 0 {
		s = newSkinnedLoopSurface(in, in.Joints, in.Weights)
	} else {
		s = newLoopSurface(in)
	}
	for range levels {
		s = s.subdivide()
	}
	return s.buildMesh()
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

// eachTriangle calls fn with the vertex indices of every triangle of in.
func (in Input) eachTriangle(fn func(a, b, c uint32)) {
	if len(in.Indices) > 0 {
		for i := 0; i+2 < len(in.Indices); i += 3 {
			fn(in.Indices[i], in.Indices[i+1], in.Indices[i+2])
		}
		return
	}
	for i := 0; i+2 < len(in.Positions); i += 3 {
		fn(uint32(i), uint32(i+1), uint32(i+2))
	}
}

// subdivideWeldQuant is the weld grid of [Subdivide]: positions that round to the same multiple of 1/subdivideWeldQuant on every axis are one vertex of the surface.
const subdivideWeldQuant = 1e5

// subdivideCornerCos is the cosine of the angle below which the two boundary edges at a boundary vertex make a corner that Loop's boundary rule keeps in place: 135 degrees, so a boundary that turns by more than 45 degrees there keeps its corner.
const subdivideCornerCos = -0.70710678

// skinInfluence holds one vertex's canonicalized top-4 skinning influences: sorted by descending weight (ties by ascending joint index), normalized, with joint 0 in zero-weight slots.
type skinInfluence struct {
	joints  [4]uint16
	weights math3d.Vec4
}

// skinAccum accumulates joint weights in float64 across a vertex neighborhood without heap allocations.
type skinAccum struct {
	weights [MaxJoints]float64
	touched [MaxJoints]uint16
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
	// skin holds one canonicalized influence per welded vertex in pos; nil for unskinned meshes.
	skin []skinInfluence
}

// newLoopSurface welds the positions of the validated mesh m.
func newLoopSurface(m Input) loopSurface {
	s, _ := newLoopSurfaceWithCanon(m)
	return s
}

func newLoopSurfaceWithCanon(m Input) (loopSurface, []uint32) {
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
	s := loopSurface{uv: m.UVs, uv2: m.UV2s, color: m.Colors, linearColor: m.LinearColors, custom: m.Custom}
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
	hasAttr := len(m.UVs) > 0 || len(m.UV2s) > 0 || len(m.Colors) > 0 || len(m.LinearColors) > 0 || len(m.Custom) > 0
	m.eachTriangle(func(a, b, c uint32) {
		s.geo = append(s.geo, canon[a], canon[b], canon[c])
		if hasAttr {
			s.attr = append(s.attr, a, b, c)
		}
	})
	return s, canon
}

// newSkinnedLoopSurface welds positions of m and averages normalized skin influences across vertices that weld to the same topological position.
func newSkinnedLoopSurface(m Input, joints [][4]uint16, weights []math3d.Vec4) loopSurface {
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
			w := NormalizeWeights(weights[idx])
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
	if len(s.custom) > 0 {
		next.custom = make([]Attribute, len(s.custom))
		for i, a := range s.custom {
			next.custom[i] = Attribute{Components: a.Components, Data: append([]float32(nil), a.Data...)}
			n = max(n, uint32(len(a.Data)/a.Components))
		}
	}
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
		for ci := range next.custom {
			c := &next.custom[ci]
			k := c.Components
			for j := range k {
				c.Data = append(c.Data, float32(0.5*(float64(c.Data[int(a)*k+j])+float64(c.Data[int(b)*k+j]))))
			}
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

// buildMesh returns s as indexed geometry with smooth normals averaged over the welded surface and, for a skinned surface, its welded skin influences.
func (s loopSurface) buildMesh() Output {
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
	var out Output
	out.Indices = make([]uint32, len(s.geo))
	if len(s.custom) > 0 {
		out.Custom = make([]Attribute, len(s.custom))
		for i, a := range s.custom {
			out.Custom[i].Components = a.Components
		}
	}
	if s.attr == nil {
		out.Positions = s.pos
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
			for ci, a := range s.custom {
				k := int(key[1]) * a.Components
				out.Custom[ci].Data = append(out.Custom[ci].Data, a.Data[k:k+a.Components]...)
			}
			if hasSkin {
				out.Joints = append(out.Joints, s.skin[g].joints)
				out.Weights = append(out.Weights, s.skin[g].weights)
			}
		}
		out.Indices[i] = v
	}
	return out
}

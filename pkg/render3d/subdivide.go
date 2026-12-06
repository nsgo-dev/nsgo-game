package render3d

import (
	"errors"
	"fmt"
	"math"

	"github.com/nsgo-dev/game/pkg/math3d"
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
// UVs, UV2s and Colors are interpolated per triangle corner, linearly within each input triangle, so UV seams stay where they are. The result is indexed: its vertices are shared where both position and attributes are, and its normals are smooth across the welded surface, seams included. Tangents are regenerated when m has them. Triangle i of the result lies in triangle i / 4^levels of m, in m's triangle order, so per-triangle data such as material IDs carries over by that division. The output depends only on m and levels.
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

// triangleCount returns the number of triangles of m: len(Indices)/3, or len(Positions)/3 when m has no indices.
func triangleCount(m Mesh) int {
	if len(m.Indices) > 0 {
		return len(m.Indices) / 3
	}
	return len(m.Positions) / 3
}

// loopSurface is a triangle mesh during Loop subdivision: welded positions for the topology and, per triangle corner, an index into separate attribute arrays.
type loopSurface struct {
	pos []math3d.Vec3
	// geo holds three welded position indices per triangle.
	geo []uint32
	// attr holds three attribute indices per triangle, into uv, uv2 and color; it is nil when the mesh has no attributes.
	attr  []uint32
	uv    []math3d.Vec2
	uv2   []math3d.Vec2
	color []core.Color
}

// newLoopSurface welds the positions of the validated mesh m.
func newLoopSurface(m Mesh) loopSurface {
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
	s := loopSurface{uv: m.UVs, uv2: m.UV2s, color: m.Colors}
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
	hasAttr := len(m.UVs) > 0 || len(m.UV2s) > 0 || len(m.Colors) > 0
	m.eachTriangle(func(a, b, c uint32) {
		s.geo = append(s.geo, canon[a], canon[b], canon[c])
		if hasAttr {
			s.attr = append(s.attr, a, b, c)
		}
	})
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
	for v, p := range s.pos {
		switch {
		case creases[v] == 2:
			n0, n1 := s.pos[creaseNb[v][0]], s.pos[creaseNb[v][1]]
			if n0.Sub(p).Norm().Dot(n1.Sub(p).Norm()) > subdivideCornerCos {
				next.pos[v] = p
				continue
			}
			next.pos[v] = p.Scale(0.75).Add(n0.Add(n1).Scale(0.125))
		case creases[v] > 0 || valence[v] == 0:
			next.pos[v] = p
		default:
			k := float64(valence[v])
			c := 0.375 + 0.25*math.Cos(2*math.Pi/k)
			beta := float32((0.625 - c*c) / k)
			next.pos[v] = p.Scale(1 - float32(k)*beta).Add(sum[v].Scale(beta))
		}
	}
	// Odd (new) vertices, one per edge.
	for _, info := range edges {
		a, b := s.pos[info.e.a], s.pos[info.e.b]
		if info.faces == 2 && info.e.a != info.e.b {
			o0, o1 := s.pos[info.opp[0]], s.pos[info.opp[1]]
			next.pos = append(next.pos, a.Add(b).Scale(0.375).Add(o0.Add(o1).Scale(0.125)))
			continue
		}
		next.pos = append(next.pos, a.Add(b).Scale(0.5))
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
	n := uint32(max(len(s.uv), len(s.uv2), len(s.color)))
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

// mesh returns s as an indexed Mesh with smooth normals averaged over the welded surface.
func (s loopSurface) mesh() Mesh {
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
	var out Mesh
	out.Indices = make([]uint32, len(s.geo))
	if s.attr == nil {
		out.Positions = s.pos
		out.Normals = normals
		copy(out.Indices, s.geo)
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
		}
		out.Indices[i] = v
	}
	return out
}

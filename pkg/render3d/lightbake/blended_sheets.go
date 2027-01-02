package lightbake

import (
	"math"
	"math/bits"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
)

// maxSheetPlanes bounds the planes a sheet lies in, and with them the cost of growing it. A sheet this fine already covers far more than a pixel.
const maxSheetPlanes = 64

// blendedSheets numbers the triangles of the blended surfaces among tris by sheet, or returns nil without any. A sheet is a connected part of a mesh that is convex but for dents of a hundredth of an edge, so a ray that does not graze it meets its front at most once and its back at most once. That is what lets coverage give all its triangles the same choices, which spreads them over a pixel that sees several triangles of a pane, without tying together what a ray meets one after the other.
func blendedSheets(tris []bvhTriangle, materials []Material) []uint32 {
	var out []uint32
	for first := 0; first < len(tris); {
		mat, end := tris[first].matIdx, first+1
		for end < len(tris) && tris[end].matIdx == mat {
			end++
		}
		if m := &materials[mat]; m.AlphaMode == render3d.AlphaBlend && !m.isEffect() {
			if out == nil {
				out = make([]uint32, len(tris))
				for i := range out {
					out[i] = uint32(i)
				}
			}
			growSheets(tris[first:end], uint32(first), out[first:end])
		}
		first = end
	}
	return out
}

// growSheets sets sheets for the triangles of one mesh, the first of which is number base of the scene.
func growSheets(tris []bvhTriangle, base uint32, sheets []uint32) {
	bounds := math3d.AABBEmpty()
	for i := range tris {
		bounds = bounds.Union(tris[i].bounds)
	}
	// Corners that triangles share differ by rounding.
	size := bounds.Max.Sub(bounds.Min)
	grid := 1e5 / max(size.X, size.Y, size.Z, math.SmallestNonzeroFloat32)
	corner := func(p math3d.Vec3) uint64 {
		p = p.Sub(bounds.Min).Scale(grid)
		return splitMix64(uint64(p.X+0.5)<<42 | uint64(p.Y+0.5)<<21 | uint64(p.Z+0.5))
	}
	edges := newEdgeTable(3 * len(tris))
	corners := make([][3]uint64, len(tris))
	for i := range tris {
		t := &tris[i]
		c := [3]uint64{corner(t.v0), corner(t.v0.Add(t.e1)), corner(t.v0.Add(t.e2))}
		corners[i] = c
		for k := range 3 {
			edges.put(c[k], c[(k+1)%3], int32(i))
		}
	}
	taken := make([]bool, len(tris))
	var s convexSheet
	var queue []int32
	for i := range tris {
		if taken[i] {
			continue
		}
		s.start(tris[i].v0)
		s.add(&tris[i])
		taken[i] = true
		queue = append(queue[:0], int32(i))
		for len(queue) > 0 {
			at := queue[0]
			queue = queue[1:]
			sheets[at] = base + uint32(i)
			c := &corners[at]
			for k := range 3 {
				// A neighbor of the same winding runs along their edge the other way.
				if n := edges.get(c[(k+1)%3], c[k]); n >= 0 && !taken[n] && s.add(&tris[n]) {
					taken[n] = true
					queue = append(queue, n)
				}
			}
		}
	}
}

// edgeTable finds the triangle that runs along an edge from one corner to another. A Go map of as many edges takes longer than the rest of growSheets.
type edgeTable struct {
	edges []uint64
	tris  []int32
}

func newEdgeTable(n int) edgeTable {
	size := 1 << bits.Len(uint(2*n))
	return edgeTable{edges: make([]uint64, size), tris: make([]int32, size)}
}

// slot returns the place of the edge from corner a to b, and the edge as it is stored there, never 0. Two edges alike would only offer a sheet a wrong neighbor, which it takes if it fits.
func (e *edgeTable) slot(a, b uint64) (int, uint64) {
	edge := (a + bits.RotateLeft64(b, 32)) | 1
	at := int(edge>>1) & (len(e.edges) - 1)
	for e.edges[at] != 0 && e.edges[at] != edge {
		at = (at + 1) & (len(e.edges) - 1)
	}
	return at, edge
}

func (e *edgeTable) put(a, b uint64, tri int32) {
	at, edge := e.slot(a, b)
	e.edges[at], e.tris[at] = edge, tri
}

// get returns the triangle that put last gave the edge, or -1.
func (e *edgeTable) get(a, b uint64) int32 {
	at, _ := e.slot(a, b)
	if e.edges[at] == 0 {
		return -1
	}
	return e.tris[at]
}

// convexSheet is a convex surface that grows by triangles.
type convexSheet struct {
	// origin is what planes and corners are relative to, for their precision.
	origin  math3d.Vec3
	planes  []sheetPlane
	corners []math3d.Vec3
	// side is 1 when the corners lie behind the planes, -1 when they lie in front, and 0 as long as all are in one plane.
	side int
}

type sheetPlane struct {
	normal math3d.Vec3
	d      float32
}

func (s *convexSheet) start(origin math3d.Vec3) {
	*s = convexSheet{origin: origin, planes: s.planes[:0], corners: s.corners[:0]}
}

// add takes t into the sheet and reports true if the sheet stays convex.
func (s *convexSheet) add(t *bvhTriangle) bool {
	p0 := t.v0.Sub(s.origin)
	corners := [3]math3d.Vec3{p0, p0.Add(t.e1), p0.Add(t.e2)}
	normal := t.e1.Cross(t.e2).Norm()
	plane := sheetPlane{normal: normal, d: normal.Dot(p0)}
	// The two triangles of a quad on a curved surface can meet in a dent this shallow, which only rays that graze it meet twice.
	slack := 1e-2*max(maxAbs(t.e1), maxAbs(t.e2)) + 1e-6*(maxAbs(t.v0)+maxAbs(s.origin))
	side := s.side
	fits := func(p *sheetPlane, corner math3d.Vec3) bool {
		at := -1
		switch h := p.normal.Dot(corner) - p.d; {
		case h < -slack:
			at = 1
		case h <= slack:
			return true
		}
		if side == 0 {
			side = at
		}
		return side == at
	}
	known := false
	for i := range s.planes {
		p := &s.planes[i]
		if !fits(p, corners[0]) || !fits(p, corners[1]) || !fits(p, corners[2]) {
			return false
		}
		known = known || p.normal.Dot(normal) > 1-1e-6 && math.Abs(float64(p.d-plane.d)) <= float64(slack)
	}
	if !known {
		if len(s.planes) == maxSheetPlanes {
			return false
		}
		for _, c := range s.corners {
			if !fits(&plane, c) {
				return false
			}
		}
		s.planes = append(s.planes, plane)
	}
	s.corners = append(s.corners, corners[:]...)
	s.side = side
	return true
}

// coverageKey is the number of triangle t's sheet and of the side of it that ray meets, which cam_coverage_key works out the same way.
func (td *cameraTriData) coverageKey(t *bvhTriangle, ray *Ray) uint32 {
	key := uint32(t.origIdx)
	if t.origIdx < len(td.sheets) {
		key = td.sheets[t.origIdx]
	}
	key *= 2
	if t.e1.Cross(t.e2).Dot(ray.Dir) > 0 {
		key++
	}
	return key
}

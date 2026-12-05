package csg

import (
	"errors"
	"fmt"
	"math"
	"slices"
)

// ErrShellTooThick is returned by Solid.ConvexShell when the wall thickness leaves no inner solid to remove.
var ErrShellTooThick = fmt.Errorf("%w: shell thickness leaves no inner solid", ErrInvalidInput)

// errNotConvex is returned by Solid.ConvexShell for a solid with a vertex in front of one of its own face planes.
var errNotConvex = errors.New("csg: shell needs a convex solid")

// shellSmoothCos is the cosine of the largest angle between two inner faces whose shared vertices get an averaged normal, so the inner wall of a round primitive shades smooth while the edges of a box or a cap stay sharp.
var shellSmoothCos = math.Cos(45 * math.Pi / 180)

// ConvexShell returns s hollowed to a wall of the given thickness: s minus the inner solid bounded by every face plane of s moved inward by thickness along its normal. The wall is thickness thick measured along each face normal, including the sloped side of a frustum, and the inner solid keeps the tessellation of s. openTop and openBottom remove the cap whose face normal is +Y or -Y by moving that inner plane outward by thickness instead, so the cut passes through the cap without leaving a coplanar skin. The inner faces take the material of the first face of s. ConvexShell returns an error wrapping ErrInvalidInput when thickness is not finite and positive, s is empty or not convex, or an open cap has no face; ErrShellTooThick when the inner solid is empty.
func (s *Solid) ConvexShell(thickness float64, openTop, openBottom bool) (*Solid, error) {
	if !isFinite64(thickness) || thickness <= 0 {
		return nil, fmt.Errorf("%w: shell thickness %v must be finite and positive", ErrInvalidInput, thickness)
	}
	if s.IsEmpty() {
		return nil, fmt.Errorf("%w: shell of an empty solid", ErrInvalidInput)
	}
	planes := s.facePlanes()
	for _, pl := range planes {
		for _, p := range s.polys {
			for _, v := range p.verts {
				if pl.normal.dot(v.pos)-pl.w > planeEps {
					return nil, fmt.Errorf("%w: %w", ErrInvalidInput, errNotConvex)
				}
			}
		}
	}
	foundTop, foundBottom := false, false
	inner := make([]plane, len(planes))
	for i, pl := range planes {
		w := pl.w - thickness
		switch {
		case openTop && pl.normal.y >= 1-1e-9:
			w = pl.w + thickness
			foundTop = true
		case openBottom && pl.normal.y <= -1+1e-9:
			w = pl.w + thickness
			foundBottom = true
		}
		inner[i] = plane{normal: pl.normal, w: w}
	}
	if openTop && !foundTop {
		return nil, fmt.Errorf("%w: shell open top needs a flat top cap", ErrInvalidInput)
	}
	if openBottom && !foundBottom {
		return nil, fmt.Errorf("%w: shell open bottom needs a flat bottom cap", ErrInvalidInput)
	}

	b := s.bounds64()
	margin := 2*thickness + 1
	polys := boxPolys(b.min.sub(v3{margin, margin, margin}), b.max.add(v3{margin, margin, margin}))
	for _, pl := range inner {
		polys = clipConvex(polys, pl)
		if len(polys) == 0 {
			return nil, ErrShellTooThick
		}
	}
	if len(polys) < 4 {
		return nil, ErrShellTooThick
	}
	matID := s.polys[0].matID
	for _, p := range polys {
		p.matID = matID
	}
	smoothShellNormals(polys)
	hollow := &Solid{polys: polys}
	if hollow.Volume() <= s.Volume()*1e-9 {
		return nil, ErrShellTooThick
	}
	if openTop || openBottom {
		return s.Subtract(hollow)
	}
	// A closed inner solid lies at least thickness inside every face of s, so the shell is s's faces plus the inner faces turned inward, with no boolean to split faces and leave slivers.
	out := s.Clone()
	for _, p := range hollow.polys {
		p.flip()
		out.polys = append(out.polys, p)
	}
	return out, nil
}

// facePlanes returns the distinct supporting planes of s's faces, in face order.
func (s *Solid) facePlanes() []plane {
	var out []plane
	for _, p := range s.polys {
		dup := false
		for _, q := range out {
			if p.plane.normal.dot(q.normal) >= 1-1e-9 && math.Abs(p.plane.w-q.w) <= planeEps {
				dup = true
				break
			}
		}
		if !dup {
			out = append(out, p.plane)
		}
	}
	return out
}

// boxPolys returns the six outward-facing faces of the axis-aligned box from lo to hi.
func boxPolys(lo, hi v3) []*poly {
	c := [8]v3{
		{lo.x, lo.y, lo.z}, {hi.x, lo.y, lo.z}, {hi.x, hi.y, lo.z}, {lo.x, hi.y, lo.z},
		{lo.x, lo.y, hi.z}, {hi.x, lo.y, hi.z}, {hi.x, hi.y, hi.z}, {lo.x, hi.y, hi.z},
	}
	faces := [6][4]int{
		{1, 2, 6, 5}, // +X
		{0, 4, 7, 3}, // -X
		{3, 7, 6, 2}, // +Y
		{0, 1, 5, 4}, // -Y
		{4, 5, 6, 7}, // +Z
		{0, 3, 2, 1}, // -Z
	}
	out := make([]*poly, 0, 6)
	for _, f := range faces {
		n, _ := c[f[1]].sub(c[f[0]]).cross(c[f[2]].sub(c[f[0]])).norm()
		verts := make([]vertex, 4)
		for i, idx := range f {
			verts[i] = vertex{pos: c[idx], nrm: n, uv: boxProjectUV(c[idx], n)}
		}
		if p, ok := newPoly(verts, 0); ok {
			out = append(out, p)
		}
	}
	return out
}

// clipConvex cuts the closed convex polyhedron polys by the half-space behind pl and closes the cut with a cap face on pl. It returns nil when nothing is left behind pl.
func clipConvex(polys []*poly, pl plane) []*poly {
	out := make([]*poly, 0, len(polys)+1)
	for _, p := range polys {
		cls, _, back := pl.splitPoly(p)
		switch cls {
		case clsBack:
			out = append(out, p)
		case clsSpanning:
			out = append(out, back)
		case clsCoplanar:
			// A face already on pl and facing the same way is rebuilt by the cap below.
			if p.plane.normal.dot(pl.normal) < 0 {
				out = append(out, p)
			}
		}
	}
	var pts []v3
	for _, p := range out {
		for _, v := range p.verts {
			if math.Abs(pl.normal.dot(v.pos)-pl.w) > planeEps {
				continue
			}
			if !slices.ContainsFunc(pts, func(q v3) bool { return q.sub(v.pos).lenSq() <= vertexMergeEps*vertexMergeEps }) {
				pts = append(pts, v.pos)
			}
		}
	}
	if len(pts) >= 3 {
		if c, ok := capPoly(pts, pl.normal); ok {
			out = append(out, c)
		}
	}
	if len(out) < 4 {
		return nil
	}
	return out
}

// capPoly returns the convex polygon through pts, which lie on one plane with outward normal n, wound counterclockwise around n.
func capPoly(pts []v3, n v3) (*poly, bool) {
	var center v3
	for _, p := range pts {
		center = center.add(p)
	}
	center = center.scale(1 / float64(len(pts)))
	ref := v3{1, 0, 0}
	if math.Abs(n.x) > 0.9 {
		ref = v3{0, 1, 0}
	}
	u, _ := ref.cross(n).norm()
	v := n.cross(u)
	angle := func(p v3) float64 {
		d := p.sub(center)
		return math.Atan2(d.dot(v), d.dot(u))
	}
	slices.SortFunc(pts, func(a, b v3) int {
		aa, ab := angle(a), angle(b)
		switch {
		case aa < ab:
			return -1
		case aa > ab:
			return 1
		}
		return 0
	})
	verts := make([]vertex, len(pts))
	for i, p := range pts {
		verts[i] = vertex{pos: p, nrm: n, uv: boxProjectUV(p, n)}
	}
	return newPoly(verts, 0)
}

// smoothShellNormals sets each vertex normal of polys to the average of the face normals around that vertex within shellSmoothCos of its own face.
func smoothShellNormals(polys []*poly) {
	type key struct{ x, y, z int64 }
	q := func(p v3) key {
		const scale = 1e6
		return key{int64(math.Round(p.x * scale)), int64(math.Round(p.y * scale)), int64(math.Round(p.z * scale))}
	}
	around := make(map[key][]v3)
	for _, p := range polys {
		for _, v := range p.verts {
			k := q(v.pos)
			if !slices.Contains(around[k], p.plane.normal) {
				around[k] = append(around[k], p.plane.normal)
			}
		}
	}
	for _, p := range polys {
		for i := range p.verts {
			var sum v3
			for _, fn := range around[q(p.verts[i].pos)] {
				if fn.dot(p.plane.normal) >= shellSmoothCos {
					sum = sum.add(fn)
				}
			}
			if n, ok := sum.norm(); ok {
				p.verts[i].nrm = n
			} else {
				p.verts[i].nrm = p.plane.normal
			}
		}
	}
}

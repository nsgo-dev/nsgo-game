package csg

import (
	"fmt"
	"math"
	"slices"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
)

const (
	defaultRoundSegments = 24
	defaultSphereRings   = 12
	defaultCapsuleRings  = 6
	defaultTorusMinor    = 12
	defaultBevelSegments = 4
	maxBevelSegments     = 8
	maxShapeSegments     = 128
	maxShapeRings        = 64
)

func clampSegments(n, def int) int {
	if n <= 0 {
		return def
	}
	if n < 3 {
		return 3
	}
	if n > maxShapeSegments {
		return maxShapeSegments
	}
	return n
}

func clampRings(n, def int) int {
	if n <= 0 {
		return def
	}
	if n < 2 {
		return 2
	}
	if n > maxShapeRings {
		return maxShapeRings
	}
	return n
}

// Box returns an axis-aligned box centered at the origin with dimensions size.
func Box(size math3d.Vec3) (*Solid, error) {
	if !isFinite32(size.X) || !isFinite32(size.Y) || !isFinite32(size.Z) ||
		size.X <= 0 || size.Y <= 0 || size.Z <= 0 {
		return nil, fmt.Errorf("%w: box size %v must be finite and positive", ErrInvalidInput, size)
	}
	hx, hy, hz := float64(size.X)*0.5, float64(size.Y)*0.5, float64(size.Z)*0.5
	faces := [6]struct {
		n, u, v v3
		su, sv  float64
	}{
		{v3{1, 0, 0}, v3{0, 0, -1}, v3{0, -1, 0}, hz, hy},
		{v3{-1, 0, 0}, v3{0, 0, 1}, v3{0, -1, 0}, hz, hy},
		{v3{0, 1, 0}, v3{1, 0, 0}, v3{0, 0, 1}, hx, hz},
		{v3{0, -1, 0}, v3{1, 0, 0}, v3{0, 0, -1}, hx, hz},
		{v3{0, 0, 1}, v3{1, 0, 0}, v3{0, -1, 0}, hx, hy},
		{v3{0, 0, -1}, v3{-1, 0, 0}, v3{0, -1, 0}, hx, hy},
	}
	polys := make([]*poly, 0, 6)
	for _, f := range faces {
		center := v3{f.n.x * hx, f.n.y * hy, f.n.z * hz}
		corner := func(ku, kv float64) vertex {
			p := center.add(f.u.scale(ku * f.su)).add(f.v.scale(kv * f.sv))
			return vertex{pos: p, nrm: f.n, uv: v2{(ku + 1) * 0.5, (kv + 1) * 0.5}}
		}
		verts := []vertex{
			corner(-1, -1),
			corner(-1, 1),
			corner(1, 1),
			corner(1, -1),
		}
		if p, ok := newPoly(verts, 0); ok {
			polys = append(polys, p)
		}
	}
	return &Solid{polys: polys}, nil
}

// RoundedBox returns an axis-aligned box centered at the origin with dimensions size whose 12 edges and 8 corners are rounded with radius bevel. The result is one closed convex solid: 6 inset flat faces with the face normal, 12 quarter-cylinder edge strips of segments quads each and 8 octant corner patches of segments*segments triangles each, the curved parts with smooth normals, so it has 6 + 12*segments + 8*segments*segments polygons. Each polygon takes the UVs Box gives the face its normal points at most toward, so textures line up with Box's. Non-positive segments uses the default (4), and segments above 8 is clamped to 8 so a rounded box stays a valid boolean operand; segments 1 gives a flat 45-degree chamfer. A zero bevel returns exactly Box(size). Bevel must be finite, non-negative and less than half of every size component.
func RoundedBox(size math3d.Vec3, bevel float32, segments int) (*Solid, error) {
	if !isFinite32(bevel) || bevel < 0 {
		return nil, fmt.Errorf("%w: box bevel %v must be finite and non-negative", ErrInvalidInput, bevel)
	}
	if segments < 0 {
		return nil, fmt.Errorf("%w: box bevel segments %d must be non-negative", ErrInvalidInput, segments)
	}
	if bevel == 0 {
		return Box(size)
	}
	if !isFinite32(size.X) || !isFinite32(size.Y) || !isFinite32(size.Z) ||
		size.X <= 0 || size.Y <= 0 || size.Z <= 0 {
		return nil, fmt.Errorf("%w: box size %v must be finite and positive", ErrInvalidInput, size)
	}
	if 2*bevel >= size.X || 2*bevel >= size.Y || 2*bevel >= size.Z {
		return nil, fmt.Errorf("%w: box bevel %v must be less than half of every dimension of %v", ErrInvalidInput, bevel, size)
	}
	s := segments
	switch {
	case s == 0:
		s = defaultBevelSegments
	case s > maxBevelSegments:
		s = maxBevelSegments
	}
	r := float64(bevel)
	half := [3]float64{float64(size.X) * 0.5, float64(size.Y) * 0.5, float64(size.Z) * 0.5}
	inner := [3]float64{half[0] - r, half[1] - r, half[2] - r}

	// at returns the surface point and normal of the octant with signs sign at lattice index idx (idx[0]+idx[1]+idx[2] == s). Every vertex that a face, an edge strip and a corner patch share is computed here from the same arguments, so the pieces meet exactly.
	at := func(sign [3]float64, idx [3]int) (v3, v3) {
		d := v3{
			sign[0] * math.Sin(math.Pi*0.5*float64(idx[0])/float64(s)),
			sign[1] * math.Sin(math.Pi*0.5*float64(idx[1])/float64(s)),
			sign[2] * math.Sin(math.Pi*0.5*float64(idx[2])/float64(s)),
		}
		d, _ = d.norm()
		return v3{sign[0]*inner[0] + r*d.x, sign[1]*inner[1] + r*d.y, sign[2]*inner[2] + r*d.z}, d
	}
	polys := make([]*poly, 0, 6+12*s+8*s*s)
	// add appends the polygon through pts with vertex normals nrms, wound so its normal faces along hint, with the UVs of the Box face hint points at most toward.
	add := func(pts, nrms []v3, hint v3) {
		f := boxFaces[dominantBoxFace(hint)]
		su, sv := f.extent(half)
		verts := make([]vertex, len(pts))
		for i, p := range pts {
			verts[i] = vertex{pos: p, nrm: nrms[i], uv: v2{(p.dot(f.u)/su + 1) * 0.5, (p.dot(f.v)/sv + 1) * 0.5}}
		}
		p, ok := newPoly(verts, 0)
		if ok && p.plane.normal.dot(hint) < 0 {
			slices.Reverse(verts)
			p, ok = newPoly(verts, 0)
		}
		if ok {
			polys = append(polys, p)
		}
	}
	// perm places the values for an axis and the two axes after it (cyclically) into an XYZ triple.
	perm := func(axis int, a, b, c float64) [3]float64 {
		var out [3]float64
		out[axis], out[(axis+1)%3], out[(axis+2)%3] = a, b, c
		return out
	}
	lattice := func(axis, a, b, c int) [3]int {
		var out [3]int
		out[axis], out[(axis+1)%3], out[(axis+2)%3] = a, b, c
		return out
	}
	quadrants := [4][2]float64{{-1, -1}, {1, -1}, {1, 1}, {-1, 1}}
	// Faces: the corners of each inset face are the lattice points pointing straight along its normal.
	for _, f := range boxFaces {
		axis, sa := f.axis()
		pts, nrms := make([]v3, 0, 4), make([]v3, 0, 4)
		for _, q := range quadrants {
			p, d := at(perm(axis, sa, q[0], q[1]), lattice(axis, s, 0, 0))
			pts, nrms = append(pts, p), append(nrms, d)
		}
		add(pts, nrms, f.n)
	}
	// Edge strips: the edge along axis in quadrant q of the other two axes runs from the -axis corner to the +axis corner.
	for axis := range 3 {
		for _, q := range quadrants {
			lo, hi := perm(axis, -1, q[0], q[1]), perm(axis, 1, q[0], q[1])
			for t := range s {
				p0, d0 := at(lo, lattice(axis, 0, s-t, t))
				p1, d1 := at(hi, lattice(axis, 0, s-t, t))
				p2, d2 := at(hi, lattice(axis, 0, s-t-1, t+1))
				p3, d3 := at(lo, lattice(axis, 0, s-t-1, t+1))
				add([]v3{p0, p1, p2, p3}, []v3{d0, d1, d2, d3}, d0.add(d3))
			}
		}
	}
	// Corner patches: the lattice i+j+k == s of each octant, split into s*s triangles.
	for _, sx := range [2]float64{-1, 1} {
		for _, sy := range [2]float64{-1, 1} {
			for _, sz := range [2]float64{-1, 1} {
				sign := [3]float64{sx, sy, sz}
				tri := func(a, b, c [3]int) {
					pa, da := at(sign, a)
					pb, db := at(sign, b)
					pc, dc := at(sign, c)
					add([]v3{pa, pb, pc}, []v3{da, db, dc}, da.add(db).add(dc))
				}
				for i := range s {
					for j := range s - i {
						k := s - i - j
						tri([3]int{i, j, k}, [3]int{i + 1, j, k - 1}, [3]int{i, j + 1, k - 1})
						if k >= 2 {
							tri([3]int{i + 1, j, k - 1}, [3]int{i + 1, j + 1, k - 2}, [3]int{i, j + 1, k - 1})
						}
					}
				}
			}
		}
	}
	return &Solid{polys: polys}, nil
}

// boxFace is one face of Box: its outward normal n and the axes u and v its UVs run along.
type boxFace struct {
	n, u, v v3
}

// boxFaces lists Box's faces in the order it emits them: +X, -X, +Y, -Y, +Z, -Z.
var boxFaces = [6]boxFace{
	{v3{1, 0, 0}, v3{0, 0, -1}, v3{0, -1, 0}},
	{v3{-1, 0, 0}, v3{0, 0, 1}, v3{0, -1, 0}},
	{v3{0, 1, 0}, v3{1, 0, 0}, v3{0, 0, 1}},
	{v3{0, -1, 0}, v3{1, 0, 0}, v3{0, 0, -1}},
	{v3{0, 0, 1}, v3{1, 0, 0}, v3{0, -1, 0}},
	{v3{0, 0, -1}, v3{-1, 0, 0}, v3{0, -1, 0}},
}

// axis returns the index of the axis f faces along and the sign of its normal on that axis.
func (f boxFace) axis() (int, float64) {
	switch {
	case f.n.x != 0:
		return 0, f.n.x
	case f.n.y != 0:
		return 1, f.n.y
	default:
		return 2, f.n.z
	}
}

// extent returns the half extents along f's u and v axes of a box with half sizes half.
func (f boxFace) extent(half [3]float64) (float64, float64) {
	h := v3{half[0], half[1], half[2]}
	abs := func(a v3) v3 { return v3{math.Abs(a.x), math.Abs(a.y), math.Abs(a.z)} }
	return abs(f.u).dot(h), abs(f.v).dot(h)
}

// dominantBoxFace returns the index in boxFaces of the face n points at most toward, preferring X, then Y, then Z on ties.
func dominantBoxFace(n v3) int {
	ax, ay, az := math.Abs(n.x), math.Abs(n.y), math.Abs(n.z)
	switch {
	case ax >= ay && ax >= az:
		if n.x >= 0 {
			return 0
		}
		return 1
	case ay >= az:
		if n.y >= 0 {
			return 2
		}
		return 3
	default:
		if n.z >= 0 {
			return 4
		}
		return 5
	}
}

// Sphere returns a UV sphere centered at the origin with the given radius.
// Non-positive segments or rings use defaults (24 and 12).
func Sphere(radius float32, segments, rings int) (*Solid, error) {
	if !isFinite32(radius) || radius <= 0 {
		return nil, fmt.Errorf("%w: sphere radius %v must be finite and positive", ErrInvalidInput, radius)
	}
	seg := clampSegments(segments, defaultRoundSegments)
	rng := clampRings(rings, defaultSphereRings)
	r := float64(radius)
	polys := make([]*poly, 0, seg*rng)
	latLongPolys(&polys, seg, rng, func(row int) (y, rad, ny, nr, v float64) {
		phi := math.Pi * float64(row) / float64(rng)
		s, c := math.Sin(phi), math.Cos(phi)
		return r * c, r * s, c, s, float64(row) / float64(rng)
	})
	return &Solid{polys: polys}, nil
}

// Cylinder returns a vertical cylinder centered at the origin along Y with flat caps.
// Non-positive segments uses the default (24).
func Cylinder(radius, height float32, segments int) (*Solid, error) {
	return CylinderCone(radius, radius, height, segments)
}

// Cone returns a vertical cone centered at the origin along Y, apex at +height/2
// and base at -height/2. Non-positive segments uses the default (24).
func Cone(radius, height float32, segments int) (*Solid, error) {
	return CylinderCone(radius, 0, height, segments)
}

// CylinderCone returns a vertical tapered cylinder, frustum, or cone centered at
// the origin along Y, with bottomRadius at -height/2 and topRadius at +height/2.
// At least one radius must be positive; both must be finite and non-negative.
func CylinderCone(bottomRadius, topRadius, height float32, segments int) (*Solid, error) {
	if !isFinite32(bottomRadius) || !isFinite32(topRadius) || !isFinite32(height) ||
		bottomRadius < 0 || topRadius < 0 || height <= 0 || (bottomRadius == 0 && topRadius == 0) {
		return nil, fmt.Errorf("%w: cylinder/cone radii (%v, %v) and height %v invalid", ErrInvalidInput, bottomRadius, topRadius, height)
	}
	seg := clampSegments(segments, defaultRoundSegments)
	rb, rt, h := float64(bottomRadius), float64(topRadius), float64(height)
	halfH := h * 0.5

	// Side slope normal components.
	dr := rb - rt
	slopeLen := math.Hypot(h, dr)
	nr := h / slopeLen
	ny := dr / slopeLen

	polys := make([]*poly, 0, seg*3)
	ringDir := func(i int) (s, c float64) {
		if i == 0 || i == seg {
			return 0, 1
		}
		a := 2.0 * math.Pi * float64(i) / float64(seg)
		return math.Sin(a), math.Cos(a)
	}

	for i := range seg {
		s0, c0 := ringDir(i)
		s1, c1 := ringDir(i + 1)
		u0 := float64(i) / float64(seg)
		u1 := float64(i+1) / float64(seg)

		n0 := v3{nr * s0, ny, nr * c0}
		n1 := v3{nr * s1, ny, nr * c1}
		if rt > 0 && rb > 0 {
			// Emit two triangles so non-planar quads cannot exist.
			a := vertex{pos: v3{rt * s0, halfH, rt * c0}, nrm: n0, uv: v2{u0, 0}}
			d := vertex{pos: v3{rt * s1, halfH, rt * c1}, nrm: n1, uv: v2{u1, 0}}
			bl := vertex{pos: v3{rb * s0, -halfH, rb * c0}, nrm: n0, uv: v2{u0, 1}}
			cc := vertex{pos: v3{rb * s1, -halfH, rb * c1}, nrm: n1, uv: v2{u1, 1}}
			if p, ok := newPoly([]vertex{a, bl, d}, 0); ok {
				polys = append(polys, p)
			}
			if p, ok := newPoly([]vertex{d, bl, cc}, 0); ok {
				polys = append(polys, p)
			}
		} else if rt == 0 {
			// Apex at top.
			sMid, cMid := ringDir(i)
			if i < seg {
				aMid := 2.0 * math.Pi * (float64(i) + 0.5) / float64(seg)
				sMid, cMid = math.Sin(aMid), math.Cos(aMid)
			}
			apex := vertex{pos: v3{0, halfH, 0}, nrm: v3{nr * sMid, ny, nr * cMid}, uv: v2{(u0 + u1) * 0.5, 0}}
			bl := vertex{pos: v3{rb * s0, -halfH, rb * c0}, nrm: n0, uv: v2{u0, 1}}
			cc := vertex{pos: v3{rb * s1, -halfH, rb * c1}, nrm: n1, uv: v2{u1, 1}}
			if p, ok := newPoly([]vertex{apex, bl, cc}, 0); ok {
				polys = append(polys, p)
			}
		} else {
			// Inverted cone: apex at bottom.
			aMid := 2.0 * math.Pi * (float64(i) + 0.5) / float64(seg)
			sMid, cMid := math.Sin(aMid), math.Cos(aMid)
			apex := vertex{pos: v3{0, -halfH, 0}, nrm: v3{nr * sMid, ny, nr * cMid}, uv: v2{(u0 + u1) * 0.5, 1}}
			a := vertex{pos: v3{rt * s0, halfH, rt * c0}, nrm: n0, uv: v2{u0, 0}}
			d := vertex{pos: v3{rt * s1, halfH, rt * c1}, nrm: n1, uv: v2{u1, 0}}
			if p, ok := newPoly([]vertex{a, apex, d}, 0); ok {
				polys = append(polys, p)
			}
		}
	}

	// Flat caps (as convex N-gons or triangle fans around center).
	if rt > 0 {
		n := v3{0, 1, 0}
		center := vertex{pos: v3{0, halfH, 0}, nrm: n, uv: v2{0.5, 0.5}}
		for i := range seg {
			s0, c0 := ringDir(i)
			s1, c1 := ringDir(i + 1)
			v0 := vertex{pos: v3{rt * s0, halfH, rt * c0}, nrm: n, uv: v2{0.5 + s0*0.5, 0.5 + c0*0.5}}
			v1 := vertex{pos: v3{rt * s1, halfH, rt * c1}, nrm: n, uv: v2{0.5 + s1*0.5, 0.5 + c1*0.5}}
			if p, ok := newPoly([]vertex{center, v0, v1}, 0); ok {
				polys = append(polys, p)
			}
		}
	}
	if rb > 0 {
		n := v3{0, -1, 0}
		center := vertex{pos: v3{0, -halfH, 0}, nrm: n, uv: v2{0.5, 0.5}}
		for i := range seg {
			s0, c0 := ringDir(i)
			s1, c1 := ringDir(i + 1)
			v0 := vertex{pos: v3{rb * s0, -halfH, rb * c0}, nrm: n, uv: v2{0.5 + s0*0.5, 0.5 - c0*0.5}}
			v1 := vertex{pos: v3{rb * s1, -halfH, rb * c1}, nrm: n, uv: v2{0.5 + s1*0.5, 0.5 - c1*0.5}}
			if p, ok := newPoly([]vertex{center, v1, v0}, 0); ok {
				polys = append(polys, p)
			}
		}
	}
	return &Solid{polys: polys}, nil
}

// Capsule returns a vertical capsule centered at the origin along Y with the
// given radius and total height. When height <= 2*radius, it degenerates cleanly
// to a sphere of the given radius.
func Capsule(radius, height float32, segments, rings int) (*Solid, error) {
	if !isFinite32(radius) || !isFinite32(height) || radius <= 0 || height <= 0 {
		return nil, fmt.Errorf("%w: capsule radius %v and height %v must be finite and positive", ErrInvalidInput, radius, height)
	}
	seg := clampSegments(segments, defaultRoundSegments)
	hemi := clampRings(rings, defaultCapsuleRings)
	r := float64(radius)
	h := float64(height)
	if h <= 2*r+1e-6 {
		return Sphere(radius, seg, hemi*2)
	}
	halfCyl := (h - 2*r) * 0.5
	arc := math.Pi * 0.5 * r
	total := 2*arc + 2*halfCyl
	rows := 2*hemi + 1
	polys := make([]*poly, 0, seg*rows*2)
	latLongPolys(&polys, seg, rows, func(row int) (y, rad, ny, nr, v float64) {
		if row <= hemi {
			phi := math.Pi * 0.5 * float64(row) / float64(hemi)
			s, c := math.Sin(phi), math.Cos(phi)
			return halfCyl + r*c, r * s, c, s, arc * float64(row) / float64(hemi) / total
		}
		k := row - hemi - 1
		phi := math.Pi*0.5 + math.Pi*0.5*float64(k)/float64(hemi)
		s, c := math.Sin(phi), math.Cos(phi)
		return -halfCyl + r*c, r * s, c, s, (arc + 2*halfCyl + arc*float64(k)/float64(hemi)) / total
	})
	return &Solid{polys: polys}, nil
}

// Torus returns a torus centered at the origin lying in the XZ plane around the
// Y axis, with majorRadius (distance from center to tube center) and
// minorRadius (tube radius). Requires 0 < minorRadius < majorRadius.
func Torus(majorRadius, minorRadius float32, majorSegments, minorSegments int) (*Solid, error) {
	if !isFinite32(majorRadius) || !isFinite32(minorRadius) ||
		majorRadius <= 0 || minorRadius <= 0 || minorRadius >= majorRadius {
		return nil, fmt.Errorf("%w: torus majorRadius %v and minorRadius %v must satisfy 0 < minor < major", ErrInvalidInput, majorRadius, minorRadius)
	}
	majSeg := clampSegments(majorSegments, defaultRoundSegments)
	minSeg := clampSegments(minorSegments, defaultTorusMinor)
	R := float64(majorRadius)
	r := float64(minorRadius)

	point := func(i, j int) vertex {
		ii := i % majSeg
		jj := j % minSeg
		u := 2.0 * math.Pi * float64(ii) / float64(majSeg)
		v := 2.0 * math.Pi * float64(jj) / float64(minSeg)
		su, cu := math.Sin(u), math.Cos(u)
		sv, cv := math.Sin(v), math.Cos(v)
		ringR := R + r*cv
		pos := v3{ringR * su, r * sv, ringR * cu}
		nrm := v3{cv * su, sv, cv * cu}
		return vertex{
			pos: pos,
			nrm: nrm,
			uv:  v2{float64(i) / float64(majSeg), float64(j) / float64(minSeg)},
		}
	}

	polys := make([]*poly, 0, majSeg*minSeg*2)
	for i := range majSeg {
		for j := range minSeg {
			v00 := point(i, j)
			v10 := point(i+1, j)
			v11 := point(i+1, j+1)
			v01 := point(i, j+1)
			if p, ok := newPoly([]vertex{v00, v10, v11}, 0); ok {
				polys = append(polys, p)
			}
			if p, ok := newPoly([]vertex{v00, v11, v01}, 0); ok {
				polys = append(polys, p)
			}
		}
	}
	return &Solid{polys: polys}, nil
}

// latLongPolys appends triangulated rings of a surface of revolution about Y.
func latLongPolys(polys *[]*poly, seg, rows int, rowFn func(r int) (y, rad, ny, nr, v float64)) {
	type ringRow struct {
		rad   float64
		verts []vertex
	}
	ringDir := func(i int) (s, c float64) {
		if i == 0 || i == seg {
			return 0, 1
		}
		a := 2.0 * math.Pi * float64(i) / float64(seg)
		return math.Sin(a), math.Cos(a)
	}
	data := make([]ringRow, rows+1)
	for r := 0; r <= rows; r++ {
		y, rad, ny, nr, v := rowFn(r)
		if rad < 1e-7 {
			rad, nr = 0, 0
		}
		vs := make([]vertex, seg+1)
		for i := 0; i <= seg; i++ {
			s, c := ringDir(i)
			nrm := v3{nr * s, ny, nr * c}
			if nn, ok := nrm.norm(); ok {
				nrm = nn
			} else {
				nrm = v3{0, 1, 0}
			}
			vs[i] = vertex{
				pos: v3{rad * s, y, rad * c},
				nrm: nrm,
				uv:  v2{float64(i) / float64(seg), v},
			}
		}
		data[r] = ringRow{rad: rad, verts: vs}
	}
	for r := range rows {
		upper := data[r]
		lower := data[r+1]
		for i := range seg {
			a := upper.verts[i]
			d := upper.verts[i+1]
			bl := lower.verts[i]
			c := lower.verts[i+1]
			if upper.rad != 0 {
				if p, ok := newPoly([]vertex{a, bl, d}, 0); ok {
					*polys = append(*polys, p)
				}
			}
			if lower.rad != 0 {
				if p, ok := newPoly([]vertex{d, bl, c}, 0); ok {
					*polys = append(*polys, p)
				}
			}
		}
	}
}

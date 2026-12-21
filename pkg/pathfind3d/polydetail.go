package pathfind3d

import (
	"math"
	"slices"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/random"
)

// PolyDetail holds an optional Detour-style per-polygon detail height triangulation
// attached to a coarse convex NavPoly.
//
// Triangle vertex indices follow Recast/Detour convention relative to the owning NavPoly:
// indices in [0, len(poly.Vertices)) reference poly.Vertices[idx], and indices >= len(poly.Vertices)
// reference Vertices[idx - len(poly.Vertices)].
type PolyDetail struct {
	// Vertices stores extra 3D surface vertices sampled along polygon edges or interior
	// where the ground deviates from a single supporting plane (e.g. stairs, curved ramps, terrain).
	Vertices []math3d.Vec3 `yaml:"vertices,omitempty"`
	// Triangles holds vertex index triples partitioning the polygon's XZ footprint.
	Triangles [][3]int `yaml:"triangles,omitempty"`
}

// Clone returns a deep copy of d, or nil when d is nil.
func (d *PolyDetail) Clone() *PolyDetail {
	if d == nil {
		return nil
	}
	out := &PolyDetail{}
	if len(d.Vertices) > 0 {
		out.Vertices = make([]math3d.Vec3, len(d.Vertices))
		copy(out.Vertices, d.Vertices)
	}
	if len(d.Triangles) > 0 {
		out.Triangles = make([][3]int, len(d.Triangles))
		copy(out.Triangles, d.Triangles)
	}
	return out
}

// IsEmpty reports whether d has no detail triangles.
func (d *PolyDetail) IsEmpty() bool {
	return d == nil || len(d.Triangles) == 0
}

// sanitizePolyDetail validates, clones, and optionally remaps corner indices when the owning
// polygon's vertex slice was reversed to normalize CCW winding. Returns nil if no valid
// non-degenerate detail triangles remain.
func sanitizePolyDetail(polyVerts []math3d.Vec3, reversed bool, d *PolyDetail) *PolyDetail {
	if d == nil || len(d.Triangles) == 0 || len(polyVerts) < 3 {
		return nil
	}
	n := len(polyVerts)
	// Reject non-finite detail vertices by dropping any triangle that references them.
	validExtra := make([]bool, len(d.Vertices))
	for i, v := range d.Vertices {
		validExtra[i] = isFiniteVec3(v)
	}
	total := n + len(d.Vertices)

	remap := func(idx int) int {
		if reversed && idx >= 0 && idx < n {
			return n - 1 - idx
		}
		return idx
	}
	vertAt := func(idx int) (math3d.Vec3, bool) {
		if idx < 0 || idx >= total {
			return math3d.Vec3{}, false
		}
		if idx < n {
			return polyVerts[idx], true
		}
		ei := idx - n
		if !validExtra[ei] {
			return math3d.Vec3{}, false
		}
		return d.Vertices[ei], true
	}

	tris := make([][3]int, 0, len(d.Triangles))
	for _, t := range d.Triangles {
		i0, i1, i2 := remap(t[0]), remap(t[1]), remap(t[2])
		if i0 == i1 || i1 == i2 || i0 == i2 {
			continue
		}
		v0, ok0 := vertAt(i0)
		v1, ok1 := vertAt(i1)
		v2, ok2 := vertAt(i2)
		if !ok0 || !ok1 || !ok2 {
			continue
		}
		area2 := orientXZ64(v0, v1, v2)
		if math.Abs(area2) <= 1e-12 {
			continue
		}
		// Normalize detail triangles to CCW viewed from +Y (orientXZ64 < 0).
		if area2 > 0 {
			i1, i2 = i2, i1
		}
		tris = append(tris, [3]int{i0, i1, i2})
	}
	if len(tris) == 0 {
		return nil
	}

	// Compact extra vertices to only those referenced by surviving triangles.
	extraRemap := make([]int, len(d.Vertices))
	for i := range extraRemap {
		extraRemap[i] = -1
	}
	var extra []math3d.Vec3
	for ti := range tris {
		for k := range 3 {
			idx := tris[ti][k]
			if idx < n {
				continue
			}
			ei := idx - n
			if extraRemap[ei] < 0 {
				extraRemap[ei] = n + len(extra)
				extra = append(extra, d.Vertices[ei])
			}
			tris[ti][k] = extraRemap[ei]
		}
	}
	return &PolyDetail{
		Vertices:  extra,
		Triangles: tris,
	}
}

func orientXZ64(a, b, c math3d.Vec3) float64 {
	return float64(float64(b.X-a.X)*float64(c.Z-a.Z)) - float64(float64(b.Z-a.Z)*float64(c.X-a.X))
}

func detailVertexAt(poly *NavPoly, idx int) (math3d.Vec3, bool) {
	n := len(poly.Vertices)
	if idx < 0 {
		return math3d.Vec3{}, false
	}
	if idx < n {
		v := poly.Vertices[idx]
		if !isFiniteVec3(v) {
			return math3d.Vec3{}, false
		}
		return v, true
	}
	if poly.Detail == nil {
		return math3d.Vec3{}, false
	}
	ei := idx - n
	if ei >= len(poly.Detail.Vertices) {
		return math3d.Vec3{}, false
	}
	v := poly.Detail.Vertices[ei]
	if !isFiniteVec3(v) {
		return math3d.Vec3{}, false
	}
	return v, true
}

func detailTriVerts(poly *NavPoly, tri [3]int) (a, b, c math3d.Vec3, ok bool) {
	var ok0, ok1, ok2 bool
	a, ok0 = detailVertexAt(poly, tri[0])
	b, ok1 = detailVertexAt(poly, tri[1])
	c, ok2 = detailVertexAt(poly, tri[2])
	return a, b, c, ok0 && ok1 && ok2
}

// detailHeightAtRaw evaluates the detail triangulation of poly at (x, z) using barycentric Y
// interpolation, falling back to the closest detail-triangle edge in XZ when (x, z) lies on or
// slightly outside a triangle boundary.
//
// It returns (y, edgeDistSq, ok) where edgeDistSq == 0 when (x, z) hit a detail triangle directly
// and edgeDistSq > 0 when the closest-edge fallback was used.
func detailHeightAtRaw(poly *NavPoly, x, z float32) (y float32, edgeDistSq float64, ok bool) {
	if poly == nil || poly.Detail == nil || len(poly.Detail.Triangles) == 0 {
		return 0, 0, false
	}
	if !isFinite32(x) || !isFinite32(z) {
		return 0, 0, false
	}

	const baryEps = 1e-5
	px, pz := float64(x), float64(z)
	p := math3d.Vec3{X: x, Z: z}

	// Pass 1: exact XZ barycentric lookup across detail triangles.
	for _, tri := range poly.Detail.Triangles {
		a, b, c, valid := detailTriVerts(poly, tri)
		if !valid {
			continue
		}
		area2 := orientXZ64(a, b, c)
		if math.Abs(area2) <= 1e-12 {
			continue
		}
		inv := 1.0 / area2
		w0 := orientXZ64(p, b, c) * inv
		w1 := orientXZ64(a, p, c) * inv
		w2 := 1.0 - w0 - w1
		if w0 >= -baryEps && w1 >= -baryEps && w2 >= -baryEps {
			// Clamp minor boundary epsilon so height never overshoots triangle vertex Y bounds.
			if w0 < 0 {
				w0 = 0
			}
			if w1 < 0 {
				w1 = 0
			}
			if w2 < 0 {
				w2 = 0
			}
			sum := w0 + w1 + w2
			if sum > 0 {
				w0 /= sum
				w1 /= sum
				w2 /= sum
			}
			hy := float64(w0*float64(a.Y)) + float64(w1*float64(b.Y)) + float64(w2*float64(c.Y))
			hy32 := float32(hy)
			if isFinite32(hy32) {
				return hy32, 0, true
			}
		}
	}

	// Pass 2: Detour-style closest-edge XZ fallback so boundary points never fail due to rounding.
	bestDistSq := math.Inf(1)
	var bestY float64
	found := false
	for _, tri := range poly.Detail.Triangles {
		a, b, c, valid := detailTriVerts(poly, tri)
		if !valid || math.Abs(orientXZ64(a, b, c)) <= 1e-12 {
			continue
		}
		edges := [3][2]math3d.Vec3{{a, b}, {b, c}, {c, a}}
		for _, e := range edges {
			ax, az := float64(e[0].X), float64(e[0].Z)
			bx, bz := float64(e[1].X), float64(e[1].Z)
			ex, ez := bx-ax, bz-az
			l2 := float64(ex*ex) + float64(ez*ez)
			var t float64
			if l2 > 1e-18 {
				t = (float64((px-ax)*ex) + float64((pz-az)*ez)) / l2
				t = min(max(t, 0), 1)
			}
			cx := ax + float64(ex*t)
			cz := az + float64(ez*t)
			dx, dz := px-cx, pz-cz
			d2 := float64(dx*dx) + float64(dz*dz)
			candY := float64(e[0].Y) + float64(t*float64(e[1].Y-e[0].Y))
			if d2 < bestDistSq && isFinite32(float32(candY)) {
				bestDistSq = d2
				bestY = candY
				found = true
			}
		}
	}
	if !found || !isFinite32(float32(bestY)) {
		return 0, 0, false
	}
	return float32(bestY), bestDistSq, true
}

// DetailHeightAt evaluates the exact 3D surface height of poly at (x, z), matching Detour's
// dtNavMesh::getPolyHeight: when poly carries a PolyDetail height mesh, it tests detail triangles
// in XZ with barycentric Y interpolation and falls back to the closest detail edge on boundaries;
// when poly has no detail mesh (or all detail triangles are invalid/degenerate), it evaluates
// poly's supporting plane for points inside poly.
//
// Returns (0, false) if poly is nil, (x, z) is non-finite, or (x, z) lies outside poly's XZ footprint.
func DetailHeightAt(poly *NavPoly, x, z float32) (float32, bool) {
	if poly == nil || !isFinite32(x) || !isFinite32(z) {
		return 0, false
	}
	if poly.Detail != nil && len(poly.Detail.Triangles) > 0 {
		if y, edgeDistSq, ok := detailHeightAtRaw(poly, x, z); ok {
			if edgeDistSq == 0 || edgeDistSq <= float64(sharedEdgeEps)*float64(sharedEdgeEps) || poly.ContainsXZ(x, z) {
				return y, true
			}
			return 0, false
		}
		// Fall through to the supporting plane when detail data has no valid triangles.
	}
	if !poly.ContainsXZ(x, z) {
		return 0, false
	}
	if math.Abs(float64(poly.Normal.Y)) < 1e-7 {
		return 0, false
	}
	y := poly.planeHeightAt(x, z)
	if !isFinite32(y) {
		return 0, false
	}
	return y, true
}

// DetailHeightAt evaluates the exact 3D surface height of p at (x, z) using its PolyDetail height
// mesh when present (or its supporting plane otherwise). Returns (0, false) when (x, z) lies outside p.
func (p *NavPoly) DetailHeightAt(x, z float32) (float32, bool) {
	return DetailHeightAt(p, x, z)
}

func (p *NavPoly) planeHeightAt(x, z float32) float32 {
	if p == nil || math.Abs(float64(p.Normal.Y)) < 1e-7 {
		return 0
	}
	return -(float32(p.Normal.X*x) + float32(p.Normal.Z*z) + p.PlaneD) / p.Normal.Y
}

// GetPolyHeight returns the exact 3D surface height of polygon index at (x, z), evaluating
// its attached PolyDetail height mesh when present (matching Detour's getPolyHeight).
// Returns (0, false) if nm is nil, poly is out of range, or (x, z) lies outside the polygon.
func (nm *NavMesh) GetPolyHeight(poly int, x, z float32) (float32, bool) {
	if nm == nil || poly < 0 || poly >= len(nm.Polys) {
		return 0, false
	}
	return DetailHeightAt(&nm.Polys[poly], x, z)
}

// GetPolyHeight returns the exact 3D surface height of ref at (x, z), evaluating its attached
// PolyDetail height mesh when present (matching Detour's getPolyHeight).
// Returns (0, false) if ref is stale/invalid or (x, z) lies outside the polygon.
func (tm *TiledNavMesh) GetPolyHeight(ref NavPolyRef, x, z float32) (float32, bool) {
	_, poly := tm.resolveRef(ref)
	if poly == nil {
		return 0, false
	}
	return DetailHeightAt(poly, x, z)
}

// closestPointOnTriangle3D returns the closest point to p on 3D triangle (a, b, c)
// (Christer Ericson, Real-Time Collision Detection, Section 5.1.5).
func closestPointOnTriangle3D(p, a, b, c math3d.Vec3) math3d.Vec3 {
	ab := b.Sub(a)
	ac := c.Sub(a)
	ap := p.Sub(a)
	d1 := ab.Dot(ap)
	d2 := ac.Dot(ap)
	if d1 <= 0 && d2 <= 0 {
		return a
	}

	bp := p.Sub(b)
	d3 := ab.Dot(bp)
	d4 := ac.Dot(bp)
	if d3 >= 0 && d4 <= d3 {
		return b
	}

	vc := d1*d4 - d3*d2
	if vc <= 0 && d1 >= 0 && d3 <= 0 {
		v := d1 / (d1 - d3)
		return a.Add(ab.Scale(v))
	}

	cp := p.Sub(c)
	d5 := ab.Dot(cp)
	d6 := ac.Dot(cp)
	if d6 >= 0 && d5 <= d6 {
		return c
	}

	vb := d5*d2 - d1*d6
	if vb <= 0 && d2 >= 0 && d6 <= 0 {
		w := d2 / (d2 - d6)
		return a.Add(ac.Scale(w))
	}

	va := d3*d6 - d5*d4
	if va <= 0 && (d4-d3) >= 0 && (d5-d6) >= 0 {
		w := (d4 - d3) / ((d4 - d3) + (d5 - d6))
		return b.Add(c.Sub(b).Scale(w))
	}

	denom := float32(1) / (va + vb + vc)
	v := vb * denom
	w := vc * denom
	return a.Add(ab.Scale(v)).Add(ac.Scale(w))
}

func closestPointOnDetailPoly(poly *NavPoly, p math3d.Vec3) math3d.Vec3 {
	bestDistSq := math.Inf(1)
	var bestPt math3d.Vec3
	found := false
	for _, tri := range poly.Detail.Triangles {
		a, b, c, ok := detailTriVerts(poly, tri)
		if !ok {
			continue
		}
		cp := closestPointOnTriangle3D(p, a, b, c)
		d2 := distSq3D(p, cp)
		if d2 < bestDistSq {
			bestDistSq = d2
			bestPt = cp
			found = true
		}
	}
	if !found {
		return closestPointOnPlanePoly(poly, p)
	}
	return bestPt
}

func closestPointOnDetailPolyInAABB(poly *NavPoly, p vec3d, minX, minY, minZ, maxX, maxY, maxZ float64) (math3d.Vec3, bool) {
	bestDistSq := math.Inf(1)
	var bestPt vec3d
	found := false
	var triVerts [3]math3d.Vec3
	var clipA, clipB [24]vec3d
	for _, tri := range poly.Detail.Triangles {
		a, b, c, ok := detailTriVerts(poly, tri)
		if !ok {
			continue
		}
		triVerts[0], triVerts[1], triVerts[2] = a, b, c
		clipped := clipPolyAABB3DAny(triVerts[:], minX, minY, minZ, maxX, maxY, maxZ, clipA[:0], clipB[:0])
		if len(clipped) == 0 {
			continue
		}
		n := b.Sub(a).Cross(c.Sub(a))
		if n.LenSq() < 1e-12 {
			continue
		}
		n = n.Norm()
		if n.Y < 0 {
			n = n.Neg()
		}
		triPoly := NavPoly{Normal: n, PlaneD: -n.Dot(a)}
		cp := closestPointOnConvex3Dd(clipped, &triPoly, p)
		d2 := distSq3Dd(p, cp)
		if d2 < bestDistSq {
			bestDistSq = d2
			bestPt = cp
			found = true
		}
	}
	if !found {
		return math3d.Vec3{}, false
	}
	return toVec3f(bestPt), true
}

func detailSurfaceArea3D(poly *NavPoly) float64 {
	var sum float64
	for _, tri := range poly.Detail.Triangles {
		a, b, c, ok := detailTriVerts(poly, tri)
		if !ok {
			continue
		}
		sum += triArea3Dd(toVec3d(a), toVec3d(b), toVec3d(c))
	}
	return sum
}

func sampleDetailPoly3Dd(poly *NavPoly, rng *random.Stream) vec3d {
	var total float64
	lastIdx := -1
	for i, tri := range poly.Detail.Triangles {
		a, b, c, ok := detailTriVerts(poly, tri)
		if !ok {
			continue
		}
		ar := triArea3Dd(toVec3d(a), toVec3d(b), toVec3d(c))
		if ar <= 0 {
			continue
		}
		total += ar
		lastIdx = i
	}
	if lastIdx < 0 || total <= 0 {
		if len(poly.Vertices) > 0 {
			return toVec3d(poly.Vertices[0])
		}
		return vec3d{}
	}
	r := float64(rng.Float64() * total)
	var acc float64
	chosen := lastIdx
	for i, tri := range poly.Detail.Triangles {
		a, b, c, ok := detailTriVerts(poly, tri)
		if !ok {
			continue
		}
		ar := triArea3Dd(toVec3d(a), toVec3d(b), toVec3d(c))
		if ar <= 0 {
			continue
		}
		acc += ar
		if r < acc {
			chosen = i
			break
		}
	}
	va, vb, vc, _ := detailTriVerts(poly, poly.Detail.Triangles[chosen])
	a, b, c := toVec3d(va), toVec3d(vb), toVec3d(vc)
	u := float64(rng.Float64())
	v := float64(rng.Float64())
	if u+v > 1 {
		u = 1 - u
		v = 1 - v
	}
	w := 1 - u - v
	return vec3d{
		x: float64(w*a.x) + float64(u*b.x) + float64(v*c.x),
		y: float64(w*a.y) + float64(u*b.y) + float64(v*c.y),
		z: float64(w*a.z) + float64(u*b.z) + float64(v*c.z),
	}
}

// appendDetailSegmentCrossings appends intermediate 3D waypoints strictly between a and b along
// poly's detail height triangulation wherever the segment crosses an internal detail-triangle edge
// that bends in 3D (e.g. stair steps, ridges, valleys). Coplanar crossings are omitted.
// a is assumed to already be at the tail of out; b is NOT appended by this function.
func appendDetailSegmentCrossings(out []math3d.Vec3, poly *NavPoly, a, b math3d.Vec3) []math3d.Vec3 {
	if poly == nil || poly.Detail == nil || len(poly.Detail.Triangles) <= 1 {
		return out
	}
	ax, az := float64(a.X), float64(a.Z)
	bx, bz := float64(b.X), float64(b.Z)
	dax, daz := bx-ax, bz-az
	if dax*dax+daz*daz <= 1e-10 {
		return out
	}

	var tBuf [64]float64
	ts := tBuf[:0]
	for _, tri := range poly.Detail.Triangles {
		v0, v1, v2, ok := detailTriVerts(poly, tri)
		if !ok {
			continue
		}
		edges := [3][2]math3d.Vec3{{v0, v1}, {v1, v2}, {v2, v0}}
		for _, e := range edges {
			e0x, e0z := float64(e[0].X), float64(e[0].Z)
			edx, edz := float64(e[1].X)-e0x, float64(e[1].Z)-e0z
			denom := float64(dax*edz) - float64(daz*edx)
			if math.Abs(denom) <= 1e-12 {
				continue
			}
			rx, rz := e0x-ax, e0z-az
			t := (float64(rx*edz) - float64(rz*edx)) / denom
			if t <= 1e-4 || t >= 1-1e-4 {
				continue
			}
			u := (float64(rx*daz) - float64(rz*dax)) / denom
			if u < -1e-4 || u > 1+1e-4 {
				continue
			}
			ts = append(ts, t)
		}
	}
	if len(ts) == 0 {
		return out
	}

	slices.Sort(ts)
	// Deduplicate close parameters.
	n := 0
	for _, t := range ts {
		if n == 0 || t-ts[n-1] > 1e-4 {
			ts[n] = t
			n++
		}
	}
	ts = ts[:n]

	// Build candidate polyline [a, crossings..., b] and prune collinear 3D interior points.
	var candBuf [66]math3d.Vec3
	cands := append(candBuf[:0], a)
	for _, t := range ts {
		px := float32(ax + float64(dax*t))
		pz := float32(az + float64(daz*t))
		py := poly.HeightAt(px, pz)
		pt := math3d.Vec3{X: px, Y: py, Z: pz}
		if !cands[len(cands)-1].ApproxEqual(pt, 1e-4) && !pt.ApproxEqual(b, 1e-4) {
			cands = append(cands, pt)
		}
	}
	if len(cands) <= 1 {
		return out
	}
	cands = append(cands, b)

	// Keep only interior points that deviate from the 3D segment between kept predecessor and successor.
	prev := cands[0]
	for i := 1; i < len(cands)-1; i++ {
		cur := cands[i]
		next := cands[i+1]
		ac := next.Sub(prev)
		acLen := float64(ac.Len())
		if acLen > 1e-9 {
			ab := cur.Sub(prev)
			// Perpendicular 3D distance from cur to line prev->next.
			perp := float64(ab.Cross(ac).Len()) / acLen
			if perp <= 1e-4 {
				continue
			}
		}
		if len(out) == 0 || !out[len(out)-1].ApproxEqual(cur, 1e-4) {
			out = append(out, cur)
			prev = cur
		}
	}
	return out
}

// findSharedPortalPolys links two convex 3D polygons along a shared edge (or collinear T-junction
// overlap). When neither polygon carries a PolyDetail height mesh, it delegates to the exact 3D
// planar edge matcher; when either polygon carries a PolyDetail mesh, it matches opposing collinear
// XZ edges whose detail heights agree at both overlap endpoints and midpoint within sharedEdgeEps
// so vertically separated levels stay strictly unlinked while non-planar detail polygons link
// cleanly across T-junctions and tile borders.
func findSharedPortalPolys(a, b *NavPoly) (left, right math3d.Vec3, ok bool) {
	return findSharedPortalPolysWithHeightTol(a, b, sharedEdgeEps)
}

func findSharedPortalPolysWithHeightTol(a, b *NavPoly, heightTol float32) (left, right math3d.Vec3, ok bool) {
	if a.Detail == nil && b.Detail == nil {
		return findSharedPortal(a.Vertices, b.Vertices)
	}
	if heightTol < sharedEdgeEps {
		heightTol = sharedEdgeEps
	}
	vertsA, vertsB := a.Vertices, b.Vertices
	na, nb := len(vertsA), len(vertsB)
	for ia := range na {
		a0 := vertsA[ia]
		a1 := vertsA[(ia+1)%na]
		dAx, dAz := float64(a1.X-a0.X), float64(a1.Z-a0.Z)
		lenA := math.Hypot(dAx, dAz)
		if lenA < float64(minPortalWidth) {
			continue
		}
		ux, uz := dAx/lenA, dAz/lenA

		for ib := range nb {
			b0 := vertsB[ib]
			b1 := vertsB[(ib+1)%nb]
			dBx, dBz := float64(b1.X-b0.X), float64(b1.Z-b0.Z)
			if dBx*dBx+dBz*dBz < float64(minPortalWidth)*float64(minPortalWidth) {
				continue
			}
			// Adjacent CCW polygons traverse their shared edge in opposite XZ directions.
			if dAx*dBx+dAz*dBz >= 0 {
				continue
			}

			// Verify both endpoints of B lie on the XZ line of A within sharedEdgeEps.
			v0x, v0z := float64(b0.X-a0.X), float64(b0.Z-a0.Z)
			t0 := v0x*ux + v0z*uz
			p0x, p0z := v0x-ux*t0, v0z-uz*t0
			if math.Hypot(p0x, p0z) > float64(sharedEdgeEps) {
				continue
			}
			v1x, v1z := float64(b1.X-a0.X), float64(b1.Z-a0.Z)
			t1 := v1x*ux + v1z*uz
			p1x, p1z := v1x-ux*t1, v1z-uz*t1
			if math.Hypot(p1x, p1z) > float64(sharedEdgeEps) {
				continue
			}

			lo := max(0.0, min(t0, t1))
			hi := min(lenA, max(t0, t1))
			if hi-lo <= float64(minPortalWidth) {
				continue
			}

			rx := float32(float64(a0.X) + ux*lo)
			rz := float32(float64(a0.Z) + uz*lo)
			lx := float32(float64(a0.X) + ux*hi)
			lz := float32(float64(a0.Z) + uz*hi)
			mx := 0.5 * (rx + lx)
			mz := 0.5 * (rz + lz)

			yAr, yBr := a.HeightAt(rx, rz), b.HeightAt(rx, rz)
			if math.Abs(float64(yAr-yBr)) > float64(heightTol) {
				continue
			}
			yAl, yBl := a.HeightAt(lx, lz), b.HeightAt(lx, lz)
			if math.Abs(float64(yAl-yBl)) > float64(heightTol) {
				continue
			}
			yAm, yBm := a.HeightAt(mx, mz), b.HeightAt(mx, mz)
			if math.Abs(float64(yAm-yBm)) > float64(heightTol) {
				continue
			}

			right = math3d.Vec3{X: rx, Y: 0.5 * (yAr + yBr), Z: rz}
			left = math3d.Vec3{X: lx, Y: 0.5 * (yAl + yBl), Z: lz}
			return left, right, true
		}
	}
	return math3d.Vec3{}, math3d.Vec3{}, false
}

// clipDetailToConvexXZ clips a parent polygon's detail height mesh against a convex CCW-from-+Y
// sub-polygon subXZ (used by both BakeNavTile tile-bounds clipping and TiledNavMesh dynamic
// obstacle carving). It returns exact 3D corner vertices for subXZ, the clipped PolyDetail
// (or nil when the clipped piece is planar), the best-fit supporting plane, and tight Y bounds.
func clipDetailToConvexXZ(
	parentVerts []math3d.Vec3,
	parentPlane plane3D,
	parentDetail *PolyDetail,
	subXZ []vec2XZ,
) (verts []math3d.Vec3, detail *PolyDetail, pl plane3D, minY, maxY float32) {
	nSub := len(subXZ)
	if nSub < 3 {
		return nil, nil, parentPlane, 0, 0
	}
	parentPoly := NavPoly{
		Vertices: parentVerts,
		Normal:   parentPlane.normal,
		PlaneD:   parentPlane.planeD,
		Detail:   parentDetail,
	}

	verts = make([]math3d.Vec3, nSub)
	minY, maxY = float32(math.Inf(1)), float32(math.Inf(-1))
	for i, p := range subXZ {
		fx, fz := float32(p.x), float32(p.z)
		y := parentPoly.HeightAt(fx, fz)
		verts[i] = math3d.Vec3{X: fx, Y: y, Z: fz}
		minY = min(minY, y)
		maxY = max(maxY, y)
	}

	normal := newellNormal(verts)
	if normal.LenSq() >= 1e-10 {
		normal = normal.Norm()
		if normal.Y < 0 {
			normal = normal.Neg()
		}
		if normal.Y >= 1e-5 {
			pl = plane3D{normal: normal, planeD: -normal.Dot(verts[0])}
		} else {
			pl = parentPlane
		}
	} else {
		pl = parentPlane
	}

	if parentDetail == nil || len(parentDetail.Triangles) == 0 {
		return verts, nil, pl, minY, maxY
	}

	var extra []math3d.Vec3
	var tris [][3]int

	findOrAddVert := func(v math3d.Vec3) int {
		const xzEps2 = float64(tiledVertEps3D) * float64(tiledVertEps3D)
		for i, sv := range verts {
			dx, dz := float64(sv.X-v.X), float64(sv.Z-v.Z)
			if dx*dx+dz*dz <= xzEps2 && math.Abs(float64(sv.Y-v.Y)) <= 1e-2 {
				return i
			}
		}
		for i, ev := range extra {
			dx, dz := float64(ev.X-v.X), float64(ev.Z-v.Z)
			if dx*dx+dz*dz <= xzEps2 && math.Abs(float64(ev.Y-v.Y)) <= 1e-2 {
				return nSub + i
			}
		}
		idx := nSub + len(extra)
		extra = append(extra, v)
		return idx
	}

	for _, tri := range parentDetail.Triangles {
		a, b, c, ok := detailTriVerts(&parentPoly, tri)
		if !ok {
			continue
		}
		// Compute exact 3D plane of this detail triangle.
		tn := b.Sub(a).Cross(c.Sub(a))
		if tn.LenSq() < 1e-12 {
			continue
		}
		tn = tn.Norm()
		if tn.Y < 0 {
			tn = tn.Neg()
		}
		if tn.Y < 1e-5 {
			continue
		}
		tPlane := plane3D{normal: tn, planeD: -tn.Dot(a)}

		clipped := cleanPolyXZ([]vec2XZ{
			{x: float64(a.X), z: float64(a.Z)},
			{x: float64(b.X), z: float64(b.Z)},
			{x: float64(c.X), z: float64(c.Z)},
		})
		if len(clipped) < 3 {
			continue
		}
		for i := range nSub {
			clipped, _ = splitConvexPolyXZ(clipped, subXZ[i], subXZ[(i+1)%nSub])
			if len(clipped) < 3 {
				break
			}
		}
		if len(clipped) < 3 {
			continue
		}

		var idxBuf [16]int
		idxs := idxBuf[:0]
		for _, q := range clipped {
			v := math3d.Vec3{X: float32(q.x), Y: tPlane.heightAt(q.x, q.z), Z: float32(q.z)}
			idxs = append(idxs, findOrAddVert(v))
		}
		for k := 1; k+1 < len(idxs); k++ {
			i0, i1, i2 := idxs[0], idxs[k], idxs[k+1]
			if i0 == i1 || i1 == i2 || i0 == i2 {
				continue
			}
			var p0, p1, p2 math3d.Vec3
			if i0 < nSub {
				p0 = verts[i0]
			} else {
				p0 = extra[i0-nSub]
			}
			if i1 < nSub {
				p1 = verts[i1]
			} else {
				p1 = extra[i1-nSub]
			}
			if i2 < nSub {
				p2 = verts[i2]
			} else {
				p2 = extra[i2-nSub]
			}
			area2 := orientXZ64(p0, p1, p2)
			if math.Abs(area2) <= 1e-12 {
				continue
			}
			if area2 > 0 {
				i1, i2 = i2, i1
			}
			tris = append(tris, [3]int{i0, i1, i2})
		}
	}

	if len(tris) == 0 {
		return verts, nil, pl, minY, maxY
	}

	// Compact extra vertices strictly to those referenced by surviving non-degenerate triangles.
	extraRemap := make([]int, len(extra))
	for i := range extraRemap {
		extraRemap[i] = -1
	}
	compactExtra := make([]math3d.Vec3, 0, len(extra))
	for ti := range tris {
		for k := range 3 {
			idx := tris[ti][k]
			if idx < nSub {
				continue
			}
			ei := idx - nSub
			if extraRemap[ei] < 0 {
				extraRemap[ei] = nSub + len(compactExtra)
				compactExtra = append(compactExtra, extra[ei])
			}
			tris[ti][k] = extraRemap[ei]
		}
	}
	extra = compactExtra

	// Recompute Y bounds and planarity strictly over outer verts + surviving detail verts.
	vertsMinY, vertsMaxY := float32(math.Inf(1)), float32(math.Inf(-1))
	nonPlanar := false
	for _, v := range verts {
		vertsMinY = min(vertsMinY, v.Y)
		vertsMaxY = max(vertsMaxY, v.Y)
		if !nonPlanar && math.Abs(float64(v.Y-pl.heightAt(float64(v.X), float64(v.Z)))) > 1e-4 {
			nonPlanar = true
		}
	}
	minY, maxY = vertsMinY, vertsMaxY
	for _, v := range extra {
		minY = min(minY, v.Y)
		maxY = max(maxY, v.Y)
		if !nonPlanar && math.Abs(float64(v.Y-pl.heightAt(float64(v.X), float64(v.Z)))) > 1e-4 {
			nonPlanar = true
		}
	}
	if !nonPlanar {
		return verts, nil, pl, vertsMinY, vertsMaxY
	}
	return verts, &PolyDetail{Vertices: extra, Triangles: tris}, pl, minY, maxY
}

// detailOverlapYRange returns the [minY, maxY] vertical range of bp over the convex XZ region inside.
func detailOverlapYRange(bp basePoly3D, inside []vec2XZ) (float32, float32) {
	if bp.detail == nil || len(bp.detail.Triangles) == 0 {
		inMinY, inMaxY := float32(math.Inf(1)), float32(math.Inf(-1))
		for _, iv := range inside {
			y := bp.plane.heightAt(iv.x, iv.z)
			inMinY = min(inMinY, y)
			inMaxY = max(inMaxY, y)
		}
		return inMinY, inMaxY
	}
	_, _, _, inMinY, inMaxY := clipDetailToConvexXZ(bp.verts, bp.plane, bp.detail, inside)
	return inMinY, inMaxY
}

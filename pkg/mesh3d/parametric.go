package mesh3d

import (
	"fmt"
	"math"

	"github.com/nsgo-dev/nsgo-game/pkg/math2d"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
)

// LatheOptions configures the angular sweep of [LatheMesh]. Zero values produce a full 2*pi revolution.
type LatheOptions struct {
	// PhiStart is the starting revolution angle around Y in radians (0 starts at +Z toward +X).
	PhiStart float32
	// PhiLength is the revolution sweep in radians. Zero defaults to 2*pi; values must lie in [0, 2*pi].
	PhiLength float32
}

// LatheMesh revolves an open or closed 2D profile polyline (X >= 0 is radial distance from the Y axis, Y is height)
// around the Y axis in segments angular steps. Rising profiles (+Y) face outward; descending profiles face inward,
// matching standard right-handed lathe winding.
func LatheMesh(points []math3d.Vec2, segments int, opts LatheOptions) (Mesh, error) {
	if len(points) < 2 {
		return Mesh{}, fmt.Errorf("%w: lathe requires at least 2 profile points", ErrInvalidMesh)
	}
	if err := checkMinInt(segments, 3, "lathe segments"); err != nil {
		return Mesh{}, err
	}
	phiStart, phiLen, full, err := checkSweep(opts.PhiStart, opts.PhiLength, twoPi, "lathe phiStart", "lathe phiLength")
	if err != nil {
		return Mesh{}, err
	}
	p1, ok1 := checkedMulU64(uint64(segments), uint64(len(points)-1))
	tris, ok2 := checkedMulU64(p1, 2)
	if err := checkTriangleBudgetU64(tris, ok1 && ok2, "lathe"); err != nil {
		return Mesh{}, err
	}

	type profPt struct {
		r, y float64
	}
	prof := make([]profPt, 0, len(points))
	hasPositiveR := false
	for i, p := range points {
		if !finite(p.X) || !finite(p.Y) {
			return Mesh{}, fmt.Errorf("%w: lathe point %d is not finite", ErrInvalidMesh, i)
		}
		if p.X < 0 {
			return Mesh{}, fmt.Errorf("%w: lathe point %d has negative radius %v", ErrInvalidMesh, i, p.X)
		}
		if p.X > 0 {
			hasPositiveR = true
		}
		pt := profPt{r: float64(p.X), y: float64(p.Y)}
		if len(prof) > 0 {
			prev := prof[len(prof)-1]
			if math.Hypot(pt.r-prev.r, pt.y-prev.y) <= 1e-12 {
				continue
			}
		}
		prof = append(prof, pt)
	}
	if len(prof) < 2 {
		return Mesh{}, fmt.Errorf("%w: lathe profile requires at least 2 distinct points", ErrInvalidMesh)
	}
	if !hasPositiveR {
		return Mesh{}, fmt.Errorf("%w: lathe profile requires at least one point with X > 0", ErrInvalidMesh)
	}

	nPts := len(prof)
	segNR := make([]float64, nPts-1)
	segNY := make([]float64, nPts-1)
	segValid := make([]bool, nPts-1)
	arc := make([]float64, nPts)
	hasAreaSeg := false
	for j := range nPts - 1 {
		dr := prof[j+1].r - prof[j].r
		dy := prof[j+1].y - prof[j].y
		l := math.Hypot(dr, dy)
		arc[j+1] = arc[j] + l
		if l > 1e-12 {
			// Outward 2D normal for rising profile (+Y) is (+dy, -dr) / l.
			segNR[j] = dy / l
			segNY[j] = -dr / l
			segValid[j] = true
			if prof[j].r > 0 || prof[j+1].r > 0 {
				hasAreaSeg = true
			}
		}
	}
	if !hasAreaSeg {
		return Mesh{}, fmt.Errorf("%w: lathe profile has zero surface area", ErrInvalidMesh)
	}

	// Smooth profile normals per profile vertex (average adjacent segment normals).
	vNR := make([]float64, nPts)
	vNY := make([]float64, nPts)
	for j := range nPts {
		var nr, ny float64
		count := 0
		if j > 0 && segValid[j-1] {
			nr += segNR[j-1]
			ny += segNY[j-1]
			count++
		}
		if j < nPts-1 && segValid[j] {
			nr += segNR[j]
			ny += segNY[j]
			count++
		}
		l := math.Hypot(nr, ny)
		if l > 1e-12 {
			vNR[j], vNY[j] = nr/l, ny/l
		} else if count > 0 {
			if j < nPts-1 && segValid[j] {
				vNR[j], vNY[j] = segNR[j], segNY[j]
			} else {
				vNR[j], vNY[j] = segNR[j-1], segNY[j-1]
			}
		} else {
			vNR[j], vNY[j] = 1, 0
		}
		// Axis points (r == 0) have purely axial normals unless both radial and vertical vanish.
		if prof[j].r == 0 {
			if vNY[j] > 1e-12 {
				vNR[j], vNY[j] = 0, 1
			} else if vNY[j] < -1e-12 {
				vNR[j], vNY[j] = 0, -1
			}
		}
	}

	totalArc := arc[nPts-1]
	b := newMeshBuilder((segments+1)*nPts, segments*(nPts-1)*6)
	s0, c0 := math.Sin(phiStart), math.Cos(phiStart)
	for i := 0; i <= segments; i++ {
		var s, c float64
		if i == 0 || (full && i == segments) {
			s, c = s0, c0
		} else {
			phi := phiStart + phiLen*float64(i)/float64(segments)
			s, c = math.Sin(phi), math.Cos(phi)
		}
		u := float32(float64(i) / float64(segments))
		for j := range nPts {
			r, y := prof[j].r, prof[j].y
			nrm, ok := unitVec3d(vec3d{x: vNR[j] * s, y: vNY[j], z: vNR[j] * c})
			if !ok {
				nrm = vec3d{y: 1}
			}
			v := float32(arc[j] / totalArc)
			b.vertex(
				math3d.Vec3{X: float32(r * s), Y: float32(y), Z: float32(r * c)},
				nrm.toCleanVec3(),
				math3d.Vec2{X: u, Y: v},
			)
		}
	}

	stride := uint32(nPts)
	for i := range segments {
		for j := range nPts - 1 {
			if !segValid[j] {
				continue
			}
			r0, r1 := prof[j].r, prof[j+1].r
			if r0 == 0 && r1 == 0 {
				continue
			}
			v00 := uint32(i)*stride + uint32(j)
			v10 := uint32(i+1)*stride + uint32(j)
			v11 := v10 + 1
			v01 := v00 + 1
			if r0 > 0 {
				b.tri(v00, v10, v11)
			}
			if r1 > 0 {
				b.tri(v00, v11, v01)
			}
		}
	}
	if len(b.m.Indices) == 0 {
		return Mesh{}, fmt.Errorf("%w: lathe profile produced no triangles", ErrInvalidMesh)
	}
	return b.m, nil
}

// ParametricMesh samples fn(u, v) over u, v in [0, 1] on a (slices+1) by (stacks+1) grid,
// computing smooth surface normals from partial derivatives (du x dv) so triangles are wound CCW
// along the normal direction. Returns an error wrapping [ErrInvalidMesh] if fn is nil, slices or stacks < 1,
// any sample is non-finite, or the entire sampled surface has zero area.
func ParametricMesh(fn func(u, v float32) math3d.Vec3, slices, stacks int) (Mesh, error) {
	if fn == nil {
		return Mesh{}, fmt.Errorf("%w: parametric surface function is nil", ErrInvalidMesh)
	}
	if err := checkMinInt(slices, 1, "parametric slices"); err != nil {
		return Mesh{}, err
	}
	if err := checkMinInt(stacks, 1, "parametric stacks"); err != nil {
		return Mesh{}, err
	}
	p1, ok1 := checkedMulU64(uint64(slices), uint64(stacks))
	tris, ok2 := checkedMulU64(p1, 2)
	if err := checkTriangleBudgetU64(tris, ok1 && ok2, "parametric"); err != nil {
		return Mesh{}, err
	}

	cols := slices + 1
	rows := stacks + 1
	positions := make([]math3d.Vec3, cols*rows)
	uvs := make([]math3d.Vec2, cols*rows)
	for j := range rows {
		vf := float32(float64(j) / float64(stacks))
		for i := range cols {
			uf := float32(float64(i) / float64(slices))
			p := fn(uf, vf)
			if !finite3(p) {
				return Mesh{}, fmt.Errorf("%w: parametric surface returned non-finite position at (%v, %v)", ErrInvalidMesh, uf, vf)
			}
			idx := j*cols + i
			positions[idx] = cleanMeshVec3(p)
			uvs[idx] = cleanMeshVec2(math3d.Vec2{X: uf, Y: vf})
		}
	}

	// Build triangle indices and accumulate fallback area-weighted face normals for degenerate/pole points.
	indices := make([]uint32, 0, slices*stacks*6)
	faceAcc := make([]vec3d, len(positions))
	nonDegenerate := false
	addTri := func(a, bb, c uint32) {
		pa, pb, pc := vec3ToD(positions[a]), vec3ToD(positions[bb]), vec3ToD(positions[c])
		cross := pb.sub(pa).cross(pc.sub(pa))
		l := cross.len()
		if l > 0 && !math.IsNaN(l) && !math.IsInf(l, 0) {
			nonDegenerate = true
			faceAcc[a] = faceAcc[a].add(cross)
			faceAcc[bb] = faceAcc[bb].add(cross)
			faceAcc[c] = faceAcc[c].add(cross)
		}
		indices = append(indices, a, bb, c)
	}
	for j := range stacks {
		for i := range slices {
			a := uint32(j*cols + i)
			bb := a + 1
			d := uint32((j+1)*cols + i)
			c := d + 1
			addTri(a, bb, c)
			addTri(a, c, d)
		}
	}
	if !nonDegenerate {
		return Mesh{}, fmt.Errorf("%w: parametric surface has zero area", ErrInvalidMesh)
	}

	// Compute analytic partial-derivative normals with O(h^2) finite differences strictly inside [0, 1].
	const h = float32(1e-3)
	evalPartial := func(u, v float32) (vec3d, bool) {
		var du, dv vec3d
		switch {
		case u >= h && u <= 1-h:
			p1, p0 := fn(u+h, v), fn(u-h, v)
			if !finite3(p1) || !finite3(p0) {
				return vec3d{}, false
			}
			du = vec3ToD(p1).sub(vec3ToD(p0))
		case u < h:
			p0, p1, p2 := fn(u, v), fn(u+h, v), fn(u+2*h, v)
			if !finite3(p0) || !finite3(p1) || !finite3(p2) {
				return vec3d{}, false
			}
			d0, d1, d2 := vec3ToD(p0), vec3ToD(p1), vec3ToD(p2)
			du = vec3d{
				x: -3*d0.x + 4*d1.x - d2.x,
				y: -3*d0.y + 4*d1.y - d2.y,
				z: -3*d0.z + 4*d1.z - d2.z,
			}
		default:
			p0, p1, p2 := fn(u, v), fn(u-h, v), fn(u-2*h, v)
			if !finite3(p0) || !finite3(p1) || !finite3(p2) {
				return vec3d{}, false
			}
			d0, d1, d2 := vec3ToD(p0), vec3ToD(p1), vec3ToD(p2)
			du = vec3d{
				x: 3*d0.x - 4*d1.x + d2.x,
				y: 3*d0.y - 4*d1.y + d2.y,
				z: 3*d0.z - 4*d1.z + d2.z,
			}
		}

		switch {
		case v >= h && v <= 1-h:
			p1, p0 := fn(u, v+h), fn(u, v-h)
			if !finite3(p1) || !finite3(p0) {
				return vec3d{}, false
			}
			dv = vec3ToD(p1).sub(vec3ToD(p0))
		case v < h:
			p0, p1, p2 := fn(u, v), fn(u, v+h), fn(u, v+2*h)
			if !finite3(p0) || !finite3(p1) || !finite3(p2) {
				return vec3d{}, false
			}
			d0, d1, d2 := vec3ToD(p0), vec3ToD(p1), vec3ToD(p2)
			dv = vec3d{
				x: -3*d0.x + 4*d1.x - d2.x,
				y: -3*d0.y + 4*d1.y - d2.y,
				z: -3*d0.z + 4*d1.z - d2.z,
			}
		default:
			p0, p1, p2 := fn(u, v), fn(u, v-h), fn(u, v-2*h)
			if !finite3(p0) || !finite3(p1) || !finite3(p2) {
				return vec3d{}, false
			}
			d0, d1, d2 := vec3ToD(p0), vec3ToD(p1), vec3ToD(p2)
			dv = vec3d{
				x: 3*d0.x - 4*d1.x + d2.x,
				y: 3*d0.y - 4*d1.y + d2.y,
				z: 3*d0.z - 4*d1.z + d2.z,
			}
		}
		// Normalize tangent vectors individually (invariant to surface scale) before crossing.
		duLen := du.len()
		dvLen := dv.len()
		if duLen <= 1e-30 || dvLen <= 1e-30 || math.IsNaN(duLen) || math.IsNaN(dvLen) || math.IsInf(duLen, 0) || math.IsInf(dvLen, 0) {
			return vec3d{}, false
		}
		invU, invV := 1.0/duLen, 1.0/dvLen
		duUnit := vec3d{x: du.x * invU, y: du.y * invU, z: du.z * invU}
		dvUnit := vec3d{x: dv.x * invV, y: dv.y * invV, z: dv.z * invV}
		return unitVec3d(duUnit.cross(dvUnit))
	}

	normals := make([]math3d.Vec3, len(positions))
	for j := range rows {
		vf := float32(float64(j) / float64(stacks))
		for i := range cols {
			uf := float32(float64(i) / float64(slices))
			idx := j*cols + i
			n, ok := evalPartial(uf, vf)
			if !ok {
				// Probe slightly inward at singularities/poles (e.g. sphere poles at v=0 or v=1).
				uProbe, vProbe := uf, vf
				if vProbe < h {
					vProbe = h
				} else if vProbe > 1-h {
					vProbe = 1 - h
				}
				if uProbe < h {
					uProbe = h
				} else if uProbe > 1-h {
					uProbe = 1 - h
				}
				n, ok = evalPartial(uProbe, vProbe)
			}
			if !ok {
				fl := faceAcc[idx].len()
				if fl > 1e-30 && !math.IsNaN(fl) && !math.IsInf(fl, 0) {
					inv := 1.0 / fl
					n = vec3d{x: faceAcc[idx].x * inv, y: faceAcc[idx].y * inv, z: faceAcc[idx].z * inv}
					ok = true
				}
			}
			if !ok {
				n = vec3d{y: 1}
			}
			normals[idx] = n.toCleanVec3()
		}
	}

	return Mesh{
		Positions: positions,
		Normals:   normals,
		UVs:       uvs,
		Indices:   indices,
	}, nil
}

// ShapeMesh triangulates a simple 2D outer contour with optional inner holes into a flat Mesh
// in the XY plane facing +Z with bounding-box UVs in [0, 1].
func ShapeMesh(outer []math3d.Vec2, holes [][]math3d.Vec2) (Mesh, error) {
	outer2 := make([]math2d.Vec2, len(outer))
	for i, p := range outer {
		outer2[i] = math2d.Vec2{X: p.X, Y: p.Y}
	}
	var holes2 [][]math2d.Vec2
	if len(holes) > 0 {
		holes2 = make([][]math2d.Vec2, len(holes))
		for h, ring := range holes {
			hr := make([]math2d.Vec2, len(ring))
			for i, p := range ring {
				hr[i] = math2d.Vec2{X: p.X, Y: p.Y}
			}
			holes2[h] = hr
		}
	}
	return triangulateShapeMesh(outer2, holes2)
}

// maxShape2DDivisions bounds per-curve sampling subdivisions in [Shape2DMesh] to prevent unbounded allocations before triangulation.
const maxShape2DDivisions = 4096

// Shape2DMesh samples shape's outer contour and holes at divisions subdivisions per curved segment
// and triangulates the result into a flat Mesh in the XY plane facing +Z with bounding-box UVs in [0, 1].
func Shape2DMesh(shape *math2d.Shape2D, divisions int) (Mesh, error) {
	if shape == nil {
		return Mesh{}, fmt.Errorf("%w: shape is nil", ErrInvalidMesh)
	}
	if divisions < 1 || divisions > maxShape2DDivisions {
		return Mesh{}, fmt.Errorf("%w: shape divisions %d must be in [1, %d]", ErrInvalidMesh, divisions, maxShape2DDivisions)
	}
	// Bound total sampled points across outer contour and holes before allocating in ExtractPoints.
	totalCurves := uint64(len(shape.Path().Curves()))
	for _, h := range shape.Holes {
		if h != nil {
			totalCurves += uint64(len(h.Curves()))
		}
	}
	if estPts, ok := checkedMulU64(totalCurves, uint64(divisions)); !ok || estPts > maxProceduralTriangles {
		return Mesh{}, fmt.Errorf("%w: shape sampled point count exceeds limit %d", ErrInvalidMesh, maxProceduralTriangles)
	}
	outer, holes := shape.ExtractPoints(divisions)
	return triangulateShapeMesh(outer, holes)
}

func triangulateShapeMesh(outer []math2d.Vec2, holes [][]math2d.Vec2) (Mesh, error) {
	verts, tris, err := math2d.TriangulatePolygon(outer, holes)
	if err != nil {
		return Mesh{}, fmt.Errorf("%w: %v", ErrInvalidMesh, err)
	}
	if err := checkTriangleBudgetU64(uint64(len(tris)), true, "shape"); err != nil {
		return Mesh{}, err
	}

	minX, maxX := float64(verts[0].X), float64(verts[0].X)
	minY, maxY := float64(verts[0].Y), float64(verts[0].Y)
	for _, v := range verts[1:] {
		minX, maxX = min(minX, float64(v.X)), max(maxX, float64(v.X))
		minY, maxY = min(minY, float64(v.Y)), max(maxY, float64(v.Y))
	}
	var invW, invH float64
	if w := maxX - minX; w > 1e-12 {
		invW = 1.0 / w
	}
	if h := maxY - minY; h > 1e-12 {
		invH = 1.0 / h
	}

	b := newMeshBuilder(len(verts), len(tris)*3)
	n := math3d.Vec3{Z: 1}
	for _, v := range verts {
		b.vertex(
			math3d.Vec3{X: v.X, Y: v.Y},
			n,
			math3d.Vec2{X: float32((float64(v.X) - minX) * invW), Y: float32((float64(v.Y) - minY) * invH)},
		)
	}
	for _, t := range tris {
		b.tri(uint32(t[0]), uint32(t[1]), uint32(t[2]))
	}
	return b.m, nil
}

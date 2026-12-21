package mesh3d

import (
	"fmt"
	"math"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
)

// maxPolyhedronDetail bounds edge subdivision per base face of Platonic solids (dodecahedron at detail 64 has 36*65*65 = 152,100 triangles).
const maxPolyhedronDetail = 64

// TetrahedronMesh returns a regular tetrahedron circumscribed by a sphere of the given radius.
// When detail == 0 the 4 triangular faces are flat-shaded; detail > 0 subdivides each edge into detail+1 segments
// and projects the vertices onto the sphere with smooth outward normals.
func TetrahedronMesh(radius float32, detail int) (Mesh, error) {
	verts := []vec3d{
		{1, 1, 1}, {-1, -1, 1}, {-1, 1, -1}, {1, -1, -1},
	}
	tris := [][3]int{
		{2, 1, 0}, {0, 3, 2}, {1, 3, 0}, {2, 3, 1},
	}
	return buildPolyhedron(verts, tris, radius, detail, "tetrahedron")
}

// OctahedronMesh returns a regular octahedron circumscribed by a sphere of the given radius.
// When detail == 0 the 8 triangular faces are flat-shaded; detail > 0 subdivides each edge into detail+1 segments
// and projects the vertices onto the sphere with smooth outward normals.
func OctahedronMesh(radius float32, detail int) (Mesh, error) {
	verts := []vec3d{
		{1, 0, 0}, {-1, 0, 0},
		{0, 1, 0}, {0, -1, 0},
		{0, 0, 1}, {0, 0, -1},
	}
	tris := [][3]int{
		{0, 2, 4}, {0, 4, 3}, {0, 3, 5}, {0, 5, 2},
		{1, 4, 2}, {1, 3, 4}, {1, 5, 3}, {1, 2, 5},
	}
	return buildPolyhedron(verts, tris, radius, detail, "octahedron")
}

// DodecahedronMesh returns a regular dodecahedron circumscribed by a sphere of the given radius.
// When detail == 0 the 12 pentagonal faces (36 triangles) are flat-shaded; detail > 0 subdivides each triangle edge
// into detail+1 segments and projects the vertices onto the sphere with smooth outward normals.
func DodecahedronMesh(radius float32, detail int) (Mesh, error) {
	t := (1 + math.Sqrt(5)) * 0.5
	r := 1 / t
	verts := []vec3d{
		{-1, -1, -1}, {-1, -1, 1}, {-1, 1, -1}, {-1, 1, 1},
		{1, -1, -1}, {1, -1, 1}, {1, 1, -1}, {1, 1, 1},
		{0, -r, -t}, {0, -r, t}, {0, r, -t}, {0, r, t},
		{-r, -t, 0}, {-r, t, 0}, {r, -t, 0}, {r, t, 0},
		{-t, 0, -r}, {t, 0, -r}, {-t, 0, r}, {t, 0, r},
	}
	pentagons := [12][5]int{
		{3, 11, 7, 15, 13},
		{7, 19, 17, 6, 15},
		{17, 4, 8, 10, 6},
		{8, 0, 16, 2, 10},
		{0, 12, 1, 18, 16},
		{6, 10, 2, 13, 15},
		{2, 16, 18, 3, 13},
		{18, 1, 9, 11, 3},
		{4, 14, 12, 0, 8},
		{11, 9, 5, 19, 7},
		{19, 5, 14, 4, 17},
		{1, 12, 14, 5, 9},
	}
	tris := make([][3]int, 0, 36)
	for _, p := range pentagons {
		tris = append(tris,
			[3]int{p[0], p[1], p[2]},
			[3]int{p[0], p[2], p[3]},
			[3]int{p[0], p[3], p[4]},
		)
	}
	return buildPolyhedron(verts, tris, radius, detail, "dodecahedron")
}

// IcosahedronMesh returns a regular icosahedron circumscribed by a sphere of the given radius.
// When detail == 0 the 20 triangular faces are flat-shaded; detail > 0 subdivides each edge into detail+1 segments
// and projects the vertices onto the sphere with smooth outward normals.
func IcosahedronMesh(radius float32, detail int) (Mesh, error) {
	t := (1 + math.Sqrt(5)) * 0.5
	verts := []vec3d{
		{-1, t, 0}, {1, t, 0}, {-1, -t, 0}, {1, -t, 0},
		{0, -1, t}, {0, 1, t}, {0, -1, -t}, {0, 1, -t},
		{t, 0, -1}, {t, 0, 1}, {-t, 0, -1}, {-t, 0, 1},
	}
	tris := [][3]int{
		{0, 11, 5}, {0, 5, 1}, {0, 1, 7}, {0, 7, 10}, {0, 10, 11},
		{1, 5, 9}, {5, 11, 4}, {11, 10, 2}, {10, 7, 6}, {7, 1, 8},
		{3, 9, 4}, {3, 4, 2}, {3, 2, 6}, {3, 6, 8}, {3, 8, 9},
		{4, 9, 5}, {2, 4, 11}, {6, 2, 10}, {8, 6, 7}, {9, 8, 1},
	}
	return buildPolyhedron(verts, tris, radius, detail, "icosahedron")
}

func buildPolyhedron(rawVerts []vec3d, baseTris [][3]int, radius float32, detail int, name string) (Mesh, error) {
	r, err := checkPositive32(radius, name+" radius")
	if err != nil {
		return Mesh{}, err
	}
	if detail < 0 || detail > maxPolyhedronDetail {
		return Mesh{}, fmt.Errorf("%w: %s detail %d must be in [0, %d]", ErrInvalidMesh, name, detail, maxPolyhedronDetail)
	}
	cols := detail + 1
	colsSq, ok1 := checkedMulU64(uint64(cols), uint64(cols))
	totalTris, ok2 := checkedMulU64(uint64(len(baseTris)), colsSq)
	if err := checkTriangleBudgetU64(totalTris, ok1 && ok2, name); err != nil {
		return Mesh{}, err
	}

	unitVerts := make([]vec3d, len(rawVerts))
	for i, v := range rawVerts {
		u, _ := unitVec3d(v)
		unitVerts[i] = u
	}

	b := newMeshBuilder(int(totalTris)*3, int(totalTris)*3)
	// Evaluate a subdivided vertex at symmetric barycentric integer weights (wa + wb + wc == cols).
	// Because addition is commutative in IEEE 754, shared edges receive bit-identical positions from both adjacent faces.
	sample := func(a, bb, c vec3d, wa, wb, wc int) vec3d {
		fa, fb, fc := float64(wa), float64(wb), float64(wc)
		raw := vec3d{
			x: (a.x*fa + bb.x*fb) + c.x*fc,
			y: (a.y*fa + bb.y*fb) + c.y*fc,
			z: (a.z*fa + bb.z*fb) + c.z*fc,
		}
		// Ensure exact symmetry on edge points (one weight zero).
		if wc == 0 {
			raw = vec3d{x: a.x*fa + bb.x*fb, y: a.y*fa + bb.y*fb, z: a.z*fa + bb.z*fb}
		} else if wb == 0 {
			raw = vec3d{x: a.x*fa + c.x*fc, y: a.y*fa + c.y*fc, z: a.z*fa + c.z*fc}
		} else if wa == 0 {
			raw = vec3d{x: bb.x*fb + c.x*fc, y: bb.y*fb + c.y*fc, z: bb.z*fb + c.z*fc}
		}
		u, _ := unitVec3d(raw)
		return u
	}

	emitTri := func(ua, ub, uc vec3d, flatNormal vec3d, flat bool) {
		pa := math3d.Vec3{X: float32(ua.x * r), Y: float32(ua.y * r), Z: float32(ua.z * r)}
		pb := math3d.Vec3{X: float32(ub.x * r), Y: float32(ub.y * r), Z: float32(ub.z * r)}
		pc := math3d.Vec3{X: float32(uc.x * r), Y: float32(uc.y * r), Z: float32(uc.z * r)}
		var na, nb, nc math3d.Vec3
		if flat {
			fn := flatNormal.toCleanVec3()
			na, nb, nc = fn, fn, fn
		} else {
			na, nb, nc = ua.toCleanVec3(), ub.toCleanVec3(), uc.toCleanVec3()
		}
		uva, uvb, uvc := sphericalTriangleUVs(ua, ub, uc)
		ia := b.vertex(pa, na, uva)
		ib := b.vertex(pb, nb, uvb)
		ic := b.vertex(pc, nc, uvc)
		b.tri(ia, ib, ic)
	}

	grid := make([][]vec3d, cols+1)
	for i := range cols + 1 {
		grid[i] = make([]vec3d, cols-i+1)
	}

	for _, t := range baseTris {
		a, bb, c := unitVerts[t[0]], unitVerts[t[1]], unitVerts[t[2]]
		// Verify outward winding against centroid (all Platonic faces have positive dot with centroid).
		fn, _ := unitVec3d(bb.sub(a).cross(c.sub(a)))
		centroid := a.add(bb).add(c)
		if fn.dot(centroid) < 0 {
			bb, c = c, bb
			fn = vec3d{x: -fn.x, y: -fn.y, z: -fn.z}
		}
		if detail == 0 {
			emitTri(a, bb, c, fn, true)
			continue
		}
		for i := 0; i <= cols; i++ {
			for j := 0; j <= cols-i; j++ {
				k := cols - i - j
				grid[i][j] = sample(a, bb, c, k, j, i)
			}
		}
		for i := range cols {
			rowLen := cols - i
			for j := range rowLen {
				// Upward triangle: (i, j), (i, j+1), (i+1, j) -> preserves (a, b, c) CCW winding.
				emitTri(grid[i][j], grid[i][j+1], grid[i+1][j], fn, false)
				if j+1 < rowLen {
					// Downward triangle: (i, j+1), (i+1, j+1), (i+1, j)
					emitTri(grid[i][j+1], grid[i+1][j+1], grid[i+1][j], fn, false)
				}
			}
		}
	}
	return b.m, nil
}

func sphericalUV(u vec3d) (float64, float64) {
	az := math.Atan2(u.x, u.z)
	if az < 0 {
		az += twoPi
	}
	tu := az / twoPi
	y := max(-1.0, min(1.0, u.y))
	tv := 0.5 - math.Asin(y)/math.Pi
	return tu, tv
}

func sphericalTriangleUVs(a, b, c vec3d) (math3d.Vec2, math3d.Vec2, math3d.Vec2) {
	u := [3]float64{}
	v := [3]float64{}
	vecs := [3]vec3d{a, b, c}
	const poleEps = 1 - 1e-6
	var isPole [3]bool
	for i, pt := range vecs {
		u[i], v[i] = sphericalUV(pt)
		isPole[i] = math.Abs(pt.y) > poleEps
	}

	// Unwrap seam-straddling non-pole vertices FIRST so pole U averages unwrapped coordinates.
	minU, maxU := math.Inf(1), math.Inf(-1)
	for i := range 3 {
		if !isPole[i] {
			minU = min(minU, u[i])
			maxU = max(maxU, u[i])
		}
	}
	if maxU-minU > 0.5 {
		for i := range 3 {
			if !isPole[i] && u[i] < 0.5 {
				u[i] += 1
			}
		}
	}

	// Set any pole vertex U to the average of the other two vertices' unwrapped U coordinates.
	for i := range 3 {
		if isPole[i] {
			u[i] = 0.5 * (u[(i+1)%3] + u[(i+2)%3])
		}
	}
	return math3d.Vec2{X: float32(u[0]), Y: float32(v[0])},
		math3d.Vec2{X: float32(u[1]), Y: float32(v[1])},
		math3d.Vec2{X: float32(u[2]), Y: float32(v[2])}
}

func gcdInt(a, b int) int {
	for b != 0 {
		a, b = b, a%b
	}
	return a
}

// TorusKnotMesh returns a closed (p, q) torus knot centered at the origin with major radius, tube radius,
// tubularSegs segments along the knot curve, radialSegs segments around the tube cross-section, and positive
// coprime integers p (winding around the axis of rotational symmetry) and q (winding around the interior circle).
func TorusKnotMesh(radius, tube float32, tubularSegs, radialSegs, p, q int) (Mesh, error) {
	rad, err := checkPositive32(radius, "torus knot radius")
	if err != nil {
		return Mesh{}, err
	}
	tb, err := checkPositive32(tube, "torus knot tube")
	if err != nil {
		return Mesh{}, err
	}
	if err := checkMinInt(tubularSegs, 3, "torus knot tubularSegs"); err != nil {
		return Mesh{}, err
	}
	if err := checkMinInt(radialSegs, 3, "torus knot radialSegs"); err != nil {
		return Mesh{}, err
	}
	if p < 1 {
		return Mesh{}, fmt.Errorf("%w: torus knot p %d must be at least 1", ErrInvalidMesh, p)
	}
	if q < 1 {
		return Mesh{}, fmt.Errorf("%w: torus knot q %d must be at least 1", ErrInvalidMesh, q)
	}
	if gcdInt(p, q) != 1 {
		return Mesh{}, fmt.Errorf("%w: torus knot p=%d and q=%d must be coprime (gcd == 1)", ErrInvalidMesh, p, q)
	}
	p1, ok1 := checkedMulU64(uint64(tubularSegs), uint64(radialSegs))
	tris, ok2 := checkedMulU64(p1, 2)
	if err := checkTriangleBudgetU64(tris, ok1 && ok2, "torus knot"); err != nil {
		return Mesh{}, err
	}

	pf, qf := float64(p), float64(q)
	k := qf / pf
	halfR := rad * 0.5

	// Evaluate unit-scale position and tangent so the frame (T, B, N) stays O(1) even for tiny positive radii.
	evalUnitCurve := func(t float64) (posUnit, tanUnit vec3d) {
		kt := k * t
		st, ct := math.Sin(t), math.Cos(t)
		skt, ckt := math.Sin(kt), math.Cos(kt)
		rho := 2 + ckt
		drho := -k * skt
		posUnit = vec3d{
			x: rho * ct,
			y: rho * st,
			z: skt,
		}
		tanUnit = vec3d{
			x: drho*ct - rho*st,
			y: drho*st + rho*ct,
			z: k * ckt,
		}
		return posUnit, tanUnit
	}

	b := newMeshBuilder((tubularSegs+1)*(radialSegs+1), tubularSegs*radialSegs*6)
	for i := 0; i <= tubularSegs; i++ {
		ii := i
		if ii == tubularSegs {
			ii = 0 // close tubular seam bit-identically
		}
		t := float64(ii) / float64(tubularSegs) * pf * twoPi
		posUnit, tanUnit := evalUnitCurve(t)
		T, _ := unitVec3d(tanUnit)
		// B = normalize(T x P_unit(t)), N = B x T forms a smooth, periodic right-handed frame (N, B, T).
		B, _ := unitVec3d(T.cross(posUnit))
		N, _ := unitVec3d(B.cross(T))
		pos := vec3d{x: posUnit.x * halfR, y: posUnit.y * halfR, z: posUnit.z * halfR}
		u := float32(float64(i) / float64(tubularSegs))

		for j := 0; j <= radialSegs; j++ {
			jj := j
			if jj == radialSegs {
				jj = 0 // close radial seam bit-identically
			}
			vAngle := float64(jj) / float64(radialSegs) * twoPi
			cv, sv := math.Cos(vAngle), math.Sin(vAngle)
			nrm := vec3d{
				x: N.x*cv + B.x*sv,
				y: N.y*cv + B.y*sv,
				z: N.z*cv + B.z*sv,
			}
			nrm, _ = unitVec3d(nrm)
			p3 := vec3d{
				x: pos.x + nrm.x*tb,
				y: pos.y + nrm.y*tb,
				z: pos.z + nrm.z*tb,
			}
			v := float32(float64(j) / float64(radialSegs))
			b.vertex(p3.toCleanVec3(), nrm.toCleanVec3(), math3d.Vec2{X: u, Y: v})
		}
	}

	stride := uint32(radialSegs + 1)
	for i := range tubularSegs {
		for j := range radialSegs {
			a := uint32(i)*stride + uint32(j)
			bb := uint32(i+1)*stride + uint32(j)
			c := bb + 1
			d := a + 1
			// (d - a) x (bb - a) = (dPos/dv) x (dPos/du) = +normal (CCW outward).
			b.tri(a, d, c)
			b.tri(a, c, bb)
		}
	}
	return b.m, nil
}

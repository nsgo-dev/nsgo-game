package mesh3d

import (
	"fmt"
	"math"
	"math/bits"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
)

// maxProceduralTriangles bounds the triangle count of any procedural mesh generator to prevent runaway allocations from huge segment counts.
const maxProceduralTriangles = 1 << 20

// twoPi is 2*pi in float64.
const twoPi = 2 * math.Pi

// CircleOptions configures the angular sweep of [CircleMesh]. Zero values produce a full closed disc.
type CircleOptions struct {
	// ThetaStart is the starting angle in radians from +X toward +Y (default 0).
	ThetaStart float32
	// ThetaLength is the central sweep angle in radians. Zero defaults to 2*pi; values must lie in [0, 2*pi].
	ThetaLength float32
}

// RingOptions configures the angular sweep of [RingMesh]. Zero values produce a full closed annulus.
type RingOptions struct {
	// ThetaStart is the starting angle in radians from +X toward +Y (default 0).
	ThetaStart float32
	// ThetaLength is the central sweep angle in radians. Zero defaults to 2*pi; values must lie in [0, 2*pi].
	ThetaLength float32
}

// SphereOptions configures partial horizontal and vertical arcs of [SphereMesh]. Zero values produce a full closed sphere.
type SphereOptions struct {
	// PhiStart is the horizontal starting angle around Y in radians (0 starts at +Z toward +X).
	PhiStart float32
	// PhiLength is the horizontal sweep in radians. Zero defaults to 2*pi; values must lie in [0, 2*pi].
	PhiLength float32
	// ThetaStart is the vertical starting angle from the +Y north pole in radians, in [0, pi).
	ThetaStart float32
	// ThetaLength is the vertical sweep in radians. Zero defaults to pi - ThetaStart; ThetaStart + ThetaLength must not exceed pi.
	ThetaLength float32
}

// CylinderOptions configures caps and angular sweep of [CylinderMesh]. Zero values produce a capped full revolution.
type CylinderOptions struct {
	// OpenEnded omits the top and bottom disc caps when true.
	OpenEnded bool
	// ThetaStart is the starting angle around Y in radians (0 starts at +Z toward +X).
	ThetaStart float32
	// ThetaLength is the sweep angle in radians. Zero defaults to 2*pi; values must lie in [0, 2*pi].
	ThetaLength float32
}

// ConeOptions configures the base cap and angular sweep of [ConeMesh]. Zero values produce a capped full revolution.
type ConeOptions struct {
	// OpenEnded omits the bottom disc cap when true.
	OpenEnded bool
	// ThetaStart is the starting angle around Y in radians (0 starts at +Z toward +X).
	ThetaStart float32
	// ThetaLength is the sweep angle in radians. Zero defaults to 2*pi; values must lie in [0, 2*pi].
	ThetaLength float32
}

// meshBuilder accumulates indexed triangle-list geometry with positions, unit normals and UVs.
type meshBuilder struct {
	m Mesh
}

func newMeshBuilder(vertCap, idxCap int) meshBuilder {
	return meshBuilder{
		m: Mesh{
			Positions: make([]math3d.Vec3, 0, vertCap),
			Normals:   make([]math3d.Vec3, 0, vertCap),
			UVs:       make([]math3d.Vec2, 0, vertCap),
			Indices:   make([]uint32, 0, idxCap),
		},
	}
}

func (b *meshBuilder) vertex(p, n math3d.Vec3, uv math3d.Vec2) uint32 {
	b.m.Positions = append(b.m.Positions, cleanMeshVec3(p))
	b.m.Normals = append(b.m.Normals, cleanMeshVec3(n))
	b.m.UVs = append(b.m.UVs, cleanMeshVec2(uv))
	return uint32(len(b.m.Positions) - 1)
}

func (b *meshBuilder) tri(a, bb, c uint32) {
	b.m.Indices = append(b.m.Indices, a, bb, c)
}

func (b *meshBuilder) quad(a, bb, c, d uint32) {
	b.m.Indices = append(b.m.Indices, a, bb, c, a, c, d)
}

func checkPositive32(val float32, label string) (float64, error) {
	if !finite(val) || val <= 0 {
		return 0, fmt.Errorf("%w: %s %v must be finite and positive", ErrInvalidMesh, label, val)
	}
	return float64(val), nil
}

func checkNonNeg32(val float32, label string) (float64, error) {
	if !finite(val) || val < 0 {
		return 0, fmt.Errorf("%w: %s %v must be finite and non-negative", ErrInvalidMesh, label, val)
	}
	return float64(val), nil
}

func checkMinInt(val, minVal int, label string) error {
	if val < minVal {
		return fmt.Errorf("%w: %s %d must be at least %d", ErrInvalidMesh, label, val, minVal)
	}
	if val > maxProceduralTriangles {
		return fmt.Errorf("%w: %s %d exceeds limit %d", ErrInvalidMesh, label, val, maxProceduralTriangles)
	}
	return nil
}

func checkedMulU64(a, b uint64) (uint64, bool) {
	hi, lo := bits.Mul64(a, b)
	return lo, hi == 0
}

func checkedAddU64(a, b uint64) (uint64, bool) {
	sum, carry := bits.Add64(a, b, 0)
	return sum, carry == 0
}

func checkTriangleBudgetU64(tris uint64, ok bool, label string) error {
	if !ok || tris == 0 || tris > maxProceduralTriangles {
		return fmt.Errorf("%w: %s triangle count exceeds limit %d", ErrInvalidMesh, label, maxProceduralTriangles)
	}
	return nil
}

func checkSweep(start, length float32, maxLen float64, startName, lenName string) (s, l float64, full bool, err error) {
	if !finite(start) {
		return 0, 0, false, fmt.Errorf("%w: %s %v must be finite", ErrInvalidMesh, startName, start)
	}
	if !finite(length) || length < 0 {
		return 0, 0, false, fmt.Errorf("%w: %s %v must be finite and non-negative", ErrInvalidMesh, lenName, length)
	}
	s = float64(start)
	if length == 0 {
		return s, maxLen, true, nil
	}
	l = float64(length)
	if l <= 1e-6 {
		return 0, 0, false, fmt.Errorf("%w: %s %v is too small", ErrInvalidMesh, lenName, length)
	}
	if l > maxLen+1e-5 {
		return 0, 0, false, fmt.Errorf("%w: %s %v exceeds %v", ErrInvalidMesh, lenName, length, maxLen)
	}
	if l >= maxLen-1e-5 {
		return s, maxLen, true, nil
	}
	return s, l, false, nil
}

func unitVec3d(v vec3d) (vec3d, bool) {
	l := v.len()
	if l <= 1e-12 || math.IsNaN(l) || math.IsInf(l, 0) {
		return vec3d{}, false
	}
	inv := 1.0 / l
	return vec3d{x: v.x * inv, y: v.y * inv, z: v.z * inv}, true
}

// PlaneMesh returns a subdivided rectangle centered at the origin in the XZ plane facing +Y,
// spanning [-width/2, +width/2] along X and [-height/2, +height/2] along Z, with U along +X and V along +Z.
func PlaneMesh(width, height float32, segX, segY int) (Mesh, error) {
	w, err := checkPositive32(width, "plane width")
	if err != nil {
		return Mesh{}, err
	}
	h, err := checkPositive32(height, "plane height")
	if err != nil {
		return Mesh{}, err
	}
	if err := checkMinInt(segX, 1, "plane segX"); err != nil {
		return Mesh{}, err
	}
	if err := checkMinInt(segY, 1, "plane segY"); err != nil {
		return Mesh{}, err
	}
	p1, ok1 := checkedMulU64(uint64(segX), uint64(segY))
	tris, ok2 := checkedMulU64(p1, 2)
	if err := checkTriangleBudgetU64(tris, ok1 && ok2, "plane"); err != nil {
		return Mesh{}, err
	}

	b := newMeshBuilder((segX+1)*(segY+1), segX*segY*6)
	up := math3d.Vec3{Y: 1}
	halfW, halfH := w*0.5, h*0.5
	for iy := 0; iy <= segY; iy++ {
		v := float64(iy) / float64(segY)
		z := -halfH + v*h
		for ix := 0; ix <= segX; ix++ {
			u := float64(ix) / float64(segX)
			x := -halfW + u*w
			b.vertex(math3d.Vec3{X: float32(x), Z: float32(z)}, up, math3d.Vec2{X: float32(u), Y: float32(v)})
		}
	}
	stride := uint32(segX + 1)
	for iy := range segY {
		for ix := range segX {
			a := uint32(iy)*stride + uint32(ix)
			bl := uint32(iy+1)*stride + uint32(ix)
			br := bl + 1
			tr := a + 1
			b.quad(a, bl, br, tr)
		}
	}
	return b.m, nil
}

// BoxMesh returns a segmented axis-aligned box centered at the origin with dimensions (width, height, depth)
// and per-axis subdivision counts (segX, segY, segZ). Each face has flat outward normals and [0, 1] UVs.
func BoxMesh(width, height, depth float32, segX, segY, segZ int) (Mesh, error) {
	w, err := checkPositive32(width, "box width")
	if err != nil {
		return Mesh{}, err
	}
	h, err := checkPositive32(height, "box height")
	if err != nil {
		return Mesh{}, err
	}
	d, err := checkPositive32(depth, "box depth")
	if err != nil {
		return Mesh{}, err
	}
	if err := checkMinInt(segX, 1, "box segX"); err != nil {
		return Mesh{}, err
	}
	if err := checkMinInt(segY, 1, "box segY"); err != nil {
		return Mesh{}, err
	}
	if err := checkMinInt(segZ, 1, "box segZ"); err != nil {
		return Mesh{}, err
	}
	xy, ok1 := checkedMulU64(uint64(segX), uint64(segY))
	yz, ok2 := checkedMulU64(uint64(segY), uint64(segZ))
	zx, ok3 := checkedMulU64(uint64(segZ), uint64(segX))
	s1, ok4 := checkedAddU64(xy, yz)
	s2, ok5 := checkedAddU64(s1, zx)
	tris, ok6 := checkedMulU64(s2, 4)
	if err := checkTriangleBudgetU64(tris, ok1 && ok2 && ok3 && ok4 && ok5 && ok6, "box"); err != nil {
		return Mesh{}, err
	}

	verts := 2 * ((segX+1)*(segY+1) + (segY+1)*(segZ+1) + (segZ+1)*(segX+1))
	b := newMeshBuilder(verts, int(tris)*3)
	hx, hy, hz := w*0.5, h*0.5, d*0.5

	type boxFace struct {
		n, u, v vec3d
		su, sv  float64
		nu, nv  int
	}
	faces := [6]boxFace{
		{vec3d{1, 0, 0}, vec3d{0, 0, -1}, vec3d{0, -1, 0}, hz, hy, segZ, segY},
		{vec3d{-1, 0, 0}, vec3d{0, 0, 1}, vec3d{0, -1, 0}, hz, hy, segZ, segY},
		{vec3d{0, 1, 0}, vec3d{1, 0, 0}, vec3d{0, 0, 1}, hx, hz, segX, segZ},
		{vec3d{0, -1, 0}, vec3d{1, 0, 0}, vec3d{0, 0, -1}, hx, hz, segX, segZ},
		{vec3d{0, 0, 1}, vec3d{1, 0, 0}, vec3d{0, -1, 0}, hx, hy, segX, segY},
		{vec3d{0, 0, -1}, vec3d{-1, 0, 0}, vec3d{0, -1, 0}, hx, hy, segX, segY},
	}

	for _, f := range faces {
		center := vec3d{f.n.x * hx, f.n.y * hy, f.n.z * hz}
		n32 := f.n.toCleanVec3()
		start := uint32(len(b.m.Positions))
		for iv := 0; iv <= f.nv; iv++ {
			tv := float64(iv) / float64(f.nv)
			kv := -1 + 2*tv
			for iu := 0; iu <= f.nu; iu++ {
				tu := float64(iu) / float64(f.nu)
				ku := -1 + 2*tu
				p := vec3d{
					x: center.x + f.u.x*(ku*f.su) + f.v.x*(kv*f.sv),
					y: center.y + f.u.y*(ku*f.su) + f.v.y*(kv*f.sv),
					z: center.z + f.u.z*(ku*f.su) + f.v.z*(kv*f.sv),
				}
				b.vertex(p.toCleanVec3(), n32, math3d.Vec2{X: float32(tu), Y: float32(tv)})
			}
		}
		stride := uint32(f.nu + 1)
		for iv := range f.nv {
			for iu := range f.nu {
				tl := start + uint32(iv)*stride + uint32(iu)
				tr := tl + 1
				bl := start + uint32(iv+1)*stride + uint32(iu)
				br := bl + 1
				b.quad(tl, bl, br, tr)
			}
		}
	}
	return b.m, nil
}

// CircleMesh returns a flat filled disc or sector centered at the origin in the XY plane facing +Z.
func CircleMesh(radius float32, segments int, opts CircleOptions) (Mesh, error) {
	r, err := checkPositive32(radius, "circle radius")
	if err != nil {
		return Mesh{}, err
	}
	if err := checkMinInt(segments, 3, "circle segments"); err != nil {
		return Mesh{}, err
	}
	if err := checkTriangleBudgetU64(uint64(segments), true, "circle"); err != nil {
		return Mesh{}, err
	}
	thetaStart, thetaLen, full, err := checkSweep(opts.ThetaStart, opts.ThetaLength, twoPi, "circle thetaStart", "circle thetaLength")
	if err != nil {
		return Mesh{}, err
	}

	b := newMeshBuilder(segments+2, segments*3)
	n := math3d.Vec3{Z: 1}
	center := b.vertex(math3d.Vec3{}, n, math3d.Vec2{X: 0.5, Y: 0.5})
	c0, s0 := math.Cos(thetaStart), math.Sin(thetaStart)
	for i := 0; i <= segments; i++ {
		var c, s float64
		if i == 0 || (full && i == segments) {
			c, s = c0, s0
		} else {
			a := thetaStart + thetaLen*float64(i)/float64(segments)
			c, s = math.Cos(a), math.Sin(a)
		}
		b.vertex(
			math3d.Vec3{X: float32(r * c), Y: float32(r * s)},
			n,
			math3d.Vec2{X: float32(0.5 + 0.5*c), Y: float32(0.5 - 0.5*s)},
		)
	}
	for i := range segments {
		b.tri(center, uint32(1+i), uint32(2+i))
	}
	return b.m, nil
}

// RingMesh returns a flat annulus or annular sector centered at the origin in the XY plane facing +Z,
// subdivided into thetaSegs angular slices and phiSegs radial rings between innerRadius and outerRadius.
func RingMesh(innerRadius, outerRadius float32, thetaSegs, phiSegs int, opts RingOptions) (Mesh, error) {
	rIn, err := checkNonNeg32(innerRadius, "ring innerRadius")
	if err != nil {
		return Mesh{}, err
	}
	rOut, err := checkPositive32(outerRadius, "ring outerRadius")
	if err != nil {
		return Mesh{}, err
	}
	if rIn >= rOut {
		return Mesh{}, fmt.Errorf("%w: ring innerRadius %v must be less than outerRadius %v", ErrInvalidMesh, innerRadius, outerRadius)
	}
	if err := checkMinInt(thetaSegs, 3, "ring thetaSegs"); err != nil {
		return Mesh{}, err
	}
	if err := checkMinInt(phiSegs, 1, "ring phiSegs"); err != nil {
		return Mesh{}, err
	}
	p1, ok1 := checkedMulU64(uint64(thetaSegs), uint64(phiSegs))
	tris, ok2 := checkedMulU64(p1, 2)
	if err := checkTriangleBudgetU64(tris, ok1 && ok2, "ring"); err != nil {
		return Mesh{}, err
	}
	thetaStart, thetaLen, full, err := checkSweep(opts.ThetaStart, opts.ThetaLength, twoPi, "ring thetaStart", "ring thetaLength")
	if err != nil {
		return Mesh{}, err
	}

	b := newMeshBuilder((phiSegs+1)*(thetaSegs+1), thetaSegs*phiSegs*6)
	n := math3d.Vec3{Z: 1}
	c0, s0 := math.Cos(thetaStart), math.Sin(thetaStart)
	invDiam := 0.5 / rOut
	for j := 0; j <= phiSegs; j++ {
		rad := rIn + (rOut-rIn)*float64(j)/float64(phiSegs)
		for i := 0; i <= thetaSegs; i++ {
			var c, s float64
			if i == 0 || (full && i == thetaSegs) {
				c, s = c0, s0
			} else {
				a := thetaStart + thetaLen*float64(i)/float64(thetaSegs)
				c, s = math.Cos(a), math.Sin(a)
			}
			x, y := rad*c, rad*s
			b.vertex(
				math3d.Vec3{X: float32(x), Y: float32(y)},
				n,
				math3d.Vec2{X: float32(0.5 + x*invDiam), Y: float32(0.5 - y*invDiam)},
			)
		}
	}
	stride := uint32(thetaSegs + 1)
	for j := range phiSegs {
		innerZero := j == 0 && rIn == 0
		for i := range thetaSegs {
			v00 := uint32(j)*stride + uint32(i)
			v01 := v00 + 1
			v10 := uint32(j+1)*stride + uint32(i)
			v11 := v10 + 1
			b.tri(v00, v10, v11)
			if !innerZero {
				b.tri(v00, v11, v01)
			}
		}
	}
	return b.m, nil
}

// SphereMesh returns a UV sphere (or partial spherical patch) centered at the origin with the given radius,
// horizontal segments widthSegs and vertical segments heightSegs.
func SphereMesh(radius float32, widthSegs, heightSegs int, opts SphereOptions) (Mesh, error) {
	r, err := checkPositive32(radius, "sphere radius")
	if err != nil {
		return Mesh{}, err
	}
	if err := checkMinInt(widthSegs, 3, "sphere widthSegs"); err != nil {
		return Mesh{}, err
	}
	if err := checkMinInt(heightSegs, 2, "sphere heightSegs"); err != nil {
		return Mesh{}, err
	}
	p1, ok1 := checkedMulU64(uint64(widthSegs), uint64(heightSegs))
	tris, ok2 := checkedMulU64(p1, 2)
	if err := checkTriangleBudgetU64(tris, ok1 && ok2, "sphere"); err != nil {
		return Mesh{}, err
	}
	phiStart, phiLen, fullPhi, err := checkSweep(opts.PhiStart, opts.PhiLength, twoPi, "sphere phiStart", "sphere phiLength")
	if err != nil {
		return Mesh{}, err
	}
	if !finite(opts.ThetaStart) || opts.ThetaStart < 0 || float64(opts.ThetaStart) >= math.Pi-1e-6 {
		return Mesh{}, fmt.Errorf("%w: sphere thetaStart %v must be in [0, pi)", ErrInvalidMesh, opts.ThetaStart)
	}
	thetaStart := float64(opts.ThetaStart)
	maxTheta := math.Pi - thetaStart
	if !finite(opts.ThetaLength) || opts.ThetaLength < 0 {
		return Mesh{}, fmt.Errorf("%w: sphere thetaLength %v must be finite and non-negative", ErrInvalidMesh, opts.ThetaLength)
	}
	thetaLen := maxTheta
	if opts.ThetaLength > 0 {
		thetaLen = float64(opts.ThetaLength)
		if thetaLen <= 1e-6 {
			return Mesh{}, fmt.Errorf("%w: sphere thetaLength %v is too small", ErrInvalidMesh, opts.ThetaLength)
		}
		if thetaLen > maxTheta+1e-5 {
			return Mesh{}, fmt.Errorf("%w: sphere thetaStart + thetaLength exceeds pi", ErrInvalidMesh)
		}
		if thetaLen > maxTheta {
			thetaLen = maxTheta
		}
	}

	b := newMeshBuilder((heightSegs+1)*(widthSegs+1), widthSegs*heightSegs*6)
	sp0, cp0 := math.Sin(phiStart), math.Cos(phiStart)
	// Only the first row (at north pole) and last row (at south pole) can be poles.
	// Because heightSegs >= 2 and thetaLen > 1e-6, consecutive rows are never both poles.
	northPole := thetaStart <= 1e-7
	southPole := thetaStart+thetaLen >= math.Pi-1e-7
	for iy := 0; iy <= heightSegs; iy++ {
		v := float64(iy) / float64(heightSegs)
		theta := thetaStart + thetaLen*v
		sinT, cosT := math.Sin(theta), math.Cos(theta)
		if iy == 0 && northPole {
			sinT, cosT = 0, 1
		} else if iy == heightSegs && southPole {
			sinT, cosT = 0, -1
		}
		for ix := 0; ix <= widthSegs; ix++ {
			u := float64(ix) / float64(widthSegs)
			var sinP, cosP float64
			if ix == 0 || (fullPhi && ix == widthSegs) {
				sinP, cosP = sp0, cp0
			} else {
				phi := phiStart + phiLen*u
				sinP, cosP = math.Sin(phi), math.Cos(phi)
			}
			nx, ny, nz := sinT*sinP, cosT, sinT*cosP
			b.vertex(
				math3d.Vec3{X: float32(r * nx), Y: float32(r * ny), Z: float32(r * nz)},
				math3d.Vec3{X: float32(nx), Y: float32(ny), Z: float32(nz)},
				math3d.Vec2{X: float32(u), Y: float32(v)},
			)
		}
	}

	stride := uint32(widthSegs + 1)
	for iy := range heightSegs {
		topPole := iy == 0 && northPole
		botPole := iy+1 == heightSegs && southPole
		for ix := range widthSegs {
			a := uint32(iy)*stride + uint32(ix)
			d := a + 1
			bl := uint32(iy+1)*stride + uint32(ix)
			c := bl + 1
			if !topPole {
				b.tri(a, bl, d)
			}
			if !botPole {
				b.tri(d, bl, c)
			}
		}
	}
	return b.m, nil
}

// CylinderMesh returns a cylinder, frustum, or cone centered at the origin along Y, spanning [-height/2, +height/2].
// At least one of radiusTop and radiusBottom must be positive; both must be finite and non-negative.
func CylinderMesh(radiusTop, radiusBottom, height float32, radialSegs, heightSegs int, opts CylinderOptions) (Mesh, error) {
	rt, err := checkNonNeg32(radiusTop, "cylinder radiusTop")
	if err != nil {
		return Mesh{}, err
	}
	rb, err := checkNonNeg32(radiusBottom, "cylinder radiusBottom")
	if err != nil {
		return Mesh{}, err
	}
	if rt == 0 && rb == 0 {
		return Mesh{}, fmt.Errorf("%w: cylinder radiusTop and radiusBottom cannot both be zero", ErrInvalidMesh)
	}
	h, err := checkPositive32(height, "cylinder height")
	if err != nil {
		return Mesh{}, err
	}
	if err := checkMinInt(radialSegs, 3, "cylinder radialSegs"); err != nil {
		return Mesh{}, err
	}
	if err := checkMinInt(heightSegs, 1, "cylinder heightSegs"); err != nil {
		return Mesh{}, err
	}
	sideQuads, ok1 := checkedMulU64(uint64(radialSegs), uint64(heightSegs))
	sideTris, ok2 := checkedMulU64(sideQuads, 2)
	capTris, ok3 := checkedMulU64(uint64(radialSegs), 2)
	estTris, ok4 := checkedAddU64(sideTris, capTris)
	if err := checkTriangleBudgetU64(estTris, ok1 && ok2 && ok3 && ok4, "cylinder"); err != nil {
		return Mesh{}, err
	}
	thetaStart, thetaLen, full, err := checkSweep(opts.ThetaStart, opts.ThetaLength, twoPi, "cylinder thetaStart", "cylinder thetaLength")
	if err != nil {
		return Mesh{}, err
	}

	b := newMeshBuilder((heightSegs+1)*(radialSegs+1)+2*(radialSegs+2), int(estTris)*3)
	halfH := h * 0.5
	dr := rb - rt
	slopeLen := math.Hypot(h, dr)
	nr := h / slopeLen
	ny := dr / slopeLen

	s0, c0 := math.Sin(thetaStart), math.Cos(thetaStart)
	ringDir := func(i int) (s, c float64) {
		if i == 0 || (full && i == radialSegs) {
			return s0, c0
		}
		a := thetaStart + thetaLen*float64(i)/float64(radialSegs)
		return math.Sin(a), math.Cos(a)
	}

	// Side wall grid. Rows at radius 0 use per-segment midpoint normals when emitting apex triangles.
	start := uint32(len(b.m.Positions))
	for iy := 0; iy <= heightSegs; iy++ {
		v := float64(iy) / float64(heightSegs)
		y := halfH - v*h
		rad := rt + (rb-rt)*v
		isApex := (iy == 0 && rt == 0) || (iy == heightSegs && rb == 0)
		for ix := 0; ix <= radialSegs; ix++ {
			u := float64(ix) / float64(radialSegs)
			var s, c float64
			if isApex {
				// Use midpoint angle for segment ix (clamped for last column).
				seg := min(ix, radialSegs-1)
				aMid := thetaStart + thetaLen*(float64(seg)+0.5)/float64(radialSegs)
				s, c = math.Sin(aMid), math.Cos(aMid)
				u = (float64(seg) + 0.5) / float64(radialSegs)
			} else {
				s, c = ringDir(ix)
			}
			b.vertex(
				math3d.Vec3{X: float32(rad * s), Y: float32(y), Z: float32(rad * c)},
				math3d.Vec3{X: float32(nr * s), Y: float32(ny), Z: float32(nr * c)},
				math3d.Vec2{X: float32(u), Y: float32(v)},
			)
		}
	}

	stride := uint32(radialSegs + 1)
	for iy := range heightSegs {
		topApex := iy == 0 && rt == 0
		botApex := iy == heightSegs-1 && rb == 0
		for ix := range radialSegs {
			a := start + uint32(iy)*stride + uint32(ix)
			d := a + 1
			bl := start + uint32(iy+1)*stride + uint32(ix)
			c := bl + 1
			if topApex {
				b.tri(a, bl, c)
			} else if botApex {
				b.tri(a, bl, d)
			} else {
				b.tri(a, bl, d)
				b.tri(d, bl, c)
			}
		}
	}

	if !opts.OpenEnded {
		if rt > 0 {
			addCylinderCap(&b, rt, halfH, 1, radialSegs, ringDir)
		}
		if rb > 0 {
			addCylinderCap(&b, rb, -halfH, -1, radialSegs, ringDir)
		}
	}
	return b.m, nil
}

func addCylinderCap(b *meshBuilder, rad, y, ny float64, radialSegs int, ringDir func(int) (float64, float64)) {
	n := math3d.Vec3{Y: float32(ny)}
	center := b.vertex(math3d.Vec3{Y: float32(y)}, n, math3d.Vec2{X: 0.5, Y: 0.5})
	first := uint32(len(b.m.Positions))
	for i := 0; i <= radialSegs; i++ {
		s, c := ringDir(i)
		b.vertex(
			math3d.Vec3{X: float32(rad * s), Y: float32(y), Z: float32(rad * c)},
			n,
			math3d.Vec2{X: float32(0.5 + 0.5*s), Y: float32(0.5 + 0.5*c*ny)},
		)
	}
	for i := range radialSegs {
		if ny > 0 {
			b.tri(center, first+uint32(i), first+uint32(i+1))
		} else {
			b.tri(center, first+uint32(i+1), first+uint32(i))
		}
	}
}

// ConeMesh returns a cone centered at the origin along Y, with apex at +height/2 and base of radius at -height/2.
func ConeMesh(radius, height float32, radialSegs, heightSegs int, opts ConeOptions) (Mesh, error) {
	if _, err := checkPositive32(radius, "cone radius"); err != nil {
		return Mesh{}, err
	}
	return CylinderMesh(0, radius, height, radialSegs, heightSegs, CylinderOptions(opts))
}

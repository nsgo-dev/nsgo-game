package render3d

import (
	"math"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo/core"
)

const (
	maxPolarGridRadials = 256
	maxPolarGridCircles = 128
	defaultHelperSegs   = 24
)

// SkeletonSource is implemented by any rig or skin type that exposes
// world-space joint matrices and parent joint indices (-1 for roots), allowing
// [DebugDraw.SkeletonFrom] to draw skeletons without importing pkg/scenemodel.
type SkeletonSource interface {
	WorldJointMatrices() []math3d.Mat4
	JointParents() []int
}

func finiteQuat(q math3d.Quat) bool {
	return finite(q.X) && finite(q.Y) && finite(q.Z) && finite(q.W)
}

func finiteMat3(m math3d.Mat3) bool {
	for _, v := range m {
		if !finite(v) {
			return false
		}
	}
	return true
}

// safeNorm normalizes v using float64 max-component scaling so extreme finite
// magnitudes (e.g. 1e25) never overflow LenSq() to +Inf and near-zero vectors
// return false cleanly.
func safeNorm(v math3d.Vec3) (math3d.Vec3, bool) {
	if !finite3(v) {
		return math3d.Vec3{}, false
	}
	ax := math.Abs(float64(v.X))
	ay := math.Abs(float64(v.Y))
	az := math.Abs(float64(v.Z))
	m := max(ax, max(ay, az))
	if m < 1e-6 || math.IsInf(m, 0) || math.IsNaN(m) {
		return math3d.Vec3{}, false
	}
	sx := float64(v.X) / m
	sy := float64(v.Y) / m
	sz := float64(v.Z) / m
	inv := 1.0 / math.Sqrt(sx*sx+sy*sy+sz*sz)
	out := math3d.Vec3{
		X: float32(sx * inv),
		Y: float32(sy * inv),
		Z: float32(sz * inv),
	}
	if !finite3(out) {
		return math3d.Vec3{}, false
	}
	return out, true
}

// orthonormalBasisFromDir returns two unit vectors (u, v) mutually orthogonal
// to unit vector dir.
func orthonormalBasisFromDir(dir math3d.Vec3) (u, v math3d.Vec3) {
	ref := math3d.Vec3UnitY()
	if math.Abs(float64(dir.Y)) > 0.9 {
		ref = math3d.Vec3UnitZ()
	}
	u = ref.Cross(dir).Norm()
	v = dir.Cross(u).Norm()
	return u, v
}

func (dd *DebugDraw) addCircle(center, u, v math3d.Vec3, radius float32, segments int, color core.Color) {
	if radius <= 0 || segments < 3 {
		return
	}
	step := (2 * math.Pi) / float64(segments)
	p0 := center.Add(u.Scale(radius))
	prev := p0
	for i := 1; i <= segments; i++ {
		var next math3d.Vec3
		if i == segments {
			next = p0
		} else {
			a := float64(i) * step
			ca := float32(math.Cos(a)) * radius
			sa := float32(math.Sin(a)) * radius
			next = center.Add(u.Scale(ca)).Add(v.Scale(sa))
		}
		dd.Line(prev, next, color)
		prev = next
	}
}

func (dd *DebugDraw) addOctahedron(center math3d.Vec3, radius float32, color core.Color) {
	if radius <= 0 {
		return
	}
	px := center.Add(math3d.Vec3{X: radius})
	nx := center.Add(math3d.Vec3{X: -radius})
	py := center.Add(math3d.Vec3{Y: radius})
	ny := center.Add(math3d.Vec3{Y: -radius})
	pz := center.Add(math3d.Vec3{Z: radius})
	nz := center.Add(math3d.Vec3{Z: -radius})

	// Upper pyramid edges.
	dd.Line(py, px, color)
	dd.Line(py, pz, color)
	dd.Line(py, nx, color)
	dd.Line(py, nz, color)
	// Lower pyramid edges.
	dd.Line(ny, px, color)
	dd.Line(ny, pz, color)
	dd.Line(ny, nx, color)
	dd.Line(ny, nz, color)
	// Equator edges.
	dd.Line(px, pz, color)
	dd.Line(pz, nx, color)
	dd.Line(nx, nz, color)
	dd.Line(nz, px, color)
}

// Arrow appends a 3D shaft and 4-sided pyramid arrowhead starting at origin and
// pointing along dir for length world units. Zero or non-positive headLength
// defaults to 20% of length (clamped to length); zero or non-positive
// headRadius defaults to 35% of headLength. Degenerate or non-finite inputs
// emit no segments.
func (dd *DebugDraw) Arrow(origin, dir math3d.Vec3, length, headLength, headRadius float32, color core.Color) {
	if !finite3(origin) || !finite(length) || length <= 0 {
		return
	}
	d, ok := safeNorm(dir)
	if !ok {
		return
	}
	if !finite(headLength) || headLength <= 0 {
		headLength = length * 0.2
	}
	if headLength > length {
		headLength = length
	}
	if !finite(headRadius) || headRadius <= 0 {
		headRadius = headLength * 0.35
	}

	tip := origin.Add(d.Scale(length))
	base := origin.Add(d.Scale(length - headLength))
	if !finite3(tip) || !finite3(base) {
		return
	}
	u, v := orthonormalBasisFromDir(d)

	p0 := base.Add(u.Scale(headRadius))
	p1 := base.Add(v.Scale(headRadius))
	p2 := base.Sub(u.Scale(headRadius))
	p3 := base.Sub(v.Scale(headRadius))
	if !finite3(p0) || !finite3(p1) || !finite3(p2) || !finite3(p3) {
		return
	}

	dd.Line(origin, tip, color)
	dd.Line(tip, p0, color)
	dd.Line(tip, p1, color)
	dd.Line(tip, p2, color)
	dd.Line(tip, p3, color)
	dd.Line(p0, p1, color)
	dd.Line(p1, p2, color)
	dd.Line(p2, p3, color)
	dd.Line(p3, p0, color)
}

// OBB appends the 12 wireframe edges of an oriented bounding box centered at
// center with local half-extents halfExtents rotated by rotation. A zero
// quaternion is treated as identity; negative, all-zero, or non-finite inputs
// emit no segments.
func (dd *DebugDraw) OBB(center, halfExtents math3d.Vec3, rotation math3d.Quat, color core.Color) {
	if !finite3(center) || !finite3(halfExtents) || !finiteQuat(rotation) {
		return
	}
	if halfExtents.X < 0 || halfExtents.Y < 0 || halfExtents.Z < 0 {
		return
	}
	if halfExtents.X == 0 && halfExtents.Y == 0 && halfExtents.Z == 0 {
		return
	}
	q := rotation.Norm()
	ax := q.RotateVec3(math3d.Vec3UnitX()).Scale(halfExtents.X)
	ay := q.RotateVec3(math3d.Vec3UnitY()).Scale(halfExtents.Y)
	az := q.RotateVec3(math3d.Vec3UnitZ()).Scale(halfExtents.Z)

	c := [8]math3d.Vec3{
		center.Sub(ax).Sub(ay).Sub(az),
		center.Add(ax).Sub(ay).Sub(az),
		center.Add(ax).Add(ay).Sub(az),
		center.Sub(ax).Add(ay).Sub(az),
		center.Sub(ax).Sub(ay).Add(az),
		center.Add(ax).Sub(ay).Add(az),
		center.Add(ax).Add(ay).Add(az),
		center.Sub(ax).Add(ay).Add(az),
	}
	for _, pt := range c {
		if !finite3(pt) {
			return
		}
	}
	edges := [12][2]int{
		{0, 1}, {1, 2}, {2, 3}, {3, 0},
		{4, 5}, {5, 6}, {6, 7}, {7, 4},
		{0, 4}, {1, 5}, {2, 6}, {3, 7},
	}
	for _, e := range edges {
		dd.Line(c[e[0]], c[e[1]], color)
	}
}

// Plane appends a planar quad with a centered cross of side length size at
// origin perpendicular to normal, together with a normal indicator arrow.
// Degenerate or non-finite inputs emit no segments.
func (dd *DebugDraw) Plane(origin, normal math3d.Vec3, size float32, color core.Color) {
	if !finite3(origin) || !finite(size) || size <= 0 {
		return
	}
	n, ok := safeNorm(normal)
	if !ok {
		return
	}
	u, v := orthonormalBasisFromDir(n)
	half := size * 0.5
	uh := u.Scale(half)
	vh := v.Scale(half)

	c0 := origin.Sub(uh).Sub(vh)
	c1 := origin.Add(uh).Sub(vh)
	c2 := origin.Add(uh).Add(vh)
	c3 := origin.Sub(uh).Add(vh)
	if !finite3(c0) || !finite3(c1) || !finite3(c2) || !finite3(c3) {
		return
	}

	// Border and centered cross.
	dd.Line(c0, c1, color)
	dd.Line(c1, c2, color)
	dd.Line(c2, c3, color)
	dd.Line(c3, c0, color)
	dd.Line(origin.Sub(uh), origin.Add(uh), color)
	dd.Line(origin.Sub(vh), origin.Add(vh), color)

	// Centered normal indicator arrow.
	dd.Arrow(origin, n, half, half*0.28, half*0.1, color)
}

// PolarGrid appends radial spokes and concentric circles in the XZ plane
// centered at center with outer radius radius. Negative counts are clamped to 0
// and excessive counts are capped to safe bounds. Non-positive or non-finite
// radius emits no segments.
func (dd *DebugDraw) PolarGrid(center math3d.Vec3, radius float32, radials, circles int, color core.Color) {
	if !finite3(center) || !finite(radius) || radius <= 0 {
		return
	}
	if !finite(center.X+radius) || !finite(center.X-radius) || !finite(center.Z+radius) || !finite(center.Z-radius) {
		return
	}
	if radials < 0 {
		radials = 0
	} else if radials > maxPolarGridRadials {
		radials = maxPolarGridRadials
	}
	if circles < 0 {
		circles = 0
	} else if circles > maxPolarGridCircles {
		circles = maxPolarGridCircles
	}
	if radials == 0 && circles == 0 {
		return
	}

	u := math3d.Vec3UnitX()
	v := math3d.Vec3UnitZ()
	ringSegs := max(radials, defaultHelperSegs)
	if ringSegs > maxPolarGridRadials {
		ringSegs = maxPolarGridRadials
	}

	for c := 1; c <= circles; c++ {
		r := radius * float32(c) / float32(circles)
		dd.addCircle(center, u, v, r, ringSegs, color)
	}
	if radials > 0 {
		step := (2 * math.Pi) / float64(radials)
		for i := range radials {
			a := float64(i) * step
			end := center.Add(math3d.Vec3{
				X: float32(math.Cos(a)) * radius,
				Z: float32(math.Sin(a)) * radius,
			})
			dd.Line(center, end, color)
		}
	}
}

// DirectionalLight appends an emitter square centered at origin perpendicular
// to dir, four parallel corner rays, and a central direction arrow. Non-positive
// size defaults to 1. Degenerate or non-finite inputs emit no segments.
func (dd *DebugDraw) DirectionalLight(origin, dir math3d.Vec3, size float32, color core.Color) {
	if !finite3(origin) {
		return
	}
	d, ok := safeNorm(dir)
	if !ok {
		return
	}
	if !finite(size) || size <= 0 {
		size = 1
	}
	u, v := orthonormalBasisFromDir(d)
	half := size * 0.5
	uh := u.Scale(half)
	vh := v.Scale(half)
	rayLen := size * 1.5
	rayVec := d.Scale(rayLen)

	c := [4]math3d.Vec3{
		origin.Sub(uh).Sub(vh),
		origin.Add(uh).Sub(vh),
		origin.Add(uh).Add(vh),
		origin.Sub(uh).Add(vh),
	}
	for _, pt := range c {
		if !finite3(pt) || !finite3(pt.Add(rayVec)) {
			return
		}
	}
	for i := range 4 {
		dd.Line(c[i], c[(i+1)%4], color)
		dd.Line(c[i], c[i].Add(rayVec), color)
	}
	dd.Arrow(origin, d, rayLen, rayLen*0.2, size*0.12, color)
}

// SpotLight appends inner and outer cone rings, cone spokes, and a center ray
// for a spotlight at origin shining along dir. Half-angles are in radians and
// clamped to (0, pi/2); non-positive rangeDist defaults to 5. Degenerate or
// non-finite origin/dir emits no segments.
func (dd *DebugDraw) SpotLight(origin, dir math3d.Vec3, innerAngle, outerAngle, rangeDist float32, color core.Color) {
	if !finite3(origin) {
		return
	}
	d, ok := safeNorm(dir)
	if !ok {
		return
	}
	if !finite(rangeDist) || rangeDist <= 0 {
		rangeDist = 5
	}
	const maxHalfAngle = float32(math.Pi/2 - 1e-3)
	if !finite(outerAngle) || outerAngle <= 0 {
		outerAngle = float32(math.Pi / 6)
	} else if outerAngle > maxHalfAngle {
		outerAngle = maxHalfAngle
	}
	if !finite(innerAngle) || innerAngle < 0 {
		innerAngle = 0
	} else if innerAngle > outerAngle {
		innerAngle = outerAngle
	}

	u, v := orthonormalBasisFromDir(d)
	endCenter := origin.Add(d.Scale(rangeDist))
	midCenter := origin.Add(d.Scale(rangeDist * 0.5))

	outerR := rangeDist * float32(math.Tan(float64(outerAngle)))
	if !finite(outerR) || outerR <= 0 || !finite3(endCenter) || !finite3(endCenter.Add(u.Scale(outerR))) {
		return
	}

	// Center axis ray.
	dd.Line(origin, endCenter, color)

	// Outer cone end ring, half-range ring, and 4 spokes.
	dd.addCircle(endCenter, u, v, outerR, defaultHelperSegs, color)
	dd.addCircle(midCenter, u, v, outerR*0.5, defaultHelperSegs, color)
	dd.Line(origin, endCenter.Add(u.Scale(outerR)), color)
	dd.Line(origin, endCenter.Sub(u.Scale(outerR)), color)
	dd.Line(origin, endCenter.Add(v.Scale(outerR)), color)
	dd.Line(origin, endCenter.Sub(v.Scale(outerR)), color)

	// Inner cone ring and spokes when distinct from outer cone.
	if innerAngle > 1e-4 && innerAngle < outerAngle-1e-4 {
		innerR := rangeDist * float32(math.Tan(float64(innerAngle)))
		if finite(innerR) && innerR > 0 {
			dd.addCircle(endCenter, u, v, innerR, defaultHelperSegs, color)
			dd.Line(origin, endCenter.Add(u.Scale(innerR)), color)
			dd.Line(origin, endCenter.Sub(u.Scale(innerR)), color)
			dd.Line(origin, endCenter.Add(v.Scale(innerR)), color)
			dd.Line(origin, endCenter.Sub(v.Scale(innerR)), color)
		}
	}
}

// PointLight appends a core octahedron marker at origin and three orthogonal
// range circles of radius radius. Non-positive or non-finite inputs emit no
// segments.
func (dd *DebugDraw) PointLight(origin math3d.Vec3, radius float32, color core.Color) {
	if !finite3(origin) || !finite(radius) || radius <= 0 {
		return
	}
	if !finite(origin.X+radius) || !finite(origin.Y+radius) || !finite(origin.Z+radius) {
		return
	}
	coreR := radius * 0.12
	if coreR > 0.25 {
		coreR = 0.25
	}
	dd.addOctahedron(origin, coreR, color)
	dd.Sphere(origin, radius, color, defaultHelperSegs)
}

// RectAreaLight appends a rectangular emitter frame of width along right and
// height along up centered at origin, an inner diagonal cross, and an emission
// normal arrow along up x right (matching [AreaLight]'s right-handed local -Z
// emission convention). Degenerate, collinear, or non-finite inputs emit no
// segments.
func (dd *DebugDraw) RectAreaLight(origin, right, up math3d.Vec3, width, height float32, color core.Color) {
	if !finite3(origin) || !finite(width) || !finite(height) || width <= 0 || height <= 0 {
		return
	}
	r, okR := safeNorm(right)
	upN, okU := safeNorm(up)
	if !okR || !okU {
		return
	}
	// Scale-invariant Gram-Schmidt orthogonalization against unit r.
	uOrtho := upN.Sub(r.Scale(upN.Dot(r)))
	if uOrtho.LenSq() < 1e-10 {
		return
	}
	u, ok := safeNorm(uOrtho)
	if !ok {
		return
	}
	emitDir, ok := safeNorm(u.Cross(r))
	if !ok {
		return
	}

	rh := r.Scale(width * 0.5)
	uh := u.Scale(height * 0.5)
	c0 := origin.Sub(rh).Sub(uh)
	c1 := origin.Add(rh).Sub(uh)
	c2 := origin.Add(rh).Add(uh)
	c3 := origin.Sub(rh).Add(uh)
	if !finite3(c0) || !finite3(c1) || !finite3(c2) || !finite3(c3) {
		return
	}

	dd.Line(c0, c1, color)
	dd.Line(c1, c2, color)
	dd.Line(c2, c3, color)
	dd.Line(c3, c0, color)
	// Inner cross.
	dd.Line(c0, c2, color)
	dd.Line(c1, c3, color)

	arrowLen := min(width, height) * 0.75
	dd.Arrow(origin, emitDir, arrowLen, arrowLen*0.25, arrowLen*0.1, color)
}

// ReflectionProbe appends the parallax AABB box [boxMin, boxMax], a capture
// origin octahedron and cross marker at center, and diagonal tie lines from
// center to boxMin and boxMax. Invalid, inverted, or non-finite inputs emit no
// segments.
func (dd *DebugDraw) ReflectionProbe(center, boxMin, boxMax math3d.Vec3, color core.Color) {
	if !finite3(center) || !finite3(boxMin) || !finite3(boxMax) {
		return
	}
	if boxMin.X > boxMax.X || boxMin.Y > boxMax.Y || boxMin.Z > boxMax.Z {
		return
	}
	box := math3d.AABB{Min: boxMin, Max: boxMax}
	dd.AABB(box, color)

	diag := boxMax.Sub(boxMin).Len()
	marker := float32(0.2)
	if finite(diag) && diag > 0 {
		marker = math3d.Clamp(diag*0.04, 0.05, 0.5)
	}
	dd.addOctahedron(center, marker, color)
	dd.Line(center.Add(math3d.Vec3{X: -marker}), center.Add(math3d.Vec3{X: marker}), color)
	dd.Line(center.Add(math3d.Vec3{Y: -marker}), center.Add(math3d.Vec3{Y: marker}), color)
	dd.Line(center.Add(math3d.Vec3{Z: -marker}), center.Add(math3d.Vec3{Z: marker}), color)

	// Tie lines showing capture origin relative to parallax box extents.
	dd.Line(center, boxMin, color)
	dd.Line(center, boxMax, color)
}

// CameraFrustum appends the wireframe frustum derived from invViewProj with
// distinct near-plane emphasis and a camera-up triangle indicator above the
// near plane. It handles both perspective and orthographic projections in both
// standard [0, 1] and reversed [1, 0] depth conventions automatically; singular
// or non-finite matrices emit no segments.
func (dd *DebugDraw) CameraFrustum(invViewProj math3d.Mat4, color core.Color) {
	if !finiteMat4(invViewProj) {
		return
	}
	det := invViewProj.Det()
	if !finite(det) || math.Abs(float64(det)) < 1e-12 {
		return
	}
	ndc := [8]math3d.Vec3{
		{X: -1, Y: -1, Z: 0}, {X: 1, Y: -1, Z: 0}, {X: 1, Y: 1, Z: 0}, {X: -1, Y: 1, Z: 0},
		{X: -1, Y: -1, Z: 1}, {X: 1, Y: -1, Z: 1}, {X: 1, Y: 1, Z: 1}, {X: -1, Y: 1, Z: 1},
	}
	var c [8]math3d.Vec3
	for i, p := range ndc {
		h := invViewProj.MulVec4(p.Vec4(1))
		if !finite(h.W) || math.Abs(float64(h.W)) < 1e-7 {
			return
		}
		invW := 1 / h.W
		pt := math3d.Vec3{X: h.X * invW, Y: h.Y * invW, Z: h.Z * invW}
		if !finite3(pt) {
			return
		}
		c[i] = pt
	}

	// Detect near vs far plane from right-handed frustum orientation:
	// right x up points along camera +Z (backward), so z0 -> z1 has negative
	// dot with right x up for forward-Z (z=0 near) and positive dot for
	// reversed-Z (z=1 near), exact for both perspective and orthographic cameras.
	right := c[1].Sub(c[0])
	up := c[3].Sub(c[0])
	z0Center := c[0].Add(c[2]).Scale(0.5)
	z1Center := c[4].Add(c[6]).Scale(0.5)
	depthVec := z1Center.Sub(z0Center)
	if right.LenSq() < 1e-12 || up.LenSq() < 1e-12 || depthVec.LenSq() < 1e-12 {
		return
	}
	nearStart, farStart := 0, 4
	if right.Cross(up).Dot(depthVec) > 0 {
		nearStart, farStart = 4, 0
	}
	n0, n1, n2, n3 := c[nearStart], c[nearStart+1], c[nearStart+2], c[nearStart+3]
	f0, f1, f2, f3 := c[farStart], c[farStart+1], c[farStart+2], c[farStart+3]

	// Emphasized near plane edges.
	nearWidth := dd.defaultWidth() * 1.5
	dd.LineWidth(n0, n1, color, nearWidth)
	dd.LineWidth(n1, n2, color, nearWidth)
	dd.LineWidth(n2, n3, color, nearWidth)
	dd.LineWidth(n3, n0, color, nearWidth)

	// Far plane edges.
	dd.Line(f0, f1, color)
	dd.Line(f1, f2, color)
	dd.Line(f2, f3, color)
	dd.Line(f3, f0, color)

	// Connecting side edges.
	dd.Line(n0, f0, color)
	dd.Line(n1, f1, color)
	dd.Line(n2, f2, color)
	dd.Line(n3, f3, color)

	// Camera up-triangle above the near plane's top edge (n3 -> n2).
	topEdge := n2.Sub(n3)
	upEdge := n3.Sub(n0)
	midTop := n3.Add(n2).Scale(0.5)
	halfTri := topEdge.Scale(0.25)
	apex := midTop.Add(upEdge.Scale(0.45))
	triL := midTop.Sub(halfTri)
	triR := midTop.Add(halfTri)
	dd.LineWidth(triL, triR, color, nearWidth)
	dd.LineWidth(triR, apex, color, nearWidth)
	dd.LineWidth(apex, triL, color, nearWidth)
}

// Skeleton appends bone octahedra (parent -> child) and joint cross ticks for
// every finite joint in worldJointMatrices. Parents outside
// [0, len(worldJointMatrices)), negative indices, self-referential parents,
// missing parent entries, coincident joints, and non-finite matrices are
// handled safely without allocations or NaNs.
func (dd *DebugDraw) Skeleton(worldJointMatrices []math3d.Mat4, parents []int, color core.Color) {
	n := len(worldJointMatrices)
	if n == 0 {
		return
	}

	// Compute a fallback joint tick size from the mean valid bone length.
	var boneLenSum float32
	var boneCount int
	for i := range n {
		if i >= len(parents) {
			break
		}
		p := parents[i]
		if p < 0 || p >= n || p == i {
			continue
		}
		if !finiteMat4(worldJointMatrices[i]) || !finiteMat4(worldJointMatrices[p]) {
			continue
		}
		childPos := math3d.Vec3{X: worldJointMatrices[i][12], Y: worldJointMatrices[i][13], Z: worldJointMatrices[i][14]}
		parentPos := math3d.Vec3{X: worldJointMatrices[p][12], Y: worldJointMatrices[p][13], Z: worldJointMatrices[p][14]}
		bl := childPos.Dist(parentPos)
		if finite(bl) && bl > 1e-5 {
			boneLenSum += bl
			boneCount++
		}
	}
	tickScale := float32(0.05)
	if boneCount > 0 {
		tickScale = math3d.Clamp((boneLenSum/float32(boneCount))*0.08, 0.01, 0.25)
	}

	for i := range n {
		m := worldJointMatrices[i]
		if !finiteMat4(m) {
			continue
		}
		pos := math3d.Vec3{X: m[12], Y: m[13], Z: m[14]}

		// Joint cross tick along the joint's local axes (falling back to world axes if degenerate).
		ax, okX := safeNorm(math3d.Vec3{X: m[0], Y: m[1], Z: m[2]})
		if !okX {
			ax = math3d.Vec3UnitX()
		}
		ay, okY := safeNorm(math3d.Vec3{X: m[4], Y: m[5], Z: m[6]})
		if !okY {
			ay = math3d.Vec3UnitY()
		}
		az, okZ := safeNorm(math3d.Vec3{X: m[8], Y: m[9], Z: m[10]})
		if !okZ {
			az = math3d.Vec3UnitZ()
		}
		dd.Line(pos.Sub(ax.Scale(tickScale)), pos.Add(ax.Scale(tickScale)), color)
		dd.Line(pos.Sub(ay.Scale(tickScale)), pos.Add(ay.Scale(tickScale)), color)
		dd.Line(pos.Sub(az.Scale(tickScale)), pos.Add(az.Scale(tickScale)), color)

		if i >= len(parents) {
			continue
		}
		p := parents[i]
		if p < 0 || p >= n || p == i {
			continue
		}
		pm := worldJointMatrices[p]
		if !finiteMat4(pm) {
			continue
		}
		parentPos := math3d.Vec3{X: pm[12], Y: pm[13], Z: pm[14]}
		boneVec := pos.Sub(parentPos)
		dir, ok := safeNorm(boneVec)
		boneLen := boneVec.Len()
		if !ok || !finite(boneLen) || boneLen <= 1e-5 {
			continue
		}

		// Tapered bone octahedron: wider shoulder near parent, tapering to child.
		u, v := orthonormalBasisFromDir(dir)
		shoulder := parentPos.Add(dir.Scale(boneLen * 0.2))
		halfW := boneLen * 0.08
		s0 := shoulder.Add(u.Scale(halfW))
		s1 := shoulder.Add(v.Scale(halfW))
		s2 := shoulder.Sub(u.Scale(halfW))
		s3 := shoulder.Sub(v.Scale(halfW))

		dd.Line(parentPos, s0, color)
		dd.Line(parentPos, s1, color)
		dd.Line(parentPos, s2, color)
		dd.Line(parentPos, s3, color)

		dd.Line(s0, s1, color)
		dd.Line(s1, s2, color)
		dd.Line(s2, s3, color)
		dd.Line(s3, s0, color)

		dd.Line(s0, pos, color)
		dd.Line(s1, pos, color)
		dd.Line(s2, pos, color)
		dd.Line(s3, pos, color)
	}
}

// SkeletonFrom draws a skeleton from any [SkeletonSource] (nil is a no-op).
func (dd *DebugDraw) SkeletonFrom(src SkeletonSource, color core.Color) {
	if src == nil {
		return
	}
	dd.Skeleton(src.WorldJointMatrices(), src.JointParents(), color)
}

// VertexNormals appends a world-space normal indicator segment of length length
// at every valid vertex of mesh. Positions are transformed by worldMat and
// normals by the inverse-transpose upper-3x3 normal matrix so non-uniform scale
// preserves surface perpendicularity. Empty meshes, singular or non-finite
// matrices, and degenerate normals are handled safely.
func (dd *DebugDraw) VertexNormals(mesh Mesh, worldMat math3d.Mat4, length float32, color core.Color) {
	n := min(len(mesh.Positions), len(mesh.Normals))
	if n == 0 || !finite(length) || length <= 0 || !finiteMat4(worldMat) {
		return
	}
	normalMat, ok := math3d.NormalMatrix(worldMat)
	if !ok || !finiteMat3(normalMat) {
		return
	}
	for i := range n {
		p := mesh.Positions[i]
		nrm := mesh.Normals[i]
		if !finite3(p) || !finite3(nrm) {
			continue
		}
		wp := worldMat.TransformPoint(p)
		wn, ok := safeNorm(normalMat.MulVec3(nrm))
		if !finite3(wp) || !ok {
			continue
		}
		end := wp.Add(wn.Scale(length))
		if !finite3(end) {
			continue
		}
		dd.Line(wp, end, color)
	}
}

// VertexTangents appends a world-space tangent indicator segment of length
// length at every valid vertex of mesh. Positions are transformed by worldMat
// and tangent XYZ directions by the upper-3x3 of worldMat. Empty meshes,
// non-finite matrices, and degenerate tangents are handled safely.
func (dd *DebugDraw) VertexTangents(mesh Mesh, worldMat math3d.Mat4, length float32, color core.Color) {
	n := min(len(mesh.Positions), len(mesh.Tangents))
	if n == 0 || !finite(length) || length <= 0 || !finiteMat4(worldMat) {
		return
	}
	upper := worldMat.Mat3()
	for i := range n {
		p := mesh.Positions[i]
		t := mesh.Tangents[i]
		if !finite3(p) || !finite(t.X) || !finite(t.Y) || !finite(t.Z) {
			continue
		}
		wp := worldMat.TransformPoint(p)
		wt, ok := safeNorm(upper.MulVec3(math3d.Vec3{X: t.X, Y: t.Y, Z: t.Z}))
		if !finite3(wp) || !ok {
			continue
		}
		end := wp.Add(wt.Scale(length))
		if !finite3(end) {
			continue
		}
		dd.Line(wp, end, color)
	}
}

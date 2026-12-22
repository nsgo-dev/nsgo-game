package math3d

import "math"

func finite32(v float32) bool {
	return !math.IsNaN(float64(v)) && !math.IsInf(float64(v), 0)
}

func finite64(v float64) bool {
	return !math.IsNaN(v) && !math.IsInf(v, 0)
}

// ReflectionMatrix returns the 4x4 Householder reflection matrix across plane
// (satisfying plane.Normal · p + plane.D = 0).
//
// The returned matrix is an involution (R * R == I) with determinant -1 that
// fixes every point on plane and reflects every point at signed distance +h to
// signed distance -h. plane.Normal is normalized internally; if plane has a
// zero-length normal or any non-finite component, Mat4Identity is returned.
func ReflectionMatrix(plane Plane) Mat4 {
	nx, ny, nz, d := float64(plane.Normal.X), float64(plane.Normal.Y), float64(plane.Normal.Z), float64(plane.D)
	if !finite64(nx) || !finite64(ny) || !finite64(nz) || !finite64(d) {
		return Mat4Identity()
	}
	lenSq := nx*nx + ny*ny + nz*nz
	if lenSq == 0 || !finite64(lenSq) {
		return Mat4Identity()
	}
	invLen := 1.0 / math.Sqrt(lenSq)
	nx *= invLen
	ny *= invLen
	nz *= invLen
	d *= invLen

	tx := -2.0 * d * nx
	ty := -2.0 * d * ny
	tz := -2.0 * d * nz
	tx32, ty32, tz32 := float32(tx), float32(ty), float32(tz)
	if !finite64(tx) || !finite64(ty) || !finite64(tz) || !finite32(tx32) || !finite32(ty32) || !finite32(tz32) {
		return Mat4Identity()
	}

	return Mat4{
		// Column 0
		float32(1.0 - 2.0*nx*nx),
		float32(-2.0 * ny * nx),
		float32(-2.0 * nz * nx),
		0,
		// Column 1
		float32(-2.0 * nx * ny),
		float32(1.0 - 2.0*ny*ny),
		float32(-2.0 * nz * ny),
		0,
		// Column 2
		float32(-2.0 * nx * nz),
		float32(-2.0 * ny * nz),
		float32(1.0 - 2.0*nz*nz),
		0,
		// Column 3
		tx32,
		ty32,
		tz32,
		1,
	}
}

func sign64(v float64) float64 {
	if v > 0 {
		return 1
	}
	if v < 0 {
		return -1
	}
	return 0
}

func mat4Inverse64(m Mat4) ([16]float64, bool) {
	a00, a10, a20, a30 := float64(m[0]), float64(m[1]), float64(m[2]), float64(m[3])
	a01, a11, a21, a31 := float64(m[4]), float64(m[5]), float64(m[6]), float64(m[7])
	a02, a12, a22, a32 := float64(m[8]), float64(m[9]), float64(m[10]), float64(m[11])
	a03, a13, a23, a33 := float64(m[12]), float64(m[13]), float64(m[14]), float64(m[15])

	s0 := a00*a11 - a01*a10
	s1 := a00*a12 - a02*a10
	s2 := a00*a13 - a03*a10
	s3 := a01*a12 - a02*a11
	s4 := a01*a13 - a03*a11
	s5 := a02*a13 - a03*a12

	c5 := a22*a33 - a23*a32
	c4 := a21*a33 - a23*a31
	c3 := a21*a32 - a22*a31
	c2 := a20*a33 - a23*a30
	c1 := a20*a32 - a22*a30
	c0 := a20*a31 - a21*a30

	det := s0*c5 - s1*c4 + s2*c3 + s3*c2 - s4*c1 + s5*c0
	if det == 0 || !finite64(det) {
		return [16]float64{}, false
	}
	invDet := 1.0 / det
	if !finite64(invDet) {
		return [16]float64{}, false
	}

	return [16]float64{
		// Column 0
		(a11*c5 - a12*c4 + a13*c3) * invDet,
		(-a10*c5 + a12*c2 - a13*c1) * invDet,
		(a10*c4 - a11*c2 + a13*c0) * invDet,
		(-a10*c3 + a11*c1 - a12*c0) * invDet,
		// Column 1
		(-a01*c5 + a02*c4 - a03*c3) * invDet,
		(a00*c5 - a02*c2 + a03*c1) * invDet,
		(-a00*c4 + a01*c2 - a03*c0) * invDet,
		(a00*c3 - a01*c1 + a02*c0) * invDet,
		// Column 2
		(a31*s5 - a32*s4 + a33*s3) * invDet,
		(-a30*s5 + a32*s2 - a33*s1) * invDet,
		(a30*s4 - a31*s2 + a33*s0) * invDet,
		(-a30*s3 + a31*s1 - a32*s0) * invDet,
		// Column 3
		(-a21*s5 + a22*s4 - a23*s3) * invDet,
		(a20*s5 - a22*s2 + a23*s1) * invDet,
		(-a20*s4 + a21*s2 - a23*s0) * invDet,
		(a20*s3 - a21*s1 + a22*s0) * invDet,
	}, true
}

// ObliqueProjection returns a copy of proj whose near clip plane is replaced by
// clipPlaneView using Eric Lengyel's oblique frustum method adapted for
// zero-to-one [0, 1] NDC depth (WebGPU, Metal, Vulkan, Direct3D).
//
// clipPlaneView is a plane in camera view space (cx, cy, cz, cw) oriented so
// that visible geometry lies on the positive side (clipPlaneView · p_view > 0)
// and clipped geometry lies on the negative side (clipPlaneView · p_view < 0).
//
// When reversedZ is false (standard-Z [0, 1], near -> 0, far -> 1), points on
// clipPlaneView map to NDC z = 0, visible points map to (0, 1], and points
// behind clipPlaneView map to NDC z < 0 (clipped). When reversedZ is true
// (reversed-Z [1, 0], near -> 1, far -> 0, including finite and infinite far
// planes), points on clipPlaneView map to NDC z = 1, visible points map to
// [0, 1), and points behind clipPlaneView map to NDC z > 1 (clipped).
//
// Works for perspective (symmetric, off-center, finite, and infinite reversed-Z)
// and orthographic projections. If proj is singular or non-finite, clipPlaneView
// is degenerate/non-finite/grazing, or the entire frustum lies behind the plane,
// proj is returned unchanged.
func ObliqueProjection(proj Mat4, clipPlaneView Vec4, reversedZ bool) Mat4 {
	for _, v := range proj {
		if !finite32(v) {
			return proj
		}
	}
	cx, cy, cz, cw := float64(clipPlaneView.X), float64(clipPlaneView.Y), float64(clipPlaneView.Z), float64(clipPlaneView.W)
	if !finite64(cx) || !finite64(cy) || !finite64(cz) || !finite64(cw) {
		return proj
	}
	nLenSq := cx*cx + cy*cy + cz*cz
	if nLenSq <= 1e-12 || !finite64(nLenSq) {
		return proj
	}
	// Normalize clipPlaneView for consistent scale-independent tolerances.
	invN := 1.0 / math.Sqrt(nLenSq)
	cx *= invN
	cy *= invN
	cz *= invN
	cw *= invN

	invP, ok := mat4Inverse64(proj)
	if !ok {
		return proj
	}

	// Transform the plane to clip space: cNDC = (proj^-1)^T * C.
	// Component i is dot(col_i(invP), C), giving C · (invP * p_clip) = cNDC · p_clip.
	cNDCx := invP[0]*cx + invP[1]*cy + invP[2]*cz + invP[3]*cw
	cNDCy := invP[4]*cx + invP[5]*cy + invP[6]*cz + invP[7]*cw
	cNDCz := invP[8]*cx + invP[9]*cy + invP[10]*cz + invP[11]*cw
	cNDCw := invP[12]*cx + invP[13]*cy + invP[14]*cz + invP[15]*cw
	if !finite64(cNDCx) || !finite64(cNDCy) || !finite64(cNDCz) || !finite64(cNDCw) {
		return proj
	}

	// Enforce strict depth-axis orientation matching reversedZ so replacing row 2
	// never inverts the depth axis (e.g., perspective camera on the visible side
	// with cw > 0 or orthographic plane facing away from the far plane).
	// For standard-Z [0, 1], near-to-far increases C·P/w (cNDCz > 0 -> qzClip = 1).
	// For reversed-Z [1, 0], near-to-far decreases z_ndc while increasing C·P/w (cNDCz < 0 -> qzClip = 0).
	if (!reversedZ && cNDCz <= 1e-12) || (reversedZ && cNDCz >= -1e-12) {
		return proj
	}
	qxClip := sign64(cNDCx)
	qyClip := sign64(cNDCy)
	qzClip := 1.0
	if reversedZ {
		qzClip = 0.0
	}

	// Compute Q = invP * Q_clip in view space.
	qx := invP[0]*qxClip + invP[4]*qyClip + invP[8]*qzClip + invP[12]
	qy := invP[1]*qxClip + invP[5]*qyClip + invP[9]*qzClip + invP[13]
	qz := invP[2]*qxClip + invP[6]*qyClip + invP[10]*qzClip + invP[14]
	qw := invP[3]*qxClip + invP[7]*qyClip + invP[11]*qzClip + invP[15]

	cDotQ := cx*qx + cy*qy + cz*qz + cw*qw
	m3DotQ := float64(proj[3])*qx + float64(proj[7])*qy + float64(proj[11])*qz + float64(proj[15])*qw
	if !finite64(cDotQ) || !finite64(m3DotQ) || cDotQ <= 1e-6 || m3DotQ <= 1e-6 {
		return proj
	}

	scale := m3DotQ / cDotQ
	if !finite64(scale) || scale <= 0 {
		return proj
	}

	out := proj
	if reversedZ {
		// Reversed-Z [1, 0]: row2' = row3 - scale * C
		//   C · P == 0 => z_clip = w_clip => z_ndc = 1 (near clip)
		//   C · P <  0 => z_clip > w_clip => z_ndc > 1 (clipped)
		//   P == Q     => z_clip = 0      => z_ndc = 0 (far bound)
		out[2] = float32(float64(proj[3]) - scale*cx)
		out[6] = float32(float64(proj[7]) - scale*cy)
		out[10] = float32(float64(proj[11]) - scale*cz)
		out[14] = float32(float64(proj[15]) - scale*cw)
	} else {
		// Standard-Z [0, 1]: row2' = scale * C
		//   C · P == 0 => z_clip = 0      => z_ndc = 0 (near clip)
		//   C · P <  0 => z_clip < 0      => z_ndc < 0 (clipped)
		//   P == Q     => z_clip = w_clip => z_ndc = 1 (far bound)
		out[2] = float32(scale * cx)
		out[6] = float32(scale * cy)
		out[10] = float32(scale * cz)
		out[14] = float32(scale * cw)
	}

	// Reject non-finite or singular oblique matrices (e.g., plane passing through eye).
	for _, v := range out {
		if !finite32(v) {
			return proj
		}
	}
	if _, invertible := mat4Inverse64(out); !invertible {
		return proj
	}
	return out
}

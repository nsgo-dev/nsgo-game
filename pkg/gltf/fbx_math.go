package gltf

import (
	"errors"
	"fmt"
	"math"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
)

// fbxCoordSystem holds the linear change-of-basis and unit scale factor from
// an FBX file's GlobalSettings into glTF right-handed Y-up meters.
//
// A point p_fbx maps to glTF space as:
//
//	p_gltf = meterScale * (basis * p_fbx)
//
// where basis is a 3x3 signed permutation matrix (rows are Coord, Up, Front).
// Because basis is orthogonal (basis^-1 = basis^T), any node transform M_fbx
// conjugates cleanly as M_gltf = G * M_fbx * G^-1, preserving pure TRS
// structure:
//
//	t_gltf = meterScale * (basis * t_fbx)
//	R_gltf = basis * R_fbx * basis^T     (always proper rotation, det = +1)
//	s_gltf = |basis| * s_fbx
type fbxCoordSystem struct {
	basis      [9]float64 // row-major 3x3: row i maps FBX -> glTF axis i
	meterScale float64
	det        float64 // +1 right-handed, -1 left-handed (requires winding flip)
	perm       [3]int  // which FBX axis (0,1,2) maps to glTF axis (0=X,1=Y,2=Z)
	sign       [3]float64
}

func defaultFBXCoordSystem() fbxCoordSystem {
	return fbxCoordSystem{
		basis:      [9]float64{1, 0, 0, 0, 1, 0, 0, 0, 1},
		meterScale: 0.01, // FBX default UnitScaleFactor = 1.0 (centimeters) -> 0.01 m
		det:        1,
		perm:       [3]int{0, 1, 2},
		sign:       [3]float64{1, 1, 1},
	}
}

// buildFBXCoordSystem builds the FBX->glTF coordinate conversion from
// GlobalSettings axes and UnitScaleFactor (centimeters per FBX unit).
func buildFBXCoordSystem(upAxis, upSign, frontAxis, frontSign, coordAxis, coordSign int, unitScaleFactor float64) (fbxCoordSystem, error) {
	if math.IsNaN(unitScaleFactor) || math.IsInf(unitScaleFactor, 0) || unitScaleFactor <= 0 {
		return fbxCoordSystem{}, fmt.Errorf("invalid UnitScaleFactor %v", unitScaleFactor)
	}
	if upSign != 1 && upSign != -1 {
		return fbxCoordSystem{}, fmt.Errorf("invalid UpAxisSign %d", upSign)
	}
	if frontSign != 1 && frontSign != -1 {
		return fbxCoordSystem{}, fmt.Errorf("invalid FrontAxisSign %d", frontSign)
	}
	if coordSign != 1 && coordSign != -1 {
		return fbxCoordSystem{}, fmt.Errorf("invalid CoordAxisSign %d", coordSign)
	}
	if upAxis < 0 || upAxis > 2 || frontAxis < 0 || frontAxis > 2 || coordAxis < 0 || coordAxis > 2 {
		return fbxCoordSystem{}, fmt.Errorf("axis index out of range [0,2]: up=%d front=%d coord=%d", upAxis, frontAxis, coordAxis)
	}
	if upAxis == frontAxis || upAxis == coordAxis || frontAxis == coordAxis {
		return fbxCoordSystem{}, fmt.Errorf("GlobalSettings axes are not mutually orthogonal: up=%d front=%d coord=%d", upAxis, frontAxis, coordAxis)
	}

	var cs fbxCoordSystem
	cs.meterScale = unitScaleFactor * 0.01
	// glTF X <- coordAxis * coordSign, Y <- upAxis * upSign, Z <- frontAxis * frontSign.
	cs.perm = [3]int{coordAxis, upAxis, frontAxis}
	cs.sign = [3]float64{float64(coordSign), float64(upSign), float64(frontSign)}
	for row := range 3 {
		cs.basis[row*3+cs.perm[row]] = cs.sign[row]
	}
	b := cs.basis
	cs.det = b[0]*(b[4]*b[8]-b[5]*b[7]) - b[1]*(b[3]*b[8]-b[5]*b[6]) + b[2]*(b[3]*b[7]-b[4]*b[6])
	if math.Abs(cs.det) < 0.5 {
		return fbxCoordSystem{}, errors.New("GlobalSettings axis basis is singular")
	}
	return cs, nil
}

// transformVec applies meterScale * (basis * v).
func (cs fbxCoordSystem) transformPoint(v [3]float64) [3]float64 {
	return [3]float64{
		cs.meterScale * cs.sign[0] * v[cs.perm[0]],
		cs.meterScale * cs.sign[1] * v[cs.perm[1]],
		cs.meterScale * cs.sign[2] * v[cs.perm[2]],
	}
}

// transformScale maps an FBX local scale vector under basis * diag(s) * basis^T.
func (cs fbxCoordSystem) transformScale(s [3]float64) [3]float64 {
	return [3]float64{
		s[cs.perm[0]],
		s[cs.perm[1]],
		s[cs.perm[2]],
	}
}

// mat4f64 is a column-major 4x4 float64 matrix (col*4 + row), matching math3d.Mat4.
type mat4f64 [16]float64

func mat4f64Identity() mat4f64 {
	return mat4f64{
		1, 0, 0, 0,
		0, 1, 0, 0,
		0, 0, 1, 0,
		0, 0, 0, 1,
	}
}

func mat4f64Translation(t [3]float64) mat4f64 {
	m := mat4f64Identity()
	m[12], m[13], m[14] = t[0], t[1], t[2]
	return m
}

func mat4f64Scale(s [3]float64) mat4f64 {
	return mat4f64{
		s[0], 0, 0, 0,
		0, s[1], 0, 0,
		0, 0, s[2], 0,
		0, 0, 0, 1,
	}
}

func (m mat4f64) mul(b mat4f64) mat4f64 {
	var out mat4f64
	for c := range 4 {
		b0, b1, b2, b3 := b[c*4], b[c*4+1], b[c*4+2], b[c*4+3]
		out[c*4+0] = m[0]*b0 + m[4]*b1 + m[8]*b2 + m[12]*b3
		out[c*4+1] = m[1]*b0 + m[5]*b1 + m[9]*b2 + m[13]*b3
		out[c*4+2] = m[2]*b0 + m[6]*b1 + m[10]*b2 + m[14]*b3
		out[c*4+3] = m[3]*b0 + m[7]*b1 + m[11]*b2 + m[15]*b3
	}
	return out
}

func (m mat4f64) transformPoint(p [3]float64) [3]float64 {
	return [3]float64{
		m[0]*p[0] + m[4]*p[1] + m[8]*p[2] + m[12],
		m[1]*p[0] + m[5]*p[1] + m[9]*p[2] + m[13],
		m[2]*p[0] + m[6]*p[1] + m[10]*p[2] + m[14],
	}
}

func (m mat4f64) transformDir(d [3]float64) [3]float64 {
	return [3]float64{
		m[0]*d[0] + m[4]*d[1] + m[8]*d[2],
		m[1]*d[0] + m[5]*d[1] + m[9]*d[2],
		m[2]*d[0] + m[6]*d[1] + m[10]*d[2],
	}
}

func (m mat4f64) det3() float64 {
	a00, a10, a20 := m[0], m[1], m[2]
	a01, a11, a21 := m[4], m[5], m[6]
	a02, a12, a22 := m[8], m[9], m[10]
	return a00*(a11*a22-a12*a21) - a01*(a10*a22-a12*a20) + a02*(a10*a21-a11*a20)
}

// normalMat3 computes the inverse-transpose of the upper-left 3x3 of m (column-major).
func (m mat4f64) normalMat3() ([9]float64, bool) {
	a00, a10, a20 := m[0], m[1], m[2]
	a01, a11, a21 := m[4], m[5], m[6]
	a02, a12, a22 := m[8], m[9], m[10]

	c00 := a11*a22 - a12*a21
	c01 := -(a10*a22 - a12*a20)
	c02 := a10*a21 - a11*a20

	det := a00*c00 + a01*c01 + a02*c02
	if math.Abs(det) < 1e-18 || math.IsNaN(det) || math.IsInf(det, 0) {
		return [9]float64{}, false
	}

	c10 := -(a01*a22 - a02*a21)
	c11 := a00*a22 - a02*a20
	c12 := -(a00*a21 - a01*a20)

	c20 := a01*a12 - a02*a11
	c21 := -(a00*a12 - a02*a10)
	c22 := a00*a11 - a01*a10

	invDet := 1.0 / det
	// Transpose of inverse = cofactor matrix / det (column-major).
	return [9]float64{
		c00 * invDet, c10 * invDet, c20 * invDet,
		c01 * invDet, c11 * invDet, c21 * invDet,
		c02 * invDet, c12 * invDet, c22 * invDet,
	}, true
}

func mulMat3f64Vec(m [9]float64, v [3]float64) [3]float64 {
	return [3]float64{
		m[0]*v[0] + m[3]*v[1] + m[6]*v[2],
		m[1]*v[0] + m[4]*v[1] + m[7]*v[2],
		m[2]*v[0] + m[5]*v[1] + m[8]*v[2],
	}
}

func (m mat4f64) inverse() (mat4f64, bool) {
	a00, a10, a20, a30 := m[0], m[1], m[2], m[3]
	a01, a11, a21, a31 := m[4], m[5], m[6], m[7]
	a02, a12, a22, a32 := m[8], m[9], m[10], m[11]
	a03, a13, a23, a33 := m[12], m[13], m[14], m[15]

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
	if math.Abs(det) < 1e-18 || math.IsNaN(det) || math.IsInf(det, 0) {
		return mat4f64{}, false
	}
	inv := 1.0 / det
	return mat4f64{
		(a11*c5 - a12*c4 + a13*c3) * inv,
		(-a10*c5 + a12*c2 - a13*c1) * inv,
		(a10*c4 - a11*c2 + a13*c0) * inv,
		(-a10*c3 + a11*c1 - a12*c0) * inv,

		(-a01*c5 + a02*c4 - a03*c3) * inv,
		(a00*c5 - a02*c2 + a03*c1) * inv,
		(-a00*c4 + a01*c2 - a03*c0) * inv,
		(a00*c3 - a01*c1 + a02*c0) * inv,

		(a31*s5 - a32*s4 + a33*s3) * inv,
		(-a30*s5 + a32*s2 - a33*s1) * inv,
		(a30*s4 - a31*s2 + a33*s0) * inv,
		(-a30*s3 + a31*s1 - a32*s0) * inv,

		(-a21*s5 + a22*s4 - a23*s3) * inv,
		(a20*s5 - a22*s2 + a23*s1) * inv,
		(-a20*s4 + a21*s2 - a23*s0) * inv,
		(a20*s3 - a21*s1 + a22*s0) * inv,
	}, true
}

func (m mat4f64) toMat4() (math3d.Mat4, error) {
	var out math3d.Mat4
	for i := range 16 {
		v := float32(m[i])
		if !finite32(v) {
			return math3d.Mat4{}, fmt.Errorf("non-finite matrix element %d (%v)", i, m[i])
		}
		out[i] = v
	}
	return out, nil
}

func (cs fbxCoordSystem) matrixG() mat4f64 {
	var m mat4f64
	// Column-major: element at (row, col) is at col*4 + row.
	for row := range 3 {
		col := cs.perm[row]
		m[col*4+row] = cs.meterScale * cs.sign[row]
	}
	m[15] = 1
	return m
}

// matrixB returns the unit-scale 4x4 signed permutation basis matrix (without meterScale).
func (cs fbxCoordSystem) matrixB() mat4f64 {
	var m mat4f64
	for row := range 3 {
		col := cs.perm[row]
		m[col*4+row] = cs.sign[row]
	}
	m[15] = 1
	return m
}

// basisMat3ColMajor returns the orthogonal 3x3 signed permutation basis B in column-major order.
func (cs fbxCoordSystem) basisMat3ColMajor() [9]float64 {
	var m [9]float64
	for row := range 3 {
		col := cs.perm[row]
		m[col*3+row] = cs.sign[row]
	}
	return m
}

func (cs fbxCoordSystem) matrixGInv() mat4f64 {
	var m mat4f64
	invScale := 1.0 / cs.meterScale
	for row := range 3 {
		col := cs.perm[row]
		// Transpose of signed permutation * (1/meterScale).
		m[row*4+col] = invScale * cs.sign[row]
	}
	m[15] = 1
	return m
}

// conjugateMatrix returns G * m * G^-1 in float64 precision.
func (cs fbxCoordSystem) conjugateMatrix(m mat4f64) mat4f64 {
	return cs.matrixG().mul(m).mul(cs.matrixGInv())
}

// quatf64 is a unit quaternion in float64 precision (X, Y, Z, W).
type quatf64 struct {
	x, y, z, w float64
}

func quatf64Identity() quatf64 { return quatf64{0, 0, 0, 1} }

func quatf64AxisX(rad float64) quatf64 {
	s, c := math.Sincos(rad * 0.5)
	return quatf64{s, 0, 0, c}
}

func quatf64AxisY(rad float64) quatf64 {
	s, c := math.Sincos(rad * 0.5)
	return quatf64{0, s, 0, c}
}

func quatf64AxisZ(rad float64) quatf64 {
	s, c := math.Sincos(rad * 0.5)
	return quatf64{0, 0, s, c}
}

func (q quatf64) mul(b quatf64) quatf64 {
	return quatf64{
		x: q.w*b.x + q.x*b.w + q.y*b.z - q.z*b.y,
		y: q.w*b.y - q.x*b.z + q.y*b.w + q.z*b.x,
		z: q.w*b.z + q.x*b.y - q.y*b.x + q.z*b.w,
		w: q.w*b.w - q.x*b.x - q.y*b.y - q.z*b.z,
	}
}

func (q quatf64) conjugate() quatf64 {
	return quatf64{-q.x, -q.y, -q.z, q.w}
}

func (q quatf64) norm() quatf64 {
	l := math.Sqrt(q.x*q.x + q.y*q.y + q.z*q.z + q.w*q.w)
	if l == 0 || math.IsNaN(l) || math.IsInf(l, 0) {
		return quatf64Identity()
	}
	inv := 1.0 / l
	return quatf64{q.x * inv, q.y * inv, q.z * inv, q.w * inv}
}

func (q quatf64) toMat4() mat4f64 {
	q = q.norm()
	xx, yy, zz := q.x*q.x, q.y*q.y, q.z*q.z
	xy, xz, yz := q.x*q.y, q.x*q.z, q.y*q.z
	wx, wy, wz := q.w*q.x, q.w*q.y, q.w*q.z
	return mat4f64{
		1 - 2*(yy+zz), 2 * (xy + wz), 2 * (xz - wy), 0,
		2 * (xy - wz), 1 - 2*(xx+zz), 2 * (yz + wx), 0,
		2 * (xz + wy), 2 * (yz - wx), 1 - 2*(xx+yy), 0,
		0, 0, 0, 1,
	}
}

func quatf64FromMat3(m [9]float64) quatf64 {
	// m is column-major 3x3: m[col*3 + row].
	m00, m10, m20 := m[0], m[1], m[2]
	m01, m11, m21 := m[3], m[4], m[5]
	m02, m12, m22 := m[6], m[7], m[8]

	trace := m00 + m11 + m22
	var x, y, z, w float64
	switch {
	case trace > 0:
		s := 2.0 * math.Sqrt(1.0+trace)
		inv := 1.0 / s
		w = 0.25 * s
		x = (m21 - m12) * inv
		y = (m02 - m20) * inv
		z = (m10 - m01) * inv
	case m00 > m11 && m00 > m22:
		s := 2.0 * math.Sqrt(1.0+m00-m11-m22)
		inv := 1.0 / s
		w = (m21 - m12) * inv
		x = 0.25 * s
		y = (m01 + m10) * inv
		z = (m02 + m20) * inv
	case m11 > m22:
		s := 2.0 * math.Sqrt(1.0+m11-m00-m22)
		inv := 1.0 / s
		w = (m02 - m20) * inv
		x = (m01 + m10) * inv
		y = 0.25 * s
		z = (m12 + m21) * inv
	default:
		s := 2.0 * math.Sqrt(1.0+m22-m00-m11)
		inv := 1.0 / s
		w = (m10 - m01) * inv
		x = (m02 + m20) * inv
		y = (m12 + m21) * inv
		z = 0.25 * s
	}
	return (quatf64{x, y, z, w}).norm()
}

// fbxEulerQuat converts FBX Euler angles (in degrees) with FBX RotationOrder
// (extrinsic order: 0=XYZ, 1=XZY, 2=YZX, 3=YXZ, 4=ZXY, 5=ZYX) into a unit
// quaternion. In column-vector notation, FBX eOrderXYZ applies X, then Y, then
// Z: R = Rz * Ry * Rx.
func fbxEulerQuat(deg [3]float64, order int) quatf64 {
	const degToRad = math.Pi / 180.0
	qx := quatf64AxisX(deg[0] * degToRad)
	qy := quatf64AxisY(deg[1] * degToRad)
	qz := quatf64AxisZ(deg[2] * degToRad)
	switch order {
	case 1: // XZY -> Ry * Rz * Rx
		return qy.mul(qz).mul(qx).norm()
	case 2: // YZX -> Rx * Rz * Ry
		return qx.mul(qz).mul(qy).norm()
	case 3: // YXZ -> Rz * Rx * Ry
		return qz.mul(qx).mul(qy).norm()
	case 4: // ZXY -> Ry * Rx * Rz
		return qy.mul(qx).mul(qz).norm()
	case 5: // ZYX -> Rx * Ry * Rz
		return qx.mul(qy).mul(qz).norm()
	default: // 0 (XYZ) or 6 (SphericXYZ) -> Rz * Ry * Rx
		return qz.mul(qy).mul(qx).norm()
	}
}

// transformQuat conjugates a rotation quaternion q_fbx into glTF space:
// R_gltf = basis * R_fbx * basis^T. Even when det(basis) == -1 (left-handed
// FBX), R_gltf has det +1 and represents a proper right-handed rotation.
func (cs fbxCoordSystem) transformQuat(q quatf64) quatf64 {
	rm := q.toMat4()
	// Compute R_gltf = B * R_fbx * B^T where B_{i, perm[i]} = sign[i].
	// Entry (row r, col c) of R_gltf is sign[r] * sign[c] * R_fbx(perm[r], perm[c]).
	var out [9]float64 // column-major
	for c := range 3 {
		pc := cs.perm[c]
		sc := cs.sign[c]
		for r := range 3 {
			pr := cs.perm[r]
			sr := cs.sign[r]
			out[c*3+r] = sr * sc * rm[pc*4+pr]
		}
	}
	return quatf64FromMat3(out)
}

// composeFBXRotation composes PreRotation * LclRotation * PostRotation^-1.
// Per FBX SDK specification, PreRotation and PostRotation always use XYZ order.
func composeFBXRotation(preDeg, lclDeg, postDeg [3]float64, rotOrder int) quatf64 {
	qPre := fbxEulerQuat(preDeg, 0)
	qLcl := fbxEulerQuat(lclDeg, rotOrder)
	qPostInv := fbxEulerQuat(postDeg, 0).conjugate()
	return qPre.mul(qLcl).mul(qPostInv).norm()
}

// composeFBXLocalMatrix builds the full FBX local node matrix:
// T * Roff * Rp * Rpre * R * Rpost^-1 * Rp^-1 * Soff * Sp * S * Sp^-1.
func composeFBXLocalMatrix(t, rotOff, rotPivot, preRot, lclRot, postRot, scaleOff, scalePivot, scale [3]float64, rotOrder int) mat4f64 {
	m := mat4f64Translation(t)
	if rotOff != [3]float64{} {
		m = m.mul(mat4f64Translation(rotOff))
	}
	if rotPivot != [3]float64{} {
		m = m.mul(mat4f64Translation(rotPivot))
	}
	r := composeFBXRotation(preRot, lclRot, postRot, rotOrder)
	m = m.mul(r.toMat4())
	if rotPivot != [3]float64{} {
		m = m.mul(mat4f64Translation([3]float64{-rotPivot[0], -rotPivot[1], -rotPivot[2]}))
	}
	if scaleOff != [3]float64{} {
		m = m.mul(mat4f64Translation(scaleOff))
	}
	if scalePivot != [3]float64{} {
		m = m.mul(mat4f64Translation(scalePivot))
	}
	m = m.mul(mat4f64Scale(scale))
	if scalePivot != [3]float64{} {
		m = m.mul(mat4f64Translation([3]float64{-scalePivot[0], -scalePivot[1], -scalePivot[2]}))
	}
	return m
}

// extractFBXLocalTRS extracts exact glTF TRS from an FBX node's full transform
// chain (including pivots and offsets) in float64 precision.
//
// Because every pivot/offset is a pure translation and R_total sits left of S,
// M_fbx = T * Roff * Rp * R_total * Rp^-1 * Soff * Sp * S * Sp^-1 has zero shear
// and equals T(M_fbx[12..14]) * R_total * S(scale) identically—preserving exact
// rotation under zero scale and exact axis signs under negative scale.
func extractFBXLocalTRS(cs fbxCoordSystem, t, rotOff, rotPivot, preRot, lclRot, postRot, scaleOff, scalePivot, scale [3]float64, rotOrder int) (pos [3]float64, rot quatf64, scl [3]float64) {
	rTotal := composeFBXRotation(preRot, lclRot, postRot, rotOrder)
	var tEff [3]float64
	if rotOff == [3]float64{} && rotPivot == [3]float64{} && scaleOff == [3]float64{} && scalePivot == [3]float64{} {
		tEff = t
	} else {
		m := composeFBXLocalMatrix(t, rotOff, rotPivot, preRot, lclRot, postRot, scaleOff, scalePivot, scale, rotOrder)
		tEff = [3]float64{m[12], m[13], m[14]}
	}
	return cs.transformPoint(tEff), cs.transformQuat(rTotal), cs.transformScale(scale)
}

// composeFBXGeometricMatrix builds the non-inherited mesh geometric transform:
// T(GeometricTranslation) * R_XYZ(GeometricRotation) * S(GeometricScaling).
func composeFBXGeometricMatrix(t, rotDeg, scale [3]float64) mat4f64 {
	m := mat4f64Translation(t)
	if rotDeg != [3]float64{} {
		m = m.mul(fbxEulerQuat(rotDeg, 0).toMat4())
	}
	if scale != [3]float64{1, 1, 1} {
		m = m.mul(mat4f64Scale(scale))
	}
	return m
}

// triangulatePolygon triangulates a polygon with n >= 3 vertices given their
// 3D positions, returning index triples into [0, n). Triangles return [0,1,2]
// directly; quads and n-gons use projected 2D ear-clipping with deterministic
// fan fallback for degenerate polygons. When its budget runs out, or corners of
// a hole joined to the outline hide every ear, polygonClipper takes over the
// polygon unless a fan covers what is left.
func triangulatePolygon(pts [][3]float64) [][3]int {
	n := len(pts)
	if n < 3 {
		return nil
	}
	if n == 3 {
		return [][3]int{{0, 1, 2}}
	}
	const maxEarClipVerts = 512
	if n > maxEarClipVerts {
		return clipConcavePolygon(pts, nil, fanTriangulate(n))
	}

	// Compute Newell polygon normal to pick the best 2D projection plane.
	var nx, ny, nz float64
	for i := range n {
		a := pts[i]
		b := pts[(i+1)%n]
		nx += (a[1] - b[1]) * (a[2] + b[2])
		ny += (a[2] - b[2]) * (a[0] + b[0])
		nz += (a[0] - b[0]) * (a[1] + b[1])
	}
	ax, ay, az := math.Abs(nx), math.Abs(ny), math.Abs(nz)
	if ax+ay+az < 1e-18 {
		return fanTriangulate(n)
	}

	// Project onto the dominant 2D plane while preserving CCW orientation.
	p2 := make([][2]float64, n)
	var sign float64 = 1
	switch {
	case az >= ax && az >= ay:
		if nz < 0 {
			sign = -1
		}
		for i, p := range pts {
			p2[i] = [2]float64{p[0], p[1] * sign}
		}
	case ay >= ax:
		if ny < 0 {
			sign = -1
		}
		for i, p := range pts {
			p2[i] = [2]float64{p[2], p[0] * sign}
		}
	default:
		if nx < 0 {
			sign = -1
		}
		for i, p := range pts {
			p2[i] = [2]float64{p[1], p[2] * sign}
		}
	}

	// Ensure positive signed area in 2D.
	area2 := 0.0
	for i := range n {
		a, b := p2[i], p2[(i+1)%n]
		area2 += a[0]*b[1] - b[0]*a[1]
	}
	if area2 < 0 {
		for i := range p2 {
			p2[i][1] = -p2[i][1]
		}
	}

	rem := make([]int, n)
	for i := range n {
		rem[i] = i
	}
	tris := make([][3]int, 0, n-2)

	cross2 := func(a, b, c [2]float64) float64 {
		return (b[0]-a[0])*(c[1]-a[1]) - (b[1]-a[1])*(c[0]-a[0])
	}
	pointInTri := func(p, a, b, c [2]float64) bool {
		c1 := cross2(a, b, p)
		c2 := cross2(b, c, p)
		c3 := cross2(c, a, p)
		return c1 >= -1e-12 && c2 >= -1e-12 && c3 >= -1e-12
	}

	workBudget := n * 64
	for len(rem) > 3 {
		clipped := false
		m := len(rem)
		for i := range m {
			if workBudget <= 0 {
				break
			}
			prev := rem[(i+m-1)%m]
			curr := rem[i]
			next := rem[(i+1)%m]
			a, b, c := p2[prev], p2[curr], p2[next]
			if cross2(a, b, c) <= 1e-12 {
				workBudget--
				continue
			}
			contains := false
			for j := range m {
				workBudget--
				if workBudget <= 0 {
					break
				}
				idx := rem[j]
				if idx == prev || idx == curr || idx == next {
					continue
				}
				if pointInTri(p2[idx], a, b, c) {
					contains = true
					break
				}
			}
			if workBudget <= 0 || contains {
				continue
			}
			tris = append(tris, [3]int{prev, curr, next})
			rem = append(rem[:i], rem[i+1:]...)
			clipped = true
			break
		}
		if !clipped {
			// Degenerate, self-intersecting, or budget-exhausted polygon: fan the remaining ring.
			v0 := rem[0]
			for i := 1; i+1 < len(rem); i++ {
				tris = append(tris, [3]int{v0, rem[i], rem[i+1]})
			}
			return clipConcavePolygon(pts, rem, tris)
		}
	}
	if len(rem) == 3 {
		tris = append(tris, [3]int{rem[0], rem[1], rem[2]})
	}
	return tris
}

// clipConcavePolygon returns tris, a triangulation of the polygon with the corners
// pts that ends in a fan of the corners ring, all of them for nil, or a better one
// where that fan does not cover the ring.
func clipConcavePolygon(pts [][3]float64, ring []int, tris [][3]int) [][3]int {
	var clip polygonClipper
	if !clip.project(pts) || clip.fanCovers(ring) {
		return tris
	}
	if out, ok := clip.clip(); ok || clip.area(out) < clip.area(tris) {
		return out
	}
	return tris
}

func fanTriangulate(n int) [][3]int {
	tris := make([][3]int, 0, n-2)
	for i := 1; i+1 < n; i++ {
		tris = append(tris, [3]int{0, i, i + 1})
	}
	return tris
}

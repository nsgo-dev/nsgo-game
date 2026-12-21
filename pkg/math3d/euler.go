package math3d

import (
	"math"
	"strconv"
)

// EulerOrder selects the intrinsic rotation order for [Euler] angles.
// Intrinsic order ABC applies rotation around A first, then around the rotated
// local axis B, then around the rotated local axis C, which in column-vector
// matrix multiplication is R_A * R_B * R_C.
type EulerOrder uint8

const (
	// EulerXYZ applies intrinsic X, then Y, then Z: Rx(x) * Ry(y) * Rz(z).
	EulerXYZ EulerOrder = iota
	// EulerYXZ applies intrinsic Y, then X, then Z: Ry(y) * Rx(x) * Rz(z).
	EulerYXZ
	// EulerZXY applies intrinsic Z, then X, then Y: Rz(z) * Rx(x) * Ry(y).
	EulerZXY
	// EulerZYX applies intrinsic Z, then Y, then X: Rz(z) * Ry(y) * Rx(x).
	EulerZYX
	// EulerYZX applies intrinsic Y, then Z, then X: Ry(y) * Rz(z) * Rx(x).
	EulerYZX
	// EulerXZY applies intrinsic X, then Z, then Y: Rx(x) * Rz(z) * Ry(y).
	EulerXZY
)

// String returns the three-letter order name ("XYZ", "YXZ", "ZXY", "ZYX", "YZX", "XZY").
func (o EulerOrder) String() string {
	switch o {
	case EulerXYZ:
		return "XYZ"
	case EulerYXZ:
		return "YXZ"
	case EulerZXY:
		return "ZXY"
	case EulerZYX:
		return "ZYX"
	case EulerYZX:
		return "YZX"
	case EulerXZY:
		return "XZY"
	default:
		return "EulerOrder(" + strconv.Itoa(int(o)) + ")"
	}
}

// Euler holds intrinsic Euler rotation angles (X, Y, Z) in radians together
// with the rotation order in which those axes are applied.
// X, Y, and Z always refer to rotations around the X, Y, and Z axes respectively,
// regardless of Order. The zero value uses EulerXYZ.
type Euler struct {
	X, Y, Z float32
	Order   EulerOrder
}

// ToQuat converts e to a unit quaternion using e.Order.
func (e Euler) ToQuat() Quat { return QuatFromEulerOrder(e) }

// ToMat4 converts e to a 4x4 column-major rotation matrix using e.Order.
func (e Euler) ToMat4() Mat4 { return Mat4FromEulerOrder(e) }

// ApproxEqual reports whether e and b have the same Order and each angle is within eps.
func (e Euler) ApproxEqual(b Euler, eps float32) bool {
	return e.Order == b.Order &&
		ApproxEqual(e.X, b.X, eps) &&
		ApproxEqual(e.Y, b.Y, eps) &&
		ApproxEqual(e.Z, b.Z, eps)
}

// QuatFromEulerOrder builds a unit quaternion from intrinsic Euler angles e
// according to e.Order. Unrecognized orders default to EulerXYZ.
func QuatFromEulerOrder(e Euler) Quat {
	sx, cx := math.Sincos(float64(e.X) * 0.5)
	sy, cy := math.Sincos(float64(e.Y) * 0.5)
	sz, cz := math.Sincos(float64(e.Z) * 0.5)

	switch e.Order {
	case EulerYXZ:
		return Quat{
			X: float32(cy*sx*cz + sy*cx*sz),
			Y: float32(sy*cx*cz - cy*sx*sz),
			Z: float32(cy*cx*sz - sy*sx*cz),
			W: float32(cy*cx*cz + sy*sx*sz),
		}
	case EulerZXY:
		return Quat{
			X: float32(sx*cy*cz - cx*sy*sz),
			Y: float32(cx*sy*cz + sx*cy*sz),
			Z: float32(cx*cy*sz + sx*sy*cz),
			W: float32(cx*cy*cz - sx*sy*sz),
		}
	case EulerZYX:
		return Quat{
			X: float32(sx*cy*cz - cx*sy*sz),
			Y: float32(cx*sy*cz + sx*cy*sz),
			Z: float32(cx*cy*sz - sx*sy*cz),
			W: float32(cx*cy*cz + sx*sy*sz),
		}
	case EulerYZX:
		return Quat{
			X: float32(sx*cy*cz + cx*sy*sz),
			Y: float32(cx*sy*cz + sx*cy*sz),
			Z: float32(cx*cy*sz - sx*sy*cz),
			W: float32(cx*cy*cz - sx*sy*sz),
		}
	case EulerXZY:
		return Quat{
			X: float32(sx*cy*cz - cx*sy*sz),
			Y: float32(cx*sy*cz - sx*cy*sz),
			Z: float32(cx*cy*sz + sx*sy*cz),
			W: float32(cx*cy*cz + sx*sy*sz),
		}
	default: // EulerXYZ
		return Quat{
			X: float32(sx*cy*cz + cx*sy*sz),
			Y: float32(cx*sy*cz - sx*cy*sz),
			Z: float32(cx*cy*sz + sx*sy*cz),
			W: float32(cx*cy*cz - sx*sy*sz),
		}
	}
}

// ToEulerOrder extracts intrinsic Euler angles in the requested order such that
// QuatFromEulerOrder(q.ToEulerOrder(order)) reproduces q (up to sign ±q).
// Near ±90° gimbal lock, angles are computed in float64 to preserve separation
// down to exact lock, where the third rotation is folded into the first.
// Unrecognized orders default to EulerXYZ.
func (q Quat) ToEulerOrder(order EulerOrder) Euler {
	m := q.mat3f64()
	var x, y, z float32

	switch order {
	case EulerYXZ:
		// M12 = -sin(x)
		sinX := math.Max(-1, math.Min(1, -m[7]))
		x = float32(math.Asin(sinX))
		if math.Hypot(m[6], m[8]) > 1e-12 {
			y = float32(math.Atan2(m[6], m[8]))
			z = float32(math.Atan2(m[1], m[4]))
		} else {
			z = 0
			y = float32(math.Atan2(-m[2], m[0]))
		}
		return Euler{X: x, Y: y, Z: z, Order: EulerYXZ}

	case EulerZXY:
		// M21 = sin(x)
		sinX := math.Max(-1, math.Min(1, m[5]))
		x = float32(math.Asin(sinX))
		if math.Hypot(m[3], m[4]) > 1e-12 {
			y = float32(math.Atan2(-m[2], m[8]))
			z = float32(math.Atan2(-m[3], m[4]))
		} else {
			y = 0
			z = float32(math.Atan2(m[1], m[0]))
		}
		return Euler{X: x, Y: y, Z: z, Order: EulerZXY}

	case EulerZYX:
		// M20 = -sin(y)
		sinY := math.Max(-1, math.Min(1, -m[2]))
		y = float32(math.Asin(sinY))
		if math.Hypot(m[5], m[8]) > 1e-12 {
			x = float32(math.Atan2(m[5], m[8]))
			z = float32(math.Atan2(m[1], m[0]))
		} else {
			x = 0
			z = float32(math.Atan2(-m[3], m[4]))
		}
		return Euler{X: x, Y: y, Z: z, Order: EulerZYX}

	case EulerYZX:
		// M10 = sin(z)
		sinZ := math.Max(-1, math.Min(1, m[1]))
		z = float32(math.Asin(sinZ))
		if math.Hypot(m[0], m[2]) > 1e-12 {
			x = float32(math.Atan2(-m[7], m[4]))
			y = float32(math.Atan2(-m[2], m[0]))
		} else {
			x = 0
			y = float32(math.Atan2(m[6], m[8]))
		}
		return Euler{X: x, Y: y, Z: z, Order: EulerYZX}

	case EulerXZY:
		// M01 = -sin(z)
		sinZ := math.Max(-1, math.Min(1, -m[3]))
		z = float32(math.Asin(sinZ))
		if math.Hypot(m[4], m[5]) > 1e-12 {
			x = float32(math.Atan2(m[5], m[4]))
			y = float32(math.Atan2(m[6], m[0]))
		} else {
			y = 0
			x = float32(math.Atan2(-m[7], m[8]))
		}
		return Euler{X: x, Y: y, Z: z, Order: EulerXZY}

	default: // EulerXYZ
		// M02 = sin(y)
		sinY := math.Max(-1, math.Min(1, m[6]))
		y = float32(math.Asin(sinY))
		if math.Hypot(m[7], m[8]) > 1e-12 {
			x = float32(math.Atan2(-m[7], m[8]))
			z = float32(math.Atan2(-m[3], m[0]))
		} else {
			z = 0
			x = float32(math.Atan2(m[5], m[4]))
		}
		return Euler{X: x, Y: y, Z: z, Order: EulerXYZ}
	}
}

// Mat4FromEulerOrder builds a 4x4 column-major rotation matrix from intrinsic
// Euler angles e according to e.Order. Unrecognized orders default to EulerXYZ.
func Mat4FromEulerOrder(e Euler) Mat4 {
	sx, cx := math.Sincos(float64(e.X))
	sy, cy := math.Sincos(float64(e.Y))
	sz, cz := math.Sincos(float64(e.Z))

	var m00, m10, m20 float64
	var m01, m11, m21 float64
	var m02, m12, m22 float64

	switch e.Order {
	case EulerYXZ:
		m00 = cy*cz + sy*sx*sz
		m10 = cx * sz
		m20 = -sy*cz + cy*sx*sz

		m01 = -cy*sz + sy*sx*cz
		m11 = cx * cz
		m21 = sy*sz + cy*sx*cz

		m02 = sy * cx
		m12 = -sx
		m22 = cy * cx

	case EulerZXY:
		m00 = cz*cy - sz*sx*sy
		m10 = sz*cy + cz*sx*sy
		m20 = -cx * sy

		m01 = -sz * cx
		m11 = cz * cx
		m21 = sx

		m02 = cz*sy + sz*sx*cy
		m12 = sz*sy - cz*sx*cy
		m22 = cx * cy

	case EulerZYX:
		m00 = cz * cy
		m10 = sz * cy
		m20 = -sy

		m01 = cz*sy*sx - sz*cx
		m11 = sz*sy*sx + cz*cx
		m21 = cy * sx

		m02 = cz*sy*cx + sz*sx
		m12 = sz*sy*cx - cz*sx
		m22 = cy * cx

	case EulerYZX:
		m00 = cy * cz
		m10 = sz
		m20 = -sy * cz

		m01 = -cy*sz*cx + sy*sx
		m11 = cz * cx
		m21 = sy*sz*cx + cy*sx

		m02 = cy*sz*sx + sy*cx
		m12 = -cz * sx
		m22 = -sy*sz*sx + cy*cx

	case EulerXZY:
		m00 = cz * cy
		m10 = cx*sz*cy + sx*sy
		m20 = sx*sz*cy - cx*sy

		m01 = -sz
		m11 = cx * cz
		m21 = sx * cz

		m02 = cz * sy
		m12 = cx*sz*sy - sx*cy
		m22 = sx*sz*sy + cx*cy

	default: // EulerXYZ
		m00 = cy * cz
		m10 = cx*sz + sx*sy*cz
		m20 = sx*sz - cx*sy*cz

		m01 = -cy * sz
		m11 = cx*cz - sx*sy*sz
		m21 = sx*cz + cx*sy*sz

		m02 = sy
		m12 = -sx * cy
		m22 = cx * cy
	}

	return Mat4{
		float32(m00), float32(m10), float32(m20), 0,
		float32(m01), float32(m11), float32(m21), 0,
		float32(m02), float32(m12), float32(m22), 0,
		0, 0, 0, 1,
	}
}

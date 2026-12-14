package physics3d

import "math"

// Mat4 is a 4x4 matrix stored in column-major order, matching OpenGL, WebGPU,
// and glTF conventions. Element (row, col) is stored at index col*4 + row, so
// the translation column occupies indices 12, 13, and 14.
type Mat4 [16]float32

// Mat4Identity returns the 4x4 identity matrix.
func Mat4Identity() Mat4 {
	return Mat4{
		1, 0, 0, 0,
		0, 1, 0, 0,
		0, 0, 1, 0,
		0, 0, 0, 1,
	}
}

// Mat4Mul returns the matrix product a * b (column-major).
func Mat4Mul(a, b Mat4) Mat4 {
	var out Mat4
	for col := 0; col < 4; col++ {
		c := col * 4
		b0, b1, b2, b3 := b[c], b[c+1], b[c+2], b[c+3]
		for row := 0; row < 4; row++ {
			out[c+row] = a[row]*b0 + a[4+row]*b1 + a[8+row]*b2 + a[12+row]*b3
		}
	}
	return out
}

// Mat4Perspective returns a right-handed perspective projection matrix mapping
// view-space Z in [-near, -far] to normalized device coordinates Z in [-1, 1].
// fovYRad is the vertical field of view in radians, aspect is width/height, and
// near and far are positive distances to the clipping planes (0 < near < far).
// Degenerate parameters return Mat4Identity().
func Mat4Perspective(fovYRad, aspect, near, far float32) Mat4 {
	if fovYRad <= 0 || fovYRad >= math.Pi || aspect <= 0 || near <= 0 || far <= near {
		return Mat4Identity()
	}
	t := float32(math.Tan(float64(fovYRad) * 0.5))
	if t <= 0 {
		return Mat4Identity()
	}
	f := 1 / t
	nf := 1 / (near - far)
	return Mat4{
		f / aspect, 0, 0, 0,
		0, f, 0, 0,
		0, 0, (far + near) * nf, -1,
		0, 0, 2 * far * near * nf, 0,
	}
}

// Mat4Ortho returns a right-handed orthographic projection matrix mapping
// [left, right] x [bottom, top] x [-near, -far] to normalized device
// coordinates [-1, 1]^3. Degenerate planes return Mat4Identity().
func Mat4Ortho(left, right, bottom, top, near, far float32) Mat4 {
	rl := right - left
	tb := top - bottom
	fn := far - near
	if rl == 0 || tb == 0 || fn == 0 {
		return Mat4Identity()
	}
	return Mat4{
		2 / rl, 0, 0, 0,
		0, 2 / tb, 0, 0,
		0, 0, -2 / fn, 0,
		-(right + left) / rl, -(top + bottom) / tb, -(far + near) / fn, 1,
	}
}

// Mat4LookAt returns a right-handed view matrix placing the camera at eye,
// looking toward target, with world up direction up.
func Mat4LookAt(eye, target, up Vec3) Mat4 {
	f := target.Sub(eye).Norm()
	if f.LenSq() == 0 {
		f = Vec3{Z: -1}
	}
	s := f.Cross(up).Norm()
	if s.LenSq() == 0 {
		fallback := Vec3{Y: 1}
		if abs32(f.Y) >= 0.9 {
			fallback = Vec3{Z: -1}
		}
		s = f.Cross(fallback).Norm()
	}
	u := s.Cross(f)
	return Mat4{
		s.X, u.X, -f.X, 0,
		s.Y, u.Y, -f.Y, 0,
		s.Z, u.Z, -f.Z, 0,
		-s.Dot(eye), -u.Dot(eye), f.Dot(eye), 1,
	}
}

func isFinite32(v float32) bool {
	f := float64(v)
	return !math.IsNaN(f) && !math.IsInf(f, 0)
}

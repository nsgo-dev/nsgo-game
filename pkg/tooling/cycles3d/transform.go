package cycles3d

import (
	"math"

	"github.com/nsgo-dev/game/pkg/sceneformat"
	"github.com/oneo-dev/nsgo-cycles/pkg/geom"
)

// nsgo-cycles is right-handed with Z up and NSGo Game right-handed with Y up.
// The change of frame zToY turns -90° about X, taking (x, y, z) to (x, z, -y),
// as nsgo-cycles' glTF export does:
//
//   - Mesh vertices are converted, so a mesh object's world matrix W
//     becomes zToY·W·yToZ, which keeps rotations and scales about the same axes.
//   - Lights and cameras look along local -Z in both frames, so their local
//     frame is kept and W becomes zToY·W.
var (
	zToY = geom.Mat4{
		{1, 0, 0, 0},
		{0, 0, 1, 0},
		{0, -1, 0, 0},
		{0, 0, 0, 1},
	}
	yToZ = geom.Mat4{
		{1, 0, 0, 0},
		{0, 0, -1, 0},
		{0, 1, 0, 0},
		{0, 0, 0, 1},
	}
)

// meshWorld returns a mesh object's Y-up world matrix.
func meshWorld(w geom.Mat4) geom.Mat4 { return zToY.Mul(w).Mul(yToZ) }

// viewWorld returns a light's or camera's Y-up world matrix.
func viewWorld(w geom.Mat4) geom.Mat4 { return zToY.Mul(w) }

// sheared reports whether m holds shear, which the translation, rotation
// and scale of a scene object cannot hold.
func sheared(m geom.Mat4) bool {
	l := m.Upper3()
	c := [3]geom.Vec3{l.Col(0), l.Col(1), l.Col(2)}
	for i := range 3 {
		for j := i + 1; j < 3; j++ {
			li, lj := c[i].Len(), c[j].Len()
			if li == 0 || lj == 0 {
				continue
			}
			if math.Abs(c[i].Dot(c[j]))/(li*lj) > 1e-5 {
				return true
			}
		}
	}
	return false
}

// eulerXYZ returns the angles in radians about the fixed X, Y and Z axes,
// applied in that order, of the rotation matrix r: r = Rz·Ry·Rx, as
// sceneformat.ObjectLocalTransform3D composes rotX, rotY and rotZ.
func eulerXYZ(r geom.Mat3) (x, y, z float64) {
	sy := -r[2][0]
	switch {
	case sy >= 1-1e-12:
		// Gimbal lock at y = 90°: only x - z is defined, so z takes 0.
		return math.Atan2(r[0][1], r[1][1]), math.Pi / 2, 0
	case sy <= -1+1e-12:
		return math.Atan2(-r[0][1], r[1][1]), -math.Pi / 2, 0
	}
	return math.Atan2(r[2][1], r[2][2]), math.Asin(sy), math.Atan2(r[1][0], r[0][0])
}

// placeObject sets o's 3D transform to the Y-up world matrix m, which
// must not be singular, leaving defaults unset so the scene file lists only
// what differs.
func placeObject(o *sceneformat.ObjectDoc, m geom.Mat4) {
	t, _ := geom.Decompose(m)
	o.X, o.Y, o.PosZ = f32(t.Translation.X), f32(t.Translation.Y), f32(t.Translation.Z)
	rx, ry, rz := eulerXYZ(t.Rotation.Normalize().Mat3())
	o.RotX, o.RotY, o.RotZ = f32(rx), f32(ry), f32(rz)
	o.ScaleX, o.ScaleY, o.ScaleZ = scaleOf(t.Scale.X), scaleOf(t.Scale.Y), scaleOf(t.Scale.Z)
}

func scaleOf(s float64) *float32 {
	if f32(s) == 1 {
		return nil
	}
	return sceneformat.Float32(f32(s))
}

// f32 rounds x to float32, writing negative zero and values within float32
// rounding of zero as zero, so a scene file shows 0 rather than -0 or 1e-17.
func f32(x float64) float32 {
	if math.Abs(x) < 1e-6 {
		return 0
	}
	return float32(x)
}

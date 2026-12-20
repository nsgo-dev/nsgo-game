package mesh3d

import "github.com/nsgo-dev/nsgo-game/pkg/math3d"

// vec3d is a float64 vector for the normal accumulation in meshgen.go, a copy of the one pkg/render3d's mesh simplifier uses.
type vec3d struct{ x, y, z float64 }

func vec3ToD(v math3d.Vec3) vec3d {
	return vec3d{float64(v.X), float64(v.Y), float64(v.Z)}
}

func (v vec3d) toVec3() math3d.Vec3 {
	return math3d.Vec3{X: float32(v.x), Y: float32(v.y), Z: float32(v.z)}
}

func (v vec3d) add(o vec3d) vec3d   { return vec3d{v.x + o.x, v.y + o.y, v.z + o.z} }
func (v vec3d) sub(o vec3d) vec3d   { return vec3d{v.x - o.x, v.y - o.y, v.z - o.z} }
func (v vec3d) dot(o vec3d) float64 { return v.x*o.x + v.y*o.y + v.z*o.z }
func (v vec3d) lenSq() float64      { return v.x*v.x + v.y*v.y + v.z*v.z }
func (v vec3d) cross(o vec3d) vec3d {
	return vec3d{
		x: v.y*o.z - v.z*o.y,
		y: v.z*o.x - v.x*o.z,
		z: v.x*o.y - v.y*o.x,
	}
}

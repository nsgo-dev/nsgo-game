package physics3ddebug

import (
	"math"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/physics3d"
	"github.com/nsgo-dev/nsgo/core"
)

type vec4 struct {
	x, y, z, w float32
}

func mulPoint(m math3d.Mat4, p physics3d.Vec3) vec4 {
	return vec4{
		x: m[0]*p.X + m[4]*p.Y + m[8]*p.Z + m[12],
		y: m[1]*p.X + m[5]*p.Y + m[9]*p.Z + m[13],
		z: m[2]*p.X + m[6]*p.Y + m[10]*p.Z + m[14],
		w: m[3]*p.X + m[7]*p.Y + m[11]*p.Z + m[15],
	}
}

func ndcToViewport(ndcX, ndcY float32, viewport core.Bounds) core.Point {
	sx := float32(viewport.Origin.X) + (ndcX*0.5+0.5)*float32(viewport.Size.Width)
	sy := float32(viewport.Origin.Y) + (0.5-ndcY*0.5)*float32(viewport.Size.Height)
	return core.Point{X: core.Points(sx), Y: core.Points(sy)}
}

func isFinite32(v float32) bool {
	f := float64(v)
	return !math.IsNaN(f) && !math.IsInf(f, 0)
}

// Project transforms world-space point p by viewProj and maps normalized device coordinates to viewport screen coordinates (X left-to-right in [viewport.Origin.X, viewport.Origin.X+viewport.Size.Width], Y top-down in [viewport.Origin.Y, viewport.Origin.Y+viewport.Size.Height]).
//
// It returns the screen point, the normalized depth ndcZ, and ok == true when clip w > 0 and ndcZ is within [0, 1], the depth range of math3d.Perspective, math3d.Ortho and the render3d cameras. Use [ProjectNO] for an OpenGL-style [-1, 1] projection such as math3d.PerspectiveNO or math3d.OrthoNO; this one would reject the near half of its depth range.
func Project(viewProj math3d.Mat4, viewport core.Bounds, p physics3d.Vec3) (core.Point, float32, bool) {
	return project(viewProj, viewport, p, false)
}

// ProjectNO is [Project] for an OpenGL-style [-1, 1] depth projection such as math3d.PerspectiveNO or math3d.OrthoNO: it reports ok for ndcZ within [-1, 1]. Used with a [0, 1] orthographic projection it would report points behind the camera as visible, because w is 1 there everywhere (#546).
func ProjectNO(viewProj math3d.Mat4, viewport core.Bounds, p physics3d.Vec3) (core.Point, float32, bool) {
	return project(viewProj, viewport, p, true)
}

func project(viewProj math3d.Mat4, viewport core.Bounds, p physics3d.Vec3, depthNO bool) (core.Point, float32, bool) {
	if viewport.Size.Width <= 0 || viewport.Size.Height <= 0 {
		return core.Point{}, 0, false
	}
	c := mulPoint(viewProj, p)
	if c.w <= 1e-6 || !isFinite32(c.x) || !isFinite32(c.y) || !isFinite32(c.z) || !isFinite32(c.w) {
		return core.Point{}, 0, false
	}
	invW := 1 / c.w
	ndcX := c.x * invW
	ndcY := c.y * invW
	ndcZ := c.z * invW
	const clipEps = 1e-5
	minZ := float32(0)
	if depthNO {
		minZ = -1
	}
	if ndcZ < minZ-clipEps || ndcZ > 1+clipEps {
		return core.Point{}, 0, false
	}
	if !isFinite32(ndcX) || !isFinite32(ndcY) || !isFinite32(ndcZ) {
		return core.Point{}, 0, false
	}
	return ndcToViewport(ndcX, ndcY, viewport), ndcZ, true
}

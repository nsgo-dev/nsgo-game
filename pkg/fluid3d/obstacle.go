package fluid3d

import (
	"fmt"
	"math"

	"github.com/nsgo-dev/nsgo-game/internal/detmath"
)

// Obstacle is a solid inside a Domain or LiquidDomain, given as a signed distance in domain-local meters (the domain spans [-Size/2, Size/2] on each axis): negative inside the solid, positive outside. Static obstacles are sampled once on domain creation; dynamic obstacles can be updated per step via SetDynamicObstacles. SignedDistance must be deterministic.
type Obstacle interface {
	SignedDistance(p [3]float32) float32
}

// MovingObstacle is an optional extension of Obstacle for solids that move relative to the domain.
// VelocityAt returns the solid's velocity at point p (domain-local meters) in meters per second,
// such as LinearVel + AngularVel x (p - Pivot). VelocityAt must be deterministic and return finite values.
type MovingObstacle interface {
	Obstacle
	VelocityAt(p [3]float32) [3]float32
}

// RigidObstacle wraps any Obstacle with rigid-body linear and angular velocity in domain-local
// coordinates so moving solids transfer (LinearVel + AngularVel x (p - Pivot)) onto MAC faces.
type RigidObstacle struct {
	Shape      Obstacle
	Pivot      [3]float32
	LinearVel  [3]float32
	AngularVel [3]float32
}

// SignedDistance delegates to r.Shape, returning +MaxFloat32 when Shape is nil.
func (r RigidObstacle) SignedDistance(p [3]float32) float32 {
	if r.Shape == nil {
		return math.MaxFloat32
	}
	return r.Shape.SignedDistance(p)
}

// VelocityAt returns LinearVel + AngularVel x (p - Pivot) in domain-local meters per second.
func (r RigidObstacle) VelocityAt(p [3]float32) [3]float32 {
	rx := p[0] - r.Pivot[0]
	ry := p[1] - r.Pivot[1]
	rz := p[2] - r.Pivot[2]
	wx, wy, wz := r.AngularVel[0], r.AngularVel[1], r.AngularVel[2]
	cx := float32(wy*rz) - float32(wz*ry)
	cy := float32(wz*rx) - float32(wx*rz)
	cz := float32(wx*ry) - float32(wy*rx)
	return [3]float32{
		r.LinearVel[0] + cx,
		r.LinearVel[1] + cy,
		r.LinearVel[2] + cz,
	}
}

// ObstacleCapsule is a solid capsule (line segment A to B swept by Radius) in domain-local meters.
type ObstacleCapsule struct {
	A      [3]float32
	B      [3]float32
	Radius float32
}

// SignedDistance returns the exact signed distance from p to the capsule.
func (c ObstacleCapsule) SignedDistance(p [3]float32) float32 {
	abx := c.B[0] - c.A[0]
	aby := c.B[1] - c.A[1]
	abz := c.B[2] - c.A[2]
	apx := p[0] - c.A[0]
	apy := p[1] - c.A[1]
	apz := p[2] - c.A[2]
	abLenSq := float32(float32(abx*abx)+float32(aby*aby)) + float32(abz*abz)
	var t float32
	if abLenSq > 1e-12 {
		dot := float32(float32(apx*abx)+float32(apy*aby)) + float32(apz*abz)
		t = clamp32(dot/abLenSq, 0, 1)
	}
	dx := p[0] - (c.A[0] + float32(t*abx))
	dy := p[1] - (c.A[1] + float32(t*aby))
	dz := p[2] - (c.A[2] + float32(t*abz))
	return sqrt32(float32(float32(dx*dx)+float32(dy*dy))+float32(dz*dz)) - c.Radius
}

func sanitizeObstacleVel(v [3]float32) [3]float32 {
	for a := range 3 {
		if !isFinite32(v[a]) {
			v[a] = 0
		}
	}
	return v
}

func obstacleVelocityAt(o Obstacle, p [3]float32) [3]float32 {
	if mo, ok := o.(MovingObstacle); ok {
		return sanitizeObstacleVel(mo.VelocityAt(p))
	}
	return [3]float32{}
}

// ObstacleFunc adapts a signed distance function (domain-local meters, negative inside) to an Obstacle.
type ObstacleFunc func(p [3]float32) float32

// SignedDistance calls f(p).
func (f ObstacleFunc) SignedDistance(p [3]float32) float32 { return f(p) }

// ObstacleBox is an axis-aligned solid box in domain-local meters.
type ObstacleBox struct {
	Center      [3]float32
	HalfExtents [3]float32
}

// SignedDistance returns the exact signed distance from p to the box.
func (b ObstacleBox) SignedDistance(p [3]float32) float32 {
	var q [3]float32
	for a := range 3 {
		q[a] = abs32(p[a]-b.Center[a]) - b.HalfExtents[a]
	}
	var outside float32
	for a := range 3 {
		if q[a] > 0 {
			outside += float32(q[a] * q[a])
		}
	}
	inside := q[0]
	if q[1] > inside {
		inside = q[1]
	}
	if q[2] > inside {
		inside = q[2]
	}
	if inside > 0 {
		inside = 0
	}
	return sqrt32(outside) + inside
}

// ObstacleSphere is a solid sphere in domain-local meters.
type ObstacleSphere struct {
	Center [3]float32
	Radius float32
}

// SignedDistance returns the exact signed distance from p to the sphere.
func (s ObstacleSphere) SignedDistance(p [3]float32) float32 {
	dx := p[0] - s.Center[0]
	dy := p[1] - s.Center[1]
	dz := p[2] - s.Center[2]
	return sqrt32(float32(float32(dx*dx)+float32(dy*dy))+float32(dz*dz)) - s.Radius
}

// ObstacleMesh is a closed triangle mesh solid in domain-local meters, such as a scene collider transformed into the domain's space. Its sign comes from the generalized winding number, so either triangle winding works and small cracks only blur the inside test near them.
type ObstacleMesh struct {
	positions [][3]float32
	indices   []uint32
}

// NewObstacleMesh validates a triangle list (three indices per triangle into positions) and returns the mesh. Building a LiquidDomain evaluates every triangle at every grid node, so keep collision meshes coarse.
func NewObstacleMesh(positions [][3]float32, indices []uint32) (*ObstacleMesh, error) {
	if len(indices) == 0 || len(indices)%3 != 0 {
		return nil, fmt.Errorf("%w: obstacle mesh index count %d must be a positive multiple of 3", ErrInvalidConfig, len(indices))
	}
	for i, p := range positions {
		if !isFinite32(p[0]) || !isFinite32(p[1]) || !isFinite32(p[2]) {
			return nil, fmt.Errorf("%w: obstacle mesh position %d is not finite", ErrInvalidConfig, i)
		}
	}
	for i, idx := range indices {
		if int(idx) >= len(positions) {
			return nil, fmt.Errorf("%w: obstacle mesh index %d (%d) is out of range for %d positions", ErrInvalidConfig, i, idx, len(positions))
		}
	}
	return &ObstacleMesh{
		positions: append([][3]float32(nil), positions...),
		indices:   append([]uint32(nil), indices...),
	}, nil
}

// SignedDistance returns the distance from p to the nearest triangle, negative where the magnitude of the winding number exceeds 1/2.
func (m *ObstacleMesh) SignedDistance(p [3]float32) float32 {
	q := vec64(p)
	best := math.Inf(1)
	var winding float64
	for t := 0; t < len(m.indices); t += 3 {
		a := vec64(m.positions[m.indices[t]])
		b := vec64(m.positions[m.indices[t+1]])
		c := vec64(m.positions[m.indices[t+2]])
		if d2 := pointTriangleDist2(q, a, b, c); d2 < best {
			best = d2
		}
		winding += triangleSolidAngle(q, a, b, c)
	}
	dist := math.Sqrt(best)
	if math.Abs(winding)/(4*math.Pi) > 0.5 {
		dist = -dist
	}
	return float32(dist)
}

type v3 [3]float64

func vec64(p [3]float32) v3 { return v3{float64(p[0]), float64(p[1]), float64(p[2])} }

func sub3(a, b v3) v3 { return v3{a[0] - b[0], a[1] - b[1], a[2] - b[2]} }

func dot3(a, b v3) float64 {
	return float64(float64(a[0]*b[0])+float64(a[1]*b[1])) + float64(a[2]*b[2])
}

func cross3(a, b v3) v3 {
	return v3{
		float64(a[1]*b[2]) - float64(a[2]*b[1]),
		float64(a[2]*b[0]) - float64(a[0]*b[2]),
		float64(a[0]*b[1]) - float64(a[1]*b[0]),
	}
}

func len3(a v3) float64 { return math.Sqrt(dot3(a, a)) }

// madd3 returns a + s*b without FMA contraction.
func madd3(a v3, s float64, b v3) v3 {
	return v3{a[0] + float64(s*b[0]), a[1] + float64(s*b[1]), a[2] + float64(s*b[2])}
}

// pointTriangleDist2 returns the squared distance from p to triangle abc (Ericson, Real-Time Collision Detection 5.1.5).
func pointTriangleDist2(p, a, b, c v3) float64 {
	ab := sub3(b, a)
	ac := sub3(c, a)
	ap := sub3(p, a)
	d1 := dot3(ab, ap)
	d2 := dot3(ac, ap)
	if d1 <= 0 && d2 <= 0 {
		return dot3(ap, ap)
	}
	bp := sub3(p, b)
	d3 := dot3(ab, bp)
	d4 := dot3(ac, bp)
	if d3 >= 0 && d4 <= d3 {
		return dot3(bp, bp)
	}
	vc := float64(d1*d4) - float64(d3*d2)
	if vc <= 0 && d1 >= 0 && d3 <= 0 {
		e := sub3(p, madd3(a, d1/(d1-d3), ab))
		return dot3(e, e)
	}
	cp := sub3(p, c)
	d5 := dot3(ab, cp)
	d6 := dot3(ac, cp)
	if d6 >= 0 && d5 <= d6 {
		return dot3(cp, cp)
	}
	vb := float64(d5*d2) - float64(d1*d6)
	if vb <= 0 && d2 >= 0 && d6 <= 0 {
		e := sub3(p, madd3(a, d2/(d2-d6), ac))
		return dot3(e, e)
	}
	va := float64(d3*d6) - float64(d5*d4)
	if va <= 0 && (d4-d3) >= 0 && (d5-d6) >= 0 {
		e := sub3(p, madd3(b, (d4-d3)/((d4-d3)+(d5-d6)), sub3(c, b)))
		return dot3(e, e)
	}
	denom := va + vb + vc
	if denom == 0 {
		return dot3(ap, ap)
	}
	v := vb / denom
	w := vc / denom
	e := sub3(p, madd3(madd3(a, v, ab), w, ac))
	return dot3(e, e)
}

// triangleSolidAngle returns the signed solid angle of triangle abc seen from p (Van Oosterom and Strackee).
func triangleSolidAngle(p, a, b, c v3) float64 {
	ra := sub3(a, p)
	rb := sub3(b, p)
	rc := sub3(c, p)
	la, lb, lc := len3(ra), len3(rb), len3(rc)
	num := dot3(ra, cross3(rb, rc))
	den := float64(float64(la*lb)*lc) + float64(dot3(ra, rb)*lc) + float64(dot3(ra, rc)*lb) + float64(dot3(rb, rc)*la)
	if num == 0 && den == 0 {
		return 0
	}
	return 2 * detmath.Atan2(num, den)
}

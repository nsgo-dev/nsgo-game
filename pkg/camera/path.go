package camera

import (
	"math"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
)

// PathPoint3D is one control point of a multi-segment 3D cubic Bézier path.
// In and Out are handle offsets relative to Pos.
type PathPoint3D struct {
	Pos  math3d.Vec3
	In   math3d.Vec3
	Out  math3d.Vec3
	Tilt float32 // Roll angle around the path tangent in radians.
}

// Path3D is a multi-segment arc-length parameterized 3D cubic Bézier curve implementing math3d.Curve3D.
type Path3D struct {
	segs   []*math3d.CubicBezier3D
	cumLen []float32
	total  float32
	closed bool
	tilts  []float32
}

var _ math3d.Curve3D = (*Path3D)(nil)

// NewPath3D builds a multi-segment cubic Bézier Path3D from points. At least 2 points are required for non-empty segments; fewer than 2 points produces a zero-length degenerate path at the single point or origin.
func NewPath3D(points []PathPoint3D, closed bool) *Path3D {
	n := len(points)
	if n == 0 {
		return &Path3D{}
	}
	if n == 1 {
		seg := math3d.NewCubicBezier3D(points[0].Pos, points[0].Pos, points[0].Pos, points[0].Pos)
		return &Path3D{
			segs:   []*math3d.CubicBezier3D{seg},
			cumLen: []float32{0, 0},
			closed: closed,
			tilts:  []float32{points[0].Tilt},
		}
	}
	segCount := n - 1
	if closed {
		segCount = n
	}
	p := &Path3D{
		segs:   make([]*math3d.CubicBezier3D, segCount),
		cumLen: make([]float32, segCount+1),
		closed: closed,
		tilts:  make([]float32, n),
	}
	for i := range n {
		p.tilts[i] = points[i].Tilt
	}
	var acc float32
	for i := range segCount {
		a := points[i]
		b := points[(i+1)%n]
		p0 := a.Pos
		p1 := a.Pos.Add(a.Out)
		p2 := b.Pos.Add(b.In)
		p3 := b.Pos
		seg := math3d.NewCubicBezier3D(p0, p1, p2, p3)
		p.segs[i] = seg
		acc += seg.Length()
		p.cumLen[i+1] = acc
	}
	p.total = acc
	return p
}

// Closed reports whether the path forms a closed loop.
func (p *Path3D) Closed() bool { return p != nil && p.closed }

// Length returns the total arc length of the path.
func (p *Path3D) Length() float32 {
	if p == nil {
		return 0
	}
	return p.total
}

func (p *Path3D) wrapDist(dist float32) float32 {
	if p == nil || !isFinite32(p.total) || p.total <= 0 {
		return 0
	}
	if !isFinite32(dist) {
		if !p.closed && math.IsInf(float64(dist), 1) {
			return p.total
		}
		return 0
	}
	if p.closed {
		d := float32(math.Mod(float64(dist), float64(p.total)))
		if d < 0 {
			d += p.total
		}
		return d
	}
	if dist < 0 {
		return 0
	}
	if dist > p.total {
		return p.total
	}
	return dist
}

func (p *Path3D) locateDist(dist float32) (int, float32) {
	if p == nil || len(p.segs) == 0 {
		return 0, 0
	}
	if p.total <= 0 {
		return 0, 0
	}
	d := p.wrapDist(dist)
	for i := range p.segs {
		if d <= p.cumLen[i+1] || i == len(p.segs)-1 {
			return i, d - p.cumLen[i]
		}
	}
	return 0, 0
}

// DistanceToT converts arc-length distance to normalized t in [0, 1].
func (p *Path3D) DistanceToT(dist float32) float32 {
	if p == nil || p.total <= 0 {
		return 0
	}
	return p.wrapDist(dist) / p.total
}

// Point evaluates the 3D position at normalized arc-length progress t in [0, 1].
func (p *Path3D) Point(t float32) math3d.Vec3 {
	if p == nil || len(p.segs) == 0 {
		return math3d.Vec3{}
	}
	return p.PointAtDistance(t * p.total)
}

// PointAtDistance evaluates the 3D position at arc-length distance dist.
func (p *Path3D) PointAtDistance(dist float32) math3d.Vec3 {
	if p == nil || len(p.segs) == 0 {
		return math3d.Vec3{}
	}
	idx, local := p.locateDist(dist)
	return p.segs[idx].PointAtDistance(local)
}

// Tangent evaluates the unit forward tangent at normalized progress t in [0, 1].
func (p *Path3D) Tangent(t float32) math3d.Vec3 {
	if p == nil || len(p.segs) == 0 {
		return math3d.Vec3Forward()
	}
	return p.TangentAtDistance(t * p.total)
}

// TangentAtDistance evaluates the unit forward tangent at arc-length distance dist.
func (p *Path3D) TangentAtDistance(dist float32) math3d.Vec3 {
	if p == nil || len(p.segs) == 0 {
		return math3d.Vec3Forward()
	}
	idx, local := p.locateDist(dist)
	return p.segs[idx].TangentAtDistance(local)
}

// FrameAt evaluates a smooth Rotation-Minimizing Frame at normalized progress t in [0, 1].
func (p *Path3D) FrameAt(t float32, worldUp math3d.Vec3) math3d.CurveFrame {
	if p == nil || len(p.segs) == 0 {
		return math3d.CurveFrame{Tangent: math3d.Vec3Forward(), Up: math3d.Vec3Up(), Right: math3d.Vec3Right()}
	}
	if worldUp.LenSq() < 1e-12 {
		worldUp = math3d.Vec3Up()
	}
	return p.frameAtDist(t*p.total, worldUp)
}

// FrameAtDistance evaluates a Rotation-Minimizing Frame at arc-length distance dist.
func (p *Path3D) FrameAtDistance(dist float32) math3d.CurveFrame {
	return p.frameAtDist(dist, math3d.Vec3Up())
}

func (p *Path3D) frameAtDist(dist float32, worldUp math3d.Vec3) math3d.CurveFrame {
	idx, local := p.locateDist(dist)
	seg := p.segs[idx]
	segLen := seg.Length()
	segT := float32(0)
	if segLen > 0 {
		segT = seg.DistanceToT(local)
	}
	frame := seg.FrameAt(segT, worldUp)
	if len(p.tilts) > 1 {
		tiltA := p.tilts[idx%len(p.tilts)]
		tiltB := p.tilts[(idx+1)%len(p.tilts)]
		tilt := tiltA + (tiltB-tiltA)*segT
		if isFinite32(tilt) && tilt != 0 {
			q := math3d.QuatFromAxisAngle(frame.Tangent, tilt)
			frame.Up = q.RotateVec3(frame.Up).Norm()
			frame.Right = frame.Tangent.Cross(frame.Up).Norm()
		}
	}
	return frame
}

// ClosestT3D returns the normalized parameter t in [0, 1] on curve closest to pos.
func ClosestT3D(curve math3d.Curve3D, pos math3d.Vec3) float32 {
	if curve == nil || curve.Length() <= 0 || !isFiniteVec3(pos) {
		return 0
	}
	const samples = 64
	bestT := float32(0)
	bestD2 := float32(math.Inf(1))
	for i := 0; i <= samples; i++ {
		t := float32(i) / float32(samples)
		pt := curve.Point(t)
		d2 := pt.Sub(pos).LenSq()
		if d2 < bestD2 {
			bestD2 = d2
			bestT = t
		}
	}
	step := float32(1) / float32(samples)
	lo := bestT - step
	hi := bestT + step
	if !curve.Closed() {
		lo = max(float32(0), lo)
		hi = min(float32(1), hi)
	}
	const phi = 0.6180339887498949
	for range 16 {
		m1 := hi - (hi-lo)*float32(phi)
		m2 := lo + (hi-lo)*float32(phi)
		d1 := curve.Point(wrapUnitT(m1, curve.Closed())).Sub(pos).LenSq()
		d2 := curve.Point(wrapUnitT(m2, curve.Closed())).Sub(pos).LenSq()
		if d1 < d2 {
			hi = m2
		} else {
			lo = m1
		}
	}
	return wrapUnitT(0.5*(lo+hi), curve.Closed())
}

func wrapUnitT(t float32, closed bool) float32 {
	if !isFinite32(t) {
		return 0
	}
	if closed {
		u := float32(math.Mod(float64(t), 1))
		if u < 0 {
			u += 1
		}
		return u
	}
	return clampUnit32(t)
}

package math2d

import "math"

// Curve2D is a parameterized 2D curve supporting arc-length reparameterization.
//
// Parameter t lies in [0, 1]. Open curves clamp out-of-range t and dist values;
// closed curves wrap out-of-range values around the loop.
type Curve2D interface {
	// Point evaluates the 2D position at parameter t in [0, 1].
	Point(t float32) Vec2
	// Tangent evaluates the unit forward tangent vector at parameter t in [0, 1].
	Tangent(t float32) Vec2
	// Length returns the total arc length of the curve.
	Length() float32
	// DistanceToT maps an arc-length distance in [0, Length()] to parameter t in [0, 1].
	DistanceToT(dist float32) float32
	// PointAtDistance evaluates the 2D position at arc-length distance dist.
	PointAtDistance(dist float32) Vec2
	// TangentAtDistance evaluates the unit forward tangent at arc-length distance dist.
	TangentAtDistance(dist float32) Vec2
	// Closed reports whether the curve forms a closed loop.
	Closed() bool
}

// Compile-time interface checks for all 2D curve types.
var (
	_ Curve2D = (*LineCurve2D)(nil)
	_ Curve2D = (*QuadraticBezier2D)(nil)
	_ Curve2D = (*CubicBezier2D)(nil)
	_ Curve2D = (*EllipseCurve2D)(nil)
	_ Curve2D = (*SplineCurve2D)(nil)
	_ Curve2D = (*Path2D)(nil)
	_ Curve2D = (*Shape2D)(nil)
)

const defaultCurveDivisions = 12

// 5-point Gauss-Legendre quadrature nodes and weights on [-1, 1].
var (
	gl5Nodes2D = [5]float64{
		-0.9061798459386640,
		-0.5384693101056831,
		0.0,
		0.5384693101056831,
		0.9061798459386640,
	}
	gl5Weights2D = [5]float64{
		0.23692688505618908,
		0.47862867049936647,
		0.5688888888888889,
		0.47862867049936647,
		0.23692688505618908,
	}
)

func clamp32(v, lo, hi float32) float32 {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

func clamp64(v, lo, hi float64) float64 {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

// LineCurve2D is a straight 2D line segment from Start to End implementing Curve2D.
type LineCurve2D struct {
	Start Vec2
	End   Vec2
}

// NewLineCurve2D constructs a 2D line segment from start to end.
func NewLineCurve2D(start, end Vec2) *LineCurve2D {
	return &LineCurve2D{Start: start, End: end}
}

// Point evaluates the position along the line segment at parameter t clamped to [0, 1].
func (c *LineCurve2D) Point(t float32) Vec2 {
	if c == nil {
		return Vec2{}
	}
	return c.Start.Lerp(c.End, clamp32(t, 0, 1))
}

// Derivative returns the constant parametric derivative End - Start.
func (c *LineCurve2D) Derivative(_ float32) Vec2 {
	if c == nil {
		return Vec2{}
	}
	return c.End.Sub(c.Start)
}

// Tangent returns the unit direction from Start to End, or Zero if Start == End.
func (c *LineCurve2D) Tangent(_ float32) Vec2 {
	if c == nil {
		return Vec2{}
	}
	return c.End.Sub(c.Start).Normalize()
}

// Length returns the Euclidean length of the line segment.
func (c *LineCurve2D) Length() float32 {
	if c == nil {
		return 0
	}
	return c.Start.Dist(c.End)
}

// DistanceToT maps an arc-length distance in [0, Length()] to parameter t in [0, 1].
func (c *LineCurve2D) DistanceToT(dist float32) float32 {
	if c == nil {
		return 0
	}
	l := c.Length()
	if l <= 0 || dist <= 0 {
		return 0
	}
	if dist >= l {
		return 1
	}
	return dist / l
}

// PointAtDistance evaluates the point at arc-length distance dist along the line.
func (c *LineCurve2D) PointAtDistance(dist float32) Vec2 {
	if c == nil {
		return Vec2{}
	}
	return c.Point(c.DistanceToT(dist))
}

// TangentAtDistance evaluates the unit tangent at arc-length distance dist.
func (c *LineCurve2D) TangentAtDistance(dist float32) Vec2 {
	if c == nil {
		return Vec2{}
	}
	return c.Tangent(c.DistanceToT(dist))
}

// Closed reports false because a single line segment is open.
func (c *LineCurve2D) Closed() bool { return false }

// Points samples divisions+1 evenly parameterized points along the line segment.
// If divisions <= 0, it returns the two endpoints [Start, End].
func (c *LineCurve2D) Points(divisions int) []Vec2 {
	if c == nil {
		return nil
	}
	if divisions <= 0 {
		return []Vec2{c.Start, c.End}
	}
	return sampleCurveParam(c, divisions, false)
}

// SpacedPoints samples divisions+1 points at uniform arc-length spacing along the line.
func (c *LineCurve2D) SpacedPoints(divisions int) []Vec2 {
	if c == nil {
		return nil
	}
	if divisions <= 0 {
		divisions = 1
	}
	return sampleCurveSpaced(c, divisions, false)
}

// cubicPoly2D represents P(u) = ((a*u + b)*u + c)*u + d for u in [0, 1].
// All products are explicitly rounded before addition to prevent arm64 FMA contraction.
type cubicPoly2D struct {
	a, b, c, d Vec2
}

func (p cubicPoly2D) point(u float32) Vec2 {
	u64 := float64(u)
	x1 := float64(float64(p.a.X)*u64) + float64(p.b.X)
	x2 := float64(x1*u64) + float64(p.c.X)
	x3 := float64(x2*u64) + float64(p.d.X)

	y1 := float64(float64(p.a.Y)*u64) + float64(p.b.Y)
	y2 := float64(y1*u64) + float64(p.c.Y)
	y3 := float64(y2*u64) + float64(p.d.Y)
	return Vec2{X: float32(x3), Y: float32(y3)}
}

func (p cubicPoly2D) deriv(u float32) Vec2 {
	u64 := float64(u)
	ax3 := float64(3 * float64(p.a.X))
	bx2 := float64(2 * float64(p.b.X))
	dx := float64(float64(float64(ax3*u64)+bx2)*u64) + float64(p.c.X)

	ay3 := float64(3 * float64(p.a.Y))
	by2 := float64(2 * float64(p.b.Y))
	dy := float64(float64(float64(ay3*u64)+by2)*u64) + float64(p.c.Y)
	return Vec2{X: float32(dx), Y: float32(dy)}
}

func (p cubicPoly2D) speed64(u float64) float64 {
	ax3 := float64(3 * float64(p.a.X))
	bx2 := float64(2 * float64(p.b.X))
	dx := float64(float64(float64(ax3*u)+bx2)*u) + float64(p.c.X)

	ay3 := float64(3 * float64(p.a.Y))
	by2 := float64(2 * float64(p.b.Y))
	dy := float64(float64(float64(ay3*u)+by2)*u) + float64(p.c.Y)
	return math.Sqrt(float64(dx*dx) + float64(dy*dy))
}

func integrateCubic2D(seg cubicPoly2D, u0, u1 float64) float64 {
	mid := float64(0.5 * (u0 + u1))
	half := float64(0.5 * (u1 - u0))
	var sum float64
	for i := range 5 {
		node := mid + float64(half*gl5Nodes2D[i])
		sum += float64(gl5Weights2D[i] * seg.speed64(node))
	}
	return float64(half * sum)
}

func cubic2DFromQuadBezier(p0, p1, p2 Vec2) cubicPoly2D {
	p0x, p0y := float64(p0.X), float64(p0.Y)
	p1x, p1y := float64(p1.X), float64(p1.Y)
	p2x, p2y := float64(p2.X), float64(p2.Y)
	return cubicPoly2D{
		b: Vec2{
			X: float32((p0x - float64(2*p1x)) + p2x),
			Y: float32((p0y - float64(2*p1y)) + p2y),
		},
		c: Vec2{
			X: float32(2 * (p1x - p0x)),
			Y: float32(2 * (p1y - p0y)),
		},
		d: p0,
	}
}

func cubic2DFromBezier(p0, p1, p2, p3 Vec2) cubicPoly2D {
	p0x, p0y := float64(p0.X), float64(p0.Y)
	p1x, p1y := float64(p1.X), float64(p1.Y)
	p2x, p2y := float64(p2.X), float64(p2.Y)
	p3x, p3y := float64(p3.X), float64(p3.Y)
	return cubicPoly2D{
		a: Vec2{
			X: float32(((-p0x + float64(3*p1x)) - float64(3*p2x)) + p3x),
			Y: float32(((-p0y + float64(3*p1y)) - float64(3*p2y)) + p3y),
		},
		b: Vec2{
			X: float32((float64(3*p0x) - float64(6*p1x)) + float64(3*p2x)),
			Y: float32((float64(3*p0y) - float64(6*p1y)) + float64(3*p2y)),
		},
		c: Vec2{
			X: float32(float64(-3*p0x) + float64(3*p1x)),
			Y: float32(float64(-3*p0y) + float64(3*p1y)),
		},
		d: p0,
	}
}

func cubic2DFromHermite(p0, m0, p1, m1 Vec2) cubicPoly2D {
	p0x, p0y := float64(p0.X), float64(p0.Y)
	m0x, m0y := float64(m0.X), float64(m0.Y)
	p1x, p1y := float64(p1.X), float64(p1.Y)
	m1x, m1y := float64(m1.X), float64(m1.Y)
	return cubicPoly2D{
		a: Vec2{
			X: float32(((float64(2*p0x) - float64(2*p1x)) + m0x) + m1x),
			Y: float32(((float64(2*p0y) - float64(2*p1y)) + m0y) + m1y),
		},
		b: Vec2{
			X: float32(((float64(-3*p0x) + float64(3*p1x)) - float64(2*m0x)) - m1x),
			Y: float32(((float64(-3*p0y) + float64(3*p1y)) - float64(2*m0y)) - m1y),
		},
		c: m0,
		d: p0,
	}
}

type splineCore2D struct {
	segments      []cubicPoly2D
	samplesPerSeg int
	cumLen        []float64
	length        float32
	closed        bool
	fallbackPoint Vec2
}

func newSplineCore2D(segments []cubicPoly2D, closed bool, fallbackPoint Vec2) splineCore2D {
	core := splineCore2D{
		segments:      segments,
		closed:        closed,
		fallbackPoint: fallbackPoint,
	}
	core.buildTable()
	return core
}

func (c *splineCore2D) buildTable() {
	nSeg := len(c.segments)
	if nSeg == 0 {
		return
	}
	if nSeg == 1 {
		c.samplesPerSeg = 64
	} else {
		c.samplesPerSeg = 32
	}
	totalSteps := nSeg * c.samplesPerSeg
	cumLen := make([]float64, totalSteps+1)
	invSub := 1.0 / float64(c.samplesPerSeg)
	var acc float64
	for segIdx := range nSeg {
		seg := c.segments[segIdx]
		for sub := 1; sub <= c.samplesPerSeg; sub++ {
			idx := segIdx*c.samplesPerSeg + sub
			u0 := float64(float64(sub-1) * invSub)
			u1 := float64(float64(sub) * invSub)
			acc += integrateCubic2D(seg, u0, u1)
			cumLen[idx] = acc
		}
	}
	c.cumLen = cumLen
	c.length = float32(acc)
}

func (c *splineCore2D) normalizeT(t float32) float32 {
	if c.closed {
		if t < 0 || t > 1 {
			t = float32(float64(t) - math.Floor(float64(t)))
			if t >= 1 {
				t = 0
			}
		}
		return t
	}
	return clamp32(t, 0, 1)
}

func (c *splineCore2D) locateSegment(t float32) (int, float32) {
	n := len(c.segments)
	if n == 1 {
		return 0, t
	}
	if t <= 0 {
		return 0, 0
	}
	if t >= 1 {
		return n - 1, 1
	}
	scaled := float32(t * float32(n))
	seg := int(scaled)
	if seg >= n {
		return n - 1, 1
	}
	return seg, scaled - float32(seg)
}

func (c *splineCore2D) pointNorm(t float32) Vec2 {
	if len(c.segments) == 0 {
		return c.fallbackPoint
	}
	seg, u := c.locateSegment(t)
	return c.segments[seg].point(u)
}

func (c *splineCore2D) derivNorm(t float32) Vec2 {
	if len(c.segments) == 0 {
		return Vec2{}
	}
	seg, u := c.locateSegment(t)
	d := c.segments[seg].deriv(u)
	if len(c.segments) > 1 {
		return d.Scale(float32(len(c.segments)))
	}
	return d
}

func (c *splineCore2D) tangentNorm(t float32) Vec2 {
	if len(c.segments) == 0 {
		return Vec2{}
	}
	if d := c.derivNorm(t); d.LenSq() > 1e-12 {
		return d.Normalize()
	}
	const step = 1e-3
	if t+step <= 1 {
		if d2 := c.derivNorm(t + step); d2.LenSq() > 1e-12 {
			return d2.Normalize()
		}
	}
	if t-step >= 0 {
		if d2 := c.derivNorm(t - step); d2.LenSq() > 1e-12 {
			return d2.Normalize()
		}
	}
	t0 := clamp32(t-step, 0, 1)
	t1 := clamp32(t+step, 0, 1)
	if chord := c.pointNorm(t1).Sub(c.pointNorm(t0)); chord.LenSq() > 1e-12 {
		return chord.Normalize()
	}
	return Vec2{}
}

func (c *splineCore2D) point(t float32) Vec2 {
	if len(c.segments) == 0 {
		return c.fallbackPoint
	}
	return c.pointNorm(c.normalizeT(t))
}

func (c *splineCore2D) derivative(t float32) Vec2 {
	if len(c.segments) == 0 {
		return Vec2{}
	}
	return c.derivNorm(c.normalizeT(t))
}

func (c *splineCore2D) tangent(t float32) Vec2 {
	if len(c.segments) == 0 {
		return Vec2{}
	}
	return c.tangentNorm(c.normalizeT(t))
}

func (c *splineCore2D) distanceToT(dist float32) float32 {
	if len(c.segments) == 0 || c.length <= 0 {
		return 0
	}
	if c.closed {
		if dist == c.length {
			return 1
		}
		if dist < 0 || dist > c.length {
			d64 := math.Mod(float64(dist), float64(c.length))
			if d64 < 0 {
				d64 += float64(c.length)
			}
			dist = float32(d64)
		}
		if dist <= 0 {
			return 0
		}
		if dist >= c.length {
			return 1
		}
	} else {
		if dist <= 0 {
			return 0
		}
		if dist >= c.length {
			return 1
		}
	}

	lo, hi := 0, len(c.cumLen)-1
	for lo+1 < hi {
		mid := int(uint(lo+hi) >> 1)
		if c.cumLen[mid] <= float64(dist) {
			lo = mid
		} else {
			hi = mid
		}
	}

	s0 := c.cumLen[lo]
	s1 := c.cumLen[lo+1]
	ds := s1 - s0

	segIdx := lo / c.samplesPerSeg
	sub := lo - segIdx*c.samplesPerSeg
	invSub := 1.0 / float64(c.samplesPerSeg)
	u0 := float64(float64(sub) * invSub)
	u1 := float64(float64(sub+1) * invSub)
	if ds <= 1e-12 {
		return float32((float64(segIdx) + u0) / float64(len(c.segments)))
	}

	targetDelta := float64(dist) - s0
	u := u0 + float64((u1-u0)*(targetDelta/ds))
	uLo, uHi := u0, u1
	seg := c.segments[segIdx]

	tol := float64(1e-6 * ds)
	if tol < 1e-12 {
		tol = 1e-12
	}
	for range 6 {
		curDelta := integrateCubic2D(seg, u0, u)
		err := curDelta - targetDelta
		if math.Abs(err) <= tol {
			break
		}
		if err < 0 {
			uLo = u
		} else {
			uHi = u
		}
		speed := seg.speed64(u)
		var nextU float64
		if speed > 1e-9 {
			nextU = u - (err / speed)
		} else {
			nextU = float64(0.5 * (uLo + uHi))
		}
		if nextU <= uLo || nextU >= uHi {
			nextU = float64(0.5 * (uLo + uHi))
		}
		if math.Abs(nextU-u) < 1e-7 {
			u = nextU
			break
		}
		u = nextU
	}

	t := float32((float64(segIdx) + u) / float64(len(c.segments)))
	return clamp32(t, 0, 1)
}

// QuadraticBezier2D is a 2D quadratic Bézier curve defined by three control points.
type QuadraticBezier2D struct {
	core splineCore2D
}

// NewQuadraticBezier2D constructs a 2D quadratic Bézier curve from p0 through
// control point p1 to p2 with precomputed Gauss-Legendre arc-length parameterization.
func NewQuadraticBezier2D(p0, p1, p2 Vec2) *QuadraticBezier2D {
	segs := []cubicPoly2D{cubic2DFromQuadBezier(p0, p1, p2)}
	return &QuadraticBezier2D{core: newSplineCore2D(segs, false, p0)}
}

// Point evaluates the curve position at parameter t in [0, 1].
func (c *QuadraticBezier2D) Point(t float32) Vec2 {
	if c == nil {
		return Vec2{}
	}
	return c.core.point(t)
}

// Derivative evaluates the unnormalized first derivative dP/dt at parameter t in [0, 1].
func (c *QuadraticBezier2D) Derivative(t float32) Vec2 {
	if c == nil {
		return Vec2{}
	}
	return c.core.derivative(t)
}

// Tangent evaluates the unit forward tangent at parameter t in [0, 1].
func (c *QuadraticBezier2D) Tangent(t float32) Vec2 {
	if c == nil {
		return Vec2{}
	}
	return c.core.tangent(t)
}

// Length returns the total arc length of the curve.
func (c *QuadraticBezier2D) Length() float32 {
	if c == nil {
		return 0
	}
	return c.core.length
}

// DistanceToT maps an arc-length distance in [0, Length()] to parameter t in [0, 1].
func (c *QuadraticBezier2D) DistanceToT(dist float32) float32 {
	if c == nil {
		return 0
	}
	return c.core.distanceToT(dist)
}

// PointAtDistance evaluates the curve position at arc-length distance dist.
func (c *QuadraticBezier2D) PointAtDistance(dist float32) Vec2 {
	if c == nil {
		return Vec2{}
	}
	return c.core.point(c.core.distanceToT(dist))
}

// TangentAtDistance evaluates the unit tangent at arc-length distance dist.
func (c *QuadraticBezier2D) TangentAtDistance(dist float32) Vec2 {
	if c == nil {
		return Vec2{}
	}
	return c.core.tangent(c.core.distanceToT(dist))
}

// Closed reports false because a single quadratic Bézier segment is open.
func (c *QuadraticBezier2D) Closed() bool { return false }

// Points samples divisions+1 points evenly in parameter t along the curve.
func (c *QuadraticBezier2D) Points(divisions int) []Vec2 {
	if c == nil {
		return nil
	}
	return sampleCurveParam(c, normalizeDivisions(divisions), false)
}

// SpacedPoints samples divisions+1 points evenly by arc length along the curve.
func (c *QuadraticBezier2D) SpacedPoints(divisions int) []Vec2 {
	if c == nil {
		return nil
	}
	return sampleCurveSpaced(c, normalizeDivisions(divisions), false)
}

// CubicBezier2D is a 2D cubic Bézier curve defined by four control points.
type CubicBezier2D struct {
	core splineCore2D
}

// NewCubicBezier2D constructs a 2D cubic Bézier curve from p0 to p3 with control
// handles p1 and p2 and precomputed Gauss-Legendre arc-length parameterization.
func NewCubicBezier2D(p0, p1, p2, p3 Vec2) *CubicBezier2D {
	segs := []cubicPoly2D{cubic2DFromBezier(p0, p1, p2, p3)}
	return &CubicBezier2D{core: newSplineCore2D(segs, false, p0)}
}

// Point evaluates the curve position at parameter t in [0, 1].
func (c *CubicBezier2D) Point(t float32) Vec2 {
	if c == nil {
		return Vec2{}
	}
	return c.core.point(t)
}

// Derivative evaluates the unnormalized first derivative dP/dt at parameter t in [0, 1].
func (c *CubicBezier2D) Derivative(t float32) Vec2 {
	if c == nil {
		return Vec2{}
	}
	return c.core.derivative(t)
}

// Tangent evaluates the unit forward tangent at parameter t in [0, 1].
func (c *CubicBezier2D) Tangent(t float32) Vec2 {
	if c == nil {
		return Vec2{}
	}
	return c.core.tangent(t)
}

// Length returns the total arc length of the curve.
func (c *CubicBezier2D) Length() float32 {
	if c == nil {
		return 0
	}
	return c.core.length
}

// DistanceToT maps an arc-length distance in [0, Length()] to parameter t in [0, 1].
func (c *CubicBezier2D) DistanceToT(dist float32) float32 {
	if c == nil {
		return 0
	}
	return c.core.distanceToT(dist)
}

// PointAtDistance evaluates the curve position at arc-length distance dist.
func (c *CubicBezier2D) PointAtDistance(dist float32) Vec2 {
	if c == nil {
		return Vec2{}
	}
	return c.core.point(c.core.distanceToT(dist))
}

// TangentAtDistance evaluates the unit tangent at arc-length distance dist.
func (c *CubicBezier2D) TangentAtDistance(dist float32) Vec2 {
	if c == nil {
		return Vec2{}
	}
	return c.core.tangent(c.core.distanceToT(dist))
}

// Closed reports false because a single cubic Bézier segment is open.
func (c *CubicBezier2D) Closed() bool { return false }

// Points samples divisions+1 points evenly in parameter t along the curve.
func (c *CubicBezier2D) Points(divisions int) []Vec2 {
	if c == nil {
		return nil
	}
	return sampleCurveParam(c, normalizeDivisions(divisions), false)
}

// SpacedPoints samples divisions+1 points evenly by arc length along the curve.
func (c *CubicBezier2D) SpacedPoints(divisions int) []Vec2 {
	if c == nil {
		return nil
	}
	return sampleCurveSpaced(c, normalizeDivisions(divisions), false)
}

// ellipseDeltaAngle2D resolves the signed angular sweep (radians) and closed flag,
// using a float32-safe tolerance around 2*pi.
func ellipseDeltaAngle2D(startAngle, endAngle float32, clockwise bool) (delta float64, closed bool) {
	const (
		twoPi    = 2 * math.Pi
		angleEps = 1e-5
	)
	raw := float64(endAngle) - float64(startAngle)
	if math.Abs(raw) <= angleEps {
		return 0, false
	}
	if math.Abs(math.Abs(raw)-twoPi) <= angleEps {
		if clockwise {
			return -twoPi, true
		}
		return twoPi, true
	}
	d := math.Mod(raw, twoPi)
	if d < 0 {
		d += twoPi
	}
	if d <= angleEps || twoPi-d <= angleEps {
		if clockwise {
			return -twoPi, true
		}
		return twoPi, true
	}
	if clockwise {
		return d - twoPi, false
	}
	return d, false
}

const ellipse2DTableSteps = 64

// EllipseCurve2D is a 2D elliptical or circular arc centered at center with semi-axes
// radiusX and radiusY, optional axis rotation, and Gauss-Legendre arc-length parameterization.
//
// When clockwise is false, the angle increases from +X toward +Y (counter-clockwise in
// Cartesian Y-up XY coordinates); when clockwise is true, the angle decreases. When the
// sweep spans a full 2π revolution, Closed reports true.
type EllipseCurve2D struct {
	center     Vec2
	radiusX    float64
	radiusY    float64
	startAngle float64
	deltaAngle float64
	cosRot     float64
	sinRot     float64
	closed     bool
	cumLen     []float64
	length     float32
}

// NewEllipseCurve2D constructs a 2D elliptical arc centered at center with semi-axes
// radiusX and radiusY, sweeping from startAngle to endAngle (radians), rotated by
// rotation radians from +X toward +Y.
func NewEllipseCurve2D(center Vec2, radiusX, radiusY, startAngle, endAngle float32, clockwise bool, rotation float32) *EllipseCurve2D {
	delta, closed := ellipseDeltaAngle2D(startAngle, endAngle, clockwise)
	var sn, cs float64
	if rotation == 0 {
		cs = 1
	} else {
		sn, cs = math.Sincos(float64(rotation))
	}
	e := &EllipseCurve2D{
		center:     center,
		radiusX:    float64(radiusX),
		radiusY:    float64(radiusY),
		startAngle: float64(startAngle),
		deltaAngle: delta,
		cosRot:     cs,
		sinRot:     sn,
		closed:     closed,
	}
	e.buildTable()
	return e
}

// NewArcCurve2D constructs a 2D circular arc of radius centered at center, sweeping
// from startAngle to endAngle (radians).
func NewArcCurve2D(center Vec2, radius, startAngle, endAngle float32, clockwise bool) *EllipseCurve2D {
	return NewEllipseCurve2D(center, radius, radius, startAngle, endAngle, clockwise, 0)
}

func (c *EllipseCurve2D) normalizeT(t float32) float32 {
	if c.closed {
		if t < 0 || t > 1 {
			t = float32(float64(t) - math.Floor(float64(t)))
			if t >= 1 {
				t = 0
			}
		}
		return t
	}
	return clamp32(t, 0, 1)
}

func (c *EllipseCurve2D) pointAtU(u float64) Vec2 {
	a := c.startAngle + float64(u*c.deltaAngle)
	sn, cs := math.Sincos(a)
	lx := float64(c.radiusX * cs)
	ly := float64(c.radiusY * sn)
	x := float64(c.center.X) + (float64(lx*c.cosRot) - float64(ly*c.sinRot))
	y := float64(c.center.Y) + (float64(lx*c.sinRot) + float64(ly*c.cosRot))
	return Vec2{X: float32(x), Y: float32(y)}
}

func (c *EllipseCurve2D) derivAtU(u float64) Vec2 {
	a := c.startAngle + float64(u*c.deltaAngle)
	sn, cs := math.Sincos(a)
	dlx := float64(float64(-c.radiusX*sn) * c.deltaAngle)
	dly := float64(float64(c.radiusY*cs) * c.deltaAngle)
	dx := float64(dlx*c.cosRot) - float64(dly*c.sinRot)
	dy := float64(dlx*c.sinRot) + float64(dly*c.cosRot)
	return Vec2{X: float32(dx), Y: float32(dy)}
}

func (c *EllipseCurve2D) speed64(u float64) float64 {
	a := c.startAngle + float64(u*c.deltaAngle)
	sn, cs := math.Sincos(a)
	dlx := float64(float64(-c.radiusX*sn) * c.deltaAngle)
	dly := float64(float64(c.radiusY*cs) * c.deltaAngle)
	return math.Sqrt(float64(dlx*dlx) + float64(dly*dly))
}

func (c *EllipseCurve2D) integrate(u0, u1 float64) float64 {
	mid := float64(0.5 * (u0 + u1))
	half := float64(0.5 * (u1 - u0))
	var sum float64
	for i := range 5 {
		node := mid + float64(half*gl5Nodes2D[i])
		sum += float64(gl5Weights2D[i] * c.speed64(node))
	}
	return float64(half * sum)
}

func (c *EllipseCurve2D) buildTable() {
	cumLen := make([]float64, ellipse2DTableSteps+1)
	invSteps := 1.0 / float64(ellipse2DTableSteps)
	var acc float64
	for i := 1; i <= ellipse2DTableSteps; i++ {
		u0 := float64(float64(i-1) * invSteps)
		u1 := float64(float64(i) * invSteps)
		acc += c.integrate(u0, u1)
		cumLen[i] = acc
	}
	c.cumLen = cumLen
	c.length = float32(acc)
}

// Point evaluates the 2D position on the elliptical arc at parameter t in [0, 1].
func (c *EllipseCurve2D) Point(t float32) Vec2 {
	if c == nil {
		return Vec2{}
	}
	return c.pointAtU(float64(c.normalizeT(t)))
}

// Derivative evaluates the unnormalized first derivative dP/dt at parameter t in [0, 1].
func (c *EllipseCurve2D) Derivative(t float32) Vec2 {
	if c == nil {
		return Vec2{}
	}
	return c.derivAtU(float64(c.normalizeT(t)))
}

// Tangent evaluates the unit forward tangent at parameter t in [0, 1].
func (c *EllipseCurve2D) Tangent(t float32) Vec2 {
	if c == nil {
		return Vec2{}
	}
	u := float64(c.normalizeT(t))
	if d := c.derivAtU(u); d.LenSq() > 1e-12 {
		return d.Normalize()
	}
	const step = 1e-3
	if u+step <= 1 {
		if d2 := c.derivAtU(u + step); d2.LenSq() > 1e-12 {
			return d2.Normalize()
		}
	}
	if u-step >= 0 {
		if d2 := c.derivAtU(u - step); d2.LenSq() > 1e-12 {
			return d2.Normalize()
		}
	}
	return Vec2{}
}

// Length returns the total arc length of the elliptical arc.
func (c *EllipseCurve2D) Length() float32 {
	if c == nil {
		return 0
	}
	return c.length
}

// DistanceToT maps an arc-length distance in [0, Length()] to parameter t in [0, 1].
func (c *EllipseCurve2D) DistanceToT(dist float32) float32 {
	if c == nil || c.length <= 0 {
		return 0
	}
	if c.closed {
		if dist == c.length {
			return 1
		}
		if dist < 0 || dist > c.length {
			d64 := math.Mod(float64(dist), float64(c.length))
			if d64 < 0 {
				d64 += float64(c.length)
			}
			dist = float32(d64)
		}
		if dist <= 0 {
			return 0
		}
		if dist >= c.length {
			return 1
		}
	} else {
		if dist <= 0 {
			return 0
		}
		if dist >= c.length {
			return 1
		}
	}

	lo, hi := 0, len(c.cumLen)-1
	for lo+1 < hi {
		mid := int(uint(lo+hi) >> 1)
		if c.cumLen[mid] <= float64(dist) {
			lo = mid
		} else {
			hi = mid
		}
	}
	s0 := c.cumLen[lo]
	s1 := c.cumLen[lo+1]
	ds := s1 - s0
	invSteps := 1.0 / float64(ellipse2DTableSteps)
	u0 := float64(float64(lo) * invSteps)
	u1 := float64(float64(lo+1) * invSteps)
	if ds <= 1e-12 {
		return float32(u0)
	}

	targetDelta := float64(dist) - s0
	u := u0 + float64((u1-u0)*(targetDelta/ds))
	uLo, uHi := u0, u1
	tol := float64(1e-6 * ds)
	if tol < 1e-12 {
		tol = 1e-12
	}
	for range 6 {
		curDelta := c.integrate(u0, u)
		err := curDelta - targetDelta
		if math.Abs(err) <= tol {
			break
		}
		if err < 0 {
			uLo = u
		} else {
			uHi = u
		}
		speed := c.speed64(u)
		var nextU float64
		if speed > 1e-9 {
			nextU = u - (err / speed)
		} else {
			nextU = float64(0.5 * (uLo + uHi))
		}
		if nextU <= uLo || nextU >= uHi {
			nextU = float64(0.5 * (uLo + uHi))
		}
		if math.Abs(nextU-u) < 1e-7 {
			u = nextU
			break
		}
		u = nextU
	}
	return clamp32(float32(u), 0, 1)
}

// PointAtDistance evaluates the 2D position at arc-length distance dist.
func (c *EllipseCurve2D) PointAtDistance(dist float32) Vec2 {
	if c == nil {
		return Vec2{}
	}
	return c.Point(c.DistanceToT(dist))
}

// TangentAtDistance evaluates the unit tangent at arc-length distance dist.
func (c *EllipseCurve2D) TangentAtDistance(dist float32) Vec2 {
	if c == nil {
		return Vec2{}
	}
	return c.Tangent(c.DistanceToT(dist))
}

// Closed reports whether the elliptical arc completes a full 2π revolution.
func (c *EllipseCurve2D) Closed() bool {
	if c == nil {
		return false
	}
	return c.closed
}

// Points samples points evenly in parameter t along the arc (divisions points when
// closed to omit the duplicate closing vertex, or divisions+1 points when open).
func (c *EllipseCurve2D) Points(divisions int) []Vec2 {
	if c == nil {
		return nil
	}
	return sampleCurveParam(c, normalizeDivisions(divisions), c.closed)
}

// SpacedPoints samples points evenly by arc length along the arc (divisions points
// when closed, or divisions+1 points when open).
func (c *EllipseCurve2D) SpacedPoints(divisions int) []Vec2 {
	if c == nil {
		return nil
	}
	return sampleCurveSpaced(c, normalizeDivisions(divisions), c.closed)
}

// SplineCurve2D is a multi-segment interpolating 2D Catmull-Rom spline with
// configurable Barry-Goldman knot parameterization (alpha in [0, 1]).
type SplineCurve2D struct {
	core  splineCore2D
	alpha float32
}

// NewSplineCurve2D constructs a centripetal (alpha = 0.5) 2D Catmull-Rom spline
// interpolating points. When closed is true, the spline loops smoothly back to points[0].
func NewSplineCurve2D(points []Vec2, closed bool) *SplineCurve2D {
	return NewSplineCurve2DAlpha(points, 0.5, closed)
}

// NewSplineCurve2DAlpha constructs a 2D Catmull-Rom spline interpolating points
// with knot parameterization exponent alpha clamped to [0, 1]:
//   - alpha = 0.0: uniform
//   - alpha = 0.5: centripetal (default)
//   - alpha = 1.0: chordal
func NewSplineCurve2DAlpha(points []Vec2, alpha float32, closed bool) *SplineCurve2D {
	alpha = clamp32(alpha, 0, 1)
	n := len(points)
	if n == 0 {
		return &SplineCurve2D{core: newSplineCore2D(nil, closed, Vec2{}), alpha: alpha}
	}
	if n == 1 {
		return &SplineCurve2D{core: newSplineCore2D(nil, closed, points[0]), alpha: alpha}
	}

	nSeg := n - 1
	if closed {
		nSeg = n
	}

	pointAt := func(i int) Vec2 {
		if closed {
			idx := ((i % n) + n) % n
			return points[idx]
		}
		if i < 0 {
			return points[0].Scale(2).Sub(points[1])
		}
		if i >= n {
			return points[n-1].Scale(2).Sub(points[n-2])
		}
		return points[i]
	}

	segs := make([]cubicPoly2D, nSeg)
	for i := range nSeg {
		segs[i] = cubic2DFromCatmullRom(pointAt(i-1), pointAt(i), pointAt(i+1), pointAt(i+2), float64(alpha))
	}
	return &SplineCurve2D{
		core:  newSplineCore2D(segs, closed, points[0]),
		alpha: alpha,
	}
}

func cubic2DFromCatmullRom(p0, p1, p2, p3 Vec2, alpha float64) cubicPoly2D {
	d1 := float64(p2.Sub(p1).Len())
	if d1 < 1e-6 {
		return cubicPoly2D{d: p1}
	}
	d0 := float64(p1.Sub(p0).Len())
	d2 := float64(p3.Sub(p2).Len())

	dt0 := knotInterval2D(d0, alpha)
	dt1 := knotInterval2D(d1, alpha)
	dt2 := knotInterval2D(d2, alpha)

	var m1, m2 Vec2
	if dt0 < 1e-6 {
		m1 = p2.Sub(p1)
	} else {
		w0 := float32(float64(dt1*dt1) / float64(dt0*(dt0+dt1)))
		w1 := float32(dt0 / (dt0 + dt1))
		m1 = p1.Sub(p0).Scale(w0).Add(p2.Sub(p1).Scale(w1))
	}

	if dt2 < 1e-6 {
		m2 = p2.Sub(p1)
	} else {
		w1 := float32(dt2 / (dt1 + dt2))
		w2 := float32(float64(dt1*dt1) / float64(dt2*(dt1+dt2)))
		m2 = p2.Sub(p1).Scale(w1).Add(p3.Sub(p2).Scale(w2))
	}

	return cubic2DFromHermite(p1, m1, p2, m2)
}

func knotInterval2D(dist, alpha float64) float64 {
	if alpha == 0 {
		return 1
	}
	if dist < 1e-6 {
		return 0
	}
	if alpha == 0.5 {
		return math.Sqrt(dist)
	}
	if alpha == 1 {
		return dist
	}
	return math.Pow(dist, alpha)
}

// Alpha returns the knot parameterization exponent in [0, 1].
func (c *SplineCurve2D) Alpha() float32 {
	if c == nil {
		return 0
	}
	return c.alpha
}

// SegmentCount returns the number of cubic segments in the spline.
func (c *SplineCurve2D) SegmentCount() int {
	if c == nil {
		return 0
	}
	return len(c.core.segments)
}

// Point evaluates the spline position at parameter t in [0, 1].
func (c *SplineCurve2D) Point(t float32) Vec2 {
	if c == nil {
		return Vec2{}
	}
	return c.core.point(t)
}

// Derivative evaluates the unnormalized first derivative dP/dt at parameter t in [0, 1].
func (c *SplineCurve2D) Derivative(t float32) Vec2 {
	if c == nil {
		return Vec2{}
	}
	return c.core.derivative(t)
}

// Tangent evaluates the unit forward tangent at parameter t in [0, 1].
func (c *SplineCurve2D) Tangent(t float32) Vec2 {
	if c == nil {
		return Vec2{}
	}
	return c.core.tangent(t)
}

// Length returns the total arc length of the spline.
func (c *SplineCurve2D) Length() float32 {
	if c == nil {
		return 0
	}
	return c.core.length
}

// DistanceToT maps an arc-length distance to parameter t in [0, 1].
func (c *SplineCurve2D) DistanceToT(dist float32) float32 {
	if c == nil {
		return 0
	}
	return c.core.distanceToT(dist)
}

// PointAtDistance evaluates the spline position at arc-length distance dist.
func (c *SplineCurve2D) PointAtDistance(dist float32) Vec2 {
	if c == nil {
		return Vec2{}
	}
	return c.core.point(c.core.distanceToT(dist))
}

// TangentAtDistance evaluates the unit tangent at arc-length distance dist.
func (c *SplineCurve2D) TangentAtDistance(dist float32) Vec2 {
	if c == nil {
		return Vec2{}
	}
	return c.core.tangent(c.core.distanceToT(dist))
}

// Closed reports whether the spline forms a closed loop.
func (c *SplineCurve2D) Closed() bool {
	if c == nil {
		return false
	}
	return c.core.closed
}

// Points samples points evenly in parameter t along the spline (divisions points
// when closed, or divisions+1 points when open).
func (c *SplineCurve2D) Points(divisions int) []Vec2 {
	if c == nil {
		return nil
	}
	return sampleCurveParam(c, normalizeDivisions(divisions), c.core.closed)
}

// SpacedPoints samples points evenly by arc length along the spline (divisions
// points when closed, or divisions+1 points when open).
func (c *SplineCurve2D) SpacedPoints(divisions int) []Vec2 {
	if c == nil {
		return nil
	}
	return sampleCurveSpaced(c, normalizeDivisions(divisions), c.core.closed)
}

func normalizeDivisions(divisions int) int {
	if divisions <= 0 {
		return defaultCurveDivisions
	}
	return divisions
}

func sampleCurveParam(c Curve2D, divisions int, omitClose bool) []Vec2 {
	count := divisions + 1
	if omitClose {
		count = divisions
	}
	pts := make([]Vec2, count)
	inv := 1.0 / float64(divisions)
	for i := range count {
		t := float32(float64(i) * inv)
		if !omitClose && i == divisions {
			t = 1
		}
		pts[i] = c.Point(t)
	}
	return pts
}

func sampleCurveSpaced(c Curve2D, divisions int, omitClose bool) []Vec2 {
	count := divisions + 1
	if omitClose {
		count = divisions
	}
	pts := make([]Vec2, count)
	total := float64(c.Length())
	if total <= 0 {
		p0 := c.Point(0)
		for i := range count {
			pts[i] = p0
		}
		return pts
	}
	inv := 1.0 / float64(divisions)
	for i := range count {
		if i == 0 {
			pts[i] = c.Point(0)
			continue
		}
		if !omitClose && i == divisions {
			pts[i] = c.Point(1)
			continue
		}
		d := float32(total * float64(float64(i)*inv))
		pts[i] = c.PointAtDistance(d)
	}
	return pts
}

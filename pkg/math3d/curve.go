package math3d

import (
	"math"
	"slices"
)

// Compile-time interface checks for 3D curve primitives and composite paths.
var (
	_ Curve3D = (*LineCurve3D)(nil)
	_ Curve3D = (*EllipseCurve3D)(nil)
	_ Curve3D = (*CurvePath3D)(nil)
)

// LineCurve3D is a straight 3D line segment from Start to End implementing Curve3D.
type LineCurve3D struct {
	Start Vec3
	End   Vec3
}

// NewLineCurve3D constructs a 3D line segment from start to end.
func NewLineCurve3D(start, end Vec3) *LineCurve3D {
	return &LineCurve3D{Start: start, End: end}
}

// Point evaluates the point along the line segment at parameter t clamped to [0, 1].
func (c *LineCurve3D) Point(t float32) Vec3 {
	if c == nil {
		return Vec3Zero()
	}
	return c.Start.Lerp(c.End, Clamp(t, 0, 1))
}

// Derivative returns the constant parametric derivative End - Start.
func (c *LineCurve3D) Derivative(_ float32) Vec3 {
	if c == nil {
		return Vec3Zero()
	}
	return c.End.Sub(c.Start)
}

// Tangent returns the unit direction from Start to End, or Vec3Zero if Start == End.
func (c *LineCurve3D) Tangent(_ float32) Vec3 {
	if c == nil {
		return Vec3Zero()
	}
	d := c.End.Sub(c.Start)
	if d.LenSq() <= 1e-12 {
		return Vec3Zero()
	}
	return d.Norm()
}

// Length returns the Euclidean length of the segment.
func (c *LineCurve3D) Length() float32 {
	if c == nil {
		return 0
	}
	return c.Start.Dist(c.End)
}

// DistanceToT maps an arc-length distance in [0, Length()] to parameter t in [0, 1].
func (c *LineCurve3D) DistanceToT(dist float32) float32 {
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

// PointAtDistance evaluates the point at arc-length distance dist along the segment.
func (c *LineCurve3D) PointAtDistance(dist float32) Vec3 {
	if c == nil {
		return Vec3Zero()
	}
	return c.Point(c.DistanceToT(dist))
}

// TangentAtDistance evaluates the unit tangent at arc-length distance dist.
func (c *LineCurve3D) TangentAtDistance(dist float32) Vec3 {
	if c == nil {
		return Vec3Zero()
	}
	return c.Tangent(c.DistanceToT(dist))
}

// FrameAt evaluates the constant Rotation-Minimizing Frame along the line at parameter t,
// initialized with worldUp.
func (c *LineCurve3D) FrameAt(t float32, worldUp Vec3) CurveFrame {
	if c == nil {
		return CurveFrame{Tangent: Vec3Forward(), Up: Vec3Up(), Right: Vec3Right()}
	}
	pos := c.Point(t)
	tan := c.Tangent(t)
	if tan.LenSq() < 1e-12 {
		tan = Vec3Forward()
	}
	up := orthoUp(tan, worldUp)
	return CurveFrame{
		Position: pos,
		Tangent:  tan,
		Up:       up,
		Right:    tan.Cross(up),
	}
}

// FrameAtDistance evaluates the Rotation-Minimizing Frame at arc-length distance dist.
func (c *LineCurve3D) FrameAtDistance(dist float32) CurveFrame {
	if c == nil {
		return CurveFrame{Tangent: Vec3Forward(), Up: Vec3Up(), Right: Vec3Right()}
	}
	return c.FrameAt(c.DistanceToT(dist), Vec3Up())
}

// Closed reports false because a single line segment is open.
func (c *LineCurve3D) Closed() bool { return false }

// ellipseDeltaAngle resolves the signed angular sweep (in radians) and whether the
// arc forms a closed full 2*pi loop. A float32-safe tolerance (1e-5 rad) ensures
// passing float32(2*math.Pi) is recognized as a full circle rather than wrapping to
// near zero.
func ellipseDeltaAngle(startAngle, endAngle float32, clockwise bool) (delta float64, closed bool) {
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

// EllipseCurve3D is a 3D elliptical or circular arc lying in the plane spanned by
// an orthonormal basis derived from xAxis and yAxis around center.
//
// Angle 0 lies along the normalized xAxis and positive angles rotate toward the
// orthogonalized yAxis (counter-clockwise when viewed from xAxis × yAxis). When the
// sweep spans a full 2π revolution, Closed reports true.
type EllipseCurve3D struct {
	center          Vec3
	uAxis           Vec3
	vAxis           Vec3
	radiusX         float64
	radiusY         float64
	startAngle      float64
	deltaAngle      float64
	closed          bool
	table           []curveSample
	length          float32
	twistCorrection float32
}

const ellipseTableSteps = 64

// NewEllipseCurve3D constructs a 3D elliptical arc centered at center in the plane
// spanned by xAxis and yAxis with semi-axes radiusX and radiusY, sweeping from
// startAngle to endAngle (in radians). When clockwise is true, the sweep runs in the
// negative angular direction (from +xAxis toward -yAxis).
//
// If xAxis is zero, it defaults to Vec3UnitX; if yAxis is zero or parallel to xAxis,
// a deterministic orthogonal axis is chosen.
func NewEllipseCurve3D(center, xAxis, yAxis Vec3, radiusX, radiusY, startAngle, endAngle float32, clockwise bool) *EllipseCurve3D {
	uAxis := Vec3UnitX()
	if xAxis.LenSq() >= 1e-12 {
		uAxis = xAxis.Norm()
	}
	vAxis := orthoUp(uAxis, yAxis)
	delta, closed := ellipseDeltaAngle(startAngle, endAngle, clockwise)

	e := &EllipseCurve3D{
		center:     center,
		uAxis:      uAxis,
		vAxis:      vAxis,
		radiusX:    float64(radiusX),
		radiusY:    float64(radiusY),
		startAngle: float64(startAngle),
		deltaAngle: delta,
		closed:     closed,
	}
	e.buildTable()
	return e
}

// NewArcCurve3D constructs a 3D circular arc of radius centered at center in the plane
// spanned by xAxis and yAxis, sweeping from startAngle to endAngle (in radians).
func NewArcCurve3D(center, xAxis, yAxis Vec3, radius, startAngle, endAngle float32, clockwise bool) *EllipseCurve3D {
	return NewEllipseCurve3D(center, xAxis, yAxis, radius, radius, startAngle, endAngle, clockwise)
}

func (c *EllipseCurve3D) normalizeT(t float32) float32 {
	if c.closed {
		if t < 0 || t > 1 {
			t = float32(float64(t) - math.Floor(float64(t)))
			if t >= 1 {
				t = 0
			}
		}
		return t
	}
	return Clamp(t, 0, 1)
}

func (c *EllipseCurve3D) pointAtU(u float64) Vec3 {
	a := c.startAngle + u*c.deltaAngle
	sn, cs := math.Sincos(a)
	x := c.radiusX * cs
	y := c.radiusY * sn
	return Vec3{
		X: float32(float64(c.center.X) + float64(c.uAxis.X)*x + float64(c.vAxis.X)*y),
		Y: float32(float64(c.center.Y) + float64(c.uAxis.Y)*x + float64(c.vAxis.Y)*y),
		Z: float32(float64(c.center.Z) + float64(c.uAxis.Z)*x + float64(c.vAxis.Z)*y),
	}
}

func (c *EllipseCurve3D) derivAtU(u float64) Vec3 {
	a := c.startAngle + u*c.deltaAngle
	sn, cs := math.Sincos(a)
	dx := -c.radiusX * sn * c.deltaAngle
	dy := c.radiusY * cs * c.deltaAngle
	return Vec3{
		X: float32(float64(c.uAxis.X)*dx + float64(c.vAxis.X)*dy),
		Y: float32(float64(c.uAxis.Y)*dx + float64(c.vAxis.Y)*dy),
		Z: float32(float64(c.uAxis.Z)*dx + float64(c.vAxis.Z)*dy),
	}
}

func (c *EllipseCurve3D) speed64(u float64) float64 {
	a := c.startAngle + u*c.deltaAngle
	sn, cs := math.Sincos(a)
	dx := -c.radiusX * sn * c.deltaAngle
	dy := c.radiusY * cs * c.deltaAngle
	return math.Hypot(dx, dy)
}

func (c *EllipseCurve3D) integrate(u0, u1 float64) float64 {
	mid := 0.5 * (u0 + u1)
	half := 0.5 * (u1 - u0)
	var sum float64
	for i := range 5 {
		sum += gl5Weights[i] * c.speed64(mid+half*gl5Nodes[i])
	}
	return half * sum
}

func (c *EllipseCurve3D) tangentAtU(u float64) Vec3 {
	d := c.derivAtU(u)
	if d.LenSq() > 1e-12 {
		return d.Norm()
	}
	const step = 1e-3
	if u+step <= 1 {
		if d2 := c.derivAtU(u + step); d2.LenSq() > 1e-12 {
			return d2.Norm()
		}
	}
	if u-step >= 0 {
		if d2 := c.derivAtU(u - step); d2.LenSq() > 1e-12 {
			return d2.Norm()
		}
	}
	return Vec3Zero()
}

func (c *EllipseCurve3D) buildTable() {
	table := make([]curveSample, ellipseTableSteps+1)
	var cumLen float64
	table[0] = curveSample{
		t:   0,
		s:   0,
		pos: c.pointAtU(0),
		tan: c.tangentAtU(0),
	}
	invSteps := 1.0 / float64(ellipseTableSteps)
	for i := 1; i <= ellipseTableSteps; i++ {
		u0 := float64(i-1) * invSteps
		u1 := float64(i) * invSteps
		cumLen += c.integrate(u0, u1)
		t := float32(u1)
		if i == ellipseTableSteps {
			t = 1
		}
		table[i] = curveSample{
			t:   t,
			s:   cumLen,
			pos: c.pointAtU(u1),
			tan: c.tangentAtU(u1),
		}
	}
	c.length = float32(cumLen)
	c.table = table

	if c.length <= 0 {
		return
	}
	firstTan := table[0].tan
	if firstTan.LenSq() < 1e-12 {
		for i := 1; i <= ellipseTableSteps; i++ {
			if table[i].tan.LenSq() >= 1e-12 {
				firstTan = table[i].tan
				break
			}
		}
	}
	if firstTan.LenSq() < 1e-12 {
		return
	}
	table[0].tan = firstTan
	table[0].up = orthoUp(firstTan, Vec3Up())
	for i := range ellipseTableSteps {
		if table[i+1].tan.LenSq() < 1e-12 {
			table[i+1].tan = table[i].tan
		}
		table[i+1].up = doubleReflectionStep(
			table[i].pos, table[i].tan, table[i].up,
			table[i+1].pos, table[i+1].tan,
		)
	}

	if c.closed {
		t0 := table[0].tan
		u0 := table[0].up
		r0 := t0.Cross(u0)
		uEnd := table[ellipseTableSteps].up
		uEnd = uEnd.Sub(t0.Scale(t0.Dot(uEnd)))
		if uEnd.LenSq() > 1e-12 {
			uEnd = uEnd.Norm()
			cosPhi := float64(Clamp(uEnd.Dot(u0), -1, 1))
			sinPhi := float64(uEnd.Dot(r0))
			c.twistCorrection = -float32(math.Atan2(sinPhi, cosPhi))
		}
	}
}

// Point evaluates the 3D position on the elliptical arc at parameter t in [0, 1].
func (c *EllipseCurve3D) Point(t float32) Vec3 {
	if c == nil {
		return Vec3Zero()
	}
	return c.pointAtU(float64(c.normalizeT(t)))
}

// Derivative evaluates the unnormalized first derivative dP/dt at parameter t in [0, 1].
func (c *EllipseCurve3D) Derivative(t float32) Vec3 {
	if c == nil {
		return Vec3Zero()
	}
	return c.derivAtU(float64(c.normalizeT(t)))
}

// Tangent evaluates the unit forward tangent vector at parameter t in [0, 1].
func (c *EllipseCurve3D) Tangent(t float32) Vec3 {
	if c == nil {
		return Vec3Zero()
	}
	return c.tangentAtU(float64(c.normalizeT(t)))
}

// Length returns the total arc length of the elliptical arc.
func (c *EllipseCurve3D) Length() float32 {
	if c == nil {
		return 0
	}
	return c.length
}

// DistanceToT maps an arc-length distance in [0, Length()] to parameter t in [0, 1].
func (c *EllipseCurve3D) DistanceToT(dist float32) float32 {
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

	lo, hi := 0, len(c.table)-1
	for lo+1 < hi {
		mid := int(uint(lo+hi) >> 1)
		if c.table[mid].s <= float64(dist) {
			lo = mid
		} else {
			hi = mid
		}
	}

	s0 := c.table[lo].s
	s1 := c.table[lo+1].s
	ds := s1 - s0
	invSteps := 1.0 / float64(ellipseTableSteps)
	u0 := float64(lo) * invSteps
	u1 := float64(lo+1) * invSteps
	if ds <= 1e-12 {
		return float32(u0)
	}

	targetDelta := float64(dist) - s0
	u := u0 + (u1-u0)*(targetDelta/ds)
	uLo, uHi := u0, u1
	tol := 1e-6 * ds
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
			nextU = u - err/speed
		} else {
			nextU = 0.5 * (uLo + uHi)
		}
		if nextU <= uLo || nextU >= uHi {
			nextU = 0.5 * (uLo + uHi)
		}
		if math.Abs(nextU-u) < 1e-7 {
			u = nextU
			break
		}
		u = nextU
	}
	return Clamp(float32(u), 0, 1)
}

// PointAtDistance evaluates the 3D position at arc-length distance dist.
func (c *EllipseCurve3D) PointAtDistance(dist float32) Vec3 {
	if c == nil {
		return Vec3Zero()
	}
	return c.Point(c.DistanceToT(dist))
}

// TangentAtDistance evaluates the unit forward tangent at arc-length distance dist.
func (c *EllipseCurve3D) TangentAtDistance(dist float32) Vec3 {
	if c == nil {
		return Vec3Zero()
	}
	return c.Tangent(c.DistanceToT(dist))
}

// FrameAt evaluates the Rotation-Minimizing Frame at parameter t in [0, 1],
// initialized with worldUp at t=0.
func (c *EllipseCurve3D) FrameAt(t float32, worldUp Vec3) CurveFrame {
	if c == nil {
		return CurveFrame{Tangent: Vec3Forward(), Up: Vec3Up(), Right: Vec3Right()}
	}
	t = c.normalizeT(t)
	pos := c.pointAtU(float64(t))
	tan := c.tangentAtU(float64(t))
	if tan.LenSq() < 1e-12 || c.length <= 0 {
		up := orthoUp(Vec3Forward(), worldUp)
		return CurveFrame{
			Position: pos,
			Tangent:  Vec3Forward(),
			Up:       up,
			Right:    Vec3Forward().Cross(up),
		}
	}

	scaled := t * float32(ellipseTableSteps)
	k := int(scaled)
	if k >= ellipseTableSteps {
		k = ellipseTableSteps
	}
	if k < 0 {
		k = 0
	}
	sample := c.table[k]
	var u Vec3
	if k == ellipseTableSteps || scaled == float32(k) {
		u = sample.up.Sub(tan.Scale(tan.Dot(sample.up)))
		if u.LenSq() < 1e-12 {
			u = orthoUp(tan, sample.up)
		} else {
			u = u.Norm()
		}
	} else {
		u = doubleReflectionStep(sample.pos, sample.tan, sample.up, pos, tan)
	}
	r := tan.Cross(u)

	cRot, sRot := float32(1), float32(0)
	if worldUp.LenSq() > 1e-12 {
		baseU0 := c.table[0].up
		baseR0 := c.table[0].tan.Cross(baseU0)
		wantU0 := orthoUp(c.table[0].tan, worldUp)
		cRot = wantU0.Dot(baseU0)
		sRot = wantU0.Dot(baseR0)
	}
	if c.closed && c.twistCorrection != 0 {
		sTw, cTw := math.Sincos(float64(c.twistCorrection * t))
		ct, st := float32(cTw), float32(sTw)
		cRot, sRot = cRot*ct-sRot*st, sRot*ct+cRot*st
	}
	if cRot != 1 || sRot != 0 {
		u = u.Scale(cRot).Add(r.Scale(sRot)).Norm()
		r = tan.Cross(u)
	}

	return CurveFrame{
		Position: pos,
		Tangent:  tan,
		Up:       u,
		Right:    r,
	}
}

// FrameAtDistance evaluates the Rotation-Minimizing Frame at arc-length distance dist.
func (c *EllipseCurve3D) FrameAtDistance(dist float32) CurveFrame {
	if c == nil {
		return CurveFrame{Tangent: Vec3Forward(), Up: Vec3Up(), Right: Vec3Right()}
	}
	return c.FrameAt(c.DistanceToT(dist), Vec3Up())
}

// Closed reports whether the elliptical arc completes a full closed 2π loop.
func (c *EllipseCurve3D) Closed() bool {
	if c == nil {
		return false
	}
	return c.closed
}

// curvePathSeg holds precomputed arc-length and RMF transport samples for one
// positive-length segment of a CurvePath3D.
type curvePathSeg struct {
	curve   Curve3D
	startS  float64
	length  float64
	samples []curveSample // len == steps+1, evenly spaced in local arc length
}

// CurvePath3D joins a heterogeneous sequence of Curve3D segments (lines, arcs,
// ellipses, Béziers, Hermite/Catmull-Rom splines, or nested CurvePath3D instances)
// into one arc-length-parameterized Curve3D with continuous Double Reflection
// Rotation-Minimizing Frame transport across segment junctions and closed-loop
// holonomy twist correction.
//
// Parameter t in [0, 1] maps proportionally to cumulative arc length so Point(t)
// moves at uniform speed across segments of different lengths. After construction
// or the final Add/ClosePath call, all Curve3D query methods are read-only and safe
// for concurrent use.
type CurvePath3D struct {
	curves          []Curve3D
	active          []curvePathSeg
	total           float64
	closed          bool
	fallbackPoint   Vec3
	baseTan0        Vec3
	baseUp0         Vec3
	baseRight0      Vec3
	twistCorrection float32
}

// NewCurvePath3D constructs a composite 3D curve path from curves, ignoring nil
// entries, and precomputes its unified cumulative arc-length LUT and continuous
// Rotation-Minimizing Frame table.
func NewCurvePath3D(curves []Curve3D, closed bool) *CurvePath3D {
	p := &CurvePath3D{closed: closed}
	for _, c := range curves {
		if c != nil {
			p.curves = append(p.curves, c)
		}
	}
	p.rebuild()
	return p
}

// Add appends one or more non-nil Curve3D segments to the path and rebuilds its
// arc-length LUT and RMF transport table.
func (p *CurvePath3D) Add(curves ...Curve3D) {
	if p == nil {
		return
	}
	added := false
	for _, c := range curves {
		if c != nil {
			p.curves = append(p.curves, c)
			added = true
		}
	}
	if added {
		p.rebuild()
	}
}

// ClosePath marks the path as closed, appending a closing LineCurve3D when the
// final segment's end point differs from the first segment's start point, and
// rebuilds the RMF table with closed-loop twist correction.
func (p *CurvePath3D) ClosePath() {
	if p == nil {
		return
	}
	if len(p.curves) > 0 {
		start := p.curves[0].Point(0)
		end := p.curves[len(p.curves)-1].Point(1)
		if end.Dist(start) > 1e-5 {
			p.curves = append(p.curves, NewLineCurve3D(end, start))
		}
	}
	p.closed = true
	p.rebuild()
}

// Curves returns a copy of the segment slice in path order.
func (p *CurvePath3D) Curves() []Curve3D {
	if p == nil || len(p.curves) == 0 {
		return nil
	}
	return slices.Clone(p.curves)
}

// SegmentCount returns the number of child Curve3D segments in the path.
func (p *CurvePath3D) SegmentCount() int {
	if p == nil {
		return 0
	}
	return len(p.curves)
}

func (p *CurvePath3D) rebuild() {
	p.active = nil
	p.total = 0
	p.twistCorrection = 0
	p.baseTan0 = Vec3Zero()
	p.baseUp0 = Vec3Zero()
	p.baseRight0 = Vec3Zero()
	p.fallbackPoint = Vec3Zero()

	if len(p.curves) == 0 {
		return
	}
	p.fallbackPoint = p.curves[0].Point(0)

	// Collect positive-length segments and compute cumulative arc length in float64.
	active := make([]curvePathSeg, 0, len(p.curves))
	var acc float64
	for _, seg := range p.curves {
		l := float64(seg.Length())
		if !(l > 0) || math.IsNaN(l) || math.IsInf(l, 0) {
			continue
		}
		active = append(active, curvePathSeg{
			curve:  seg,
			startS: acc,
			length: l,
		})
		acc += l
	}
	p.total = acc
	if len(active) == 0 || acc <= 0 {
		return
	}

	// Sample each active segment along its local arc length so short tight arcs
	// receive full RMF resolution regardless of long adjacent straight segments.
	for i := range active {
		seg := active[i].curve
		segLen := active[i].length
		steps := 32
		if len(active) == 1 {
			steps = 64
		}
		if _, isLine := seg.(*LineCurve3D); isLine {
			steps = 2
		}
		samples := make([]curveSample, steps+1)
		for k := 0; k <= steps; k++ {
			localD := segLen * float64(k) / float64(steps)
			var pos, tan Vec3
			switch k {
			case 0:
				pos = seg.Point(0)
				tan = seg.Tangent(0)
			case steps:
				pos = seg.Point(1)
				tan = seg.Tangent(1)
			default:
				pos = seg.PointAtDistance(float32(localD))
				tan = seg.TangentAtDistance(float32(localD))
			}
			sGlobal := active[i].startS + localD
			samples[k] = curveSample{
				t:   float32(sGlobal / acc),
				s:   sGlobal,
				pos: pos,
				tan: tan,
			}
		}
		active[i].samples = samples
	}

	// Find first non-zero tangent across all samples.
	var firstTan Vec3
	for i := range active {
		for k := range active[i].samples {
			if active[i].samples[k].tan.LenSq() >= 1e-12 {
				firstTan = active[i].samples[k].tan.Norm()
				break
			}
		}
		if firstTan.LenSq() >= 1e-12 {
			break
		}
	}
	if firstTan.LenSq() < 1e-12 {
		p.active = active
		return
	}

	// Continuous Double Reflection parallel transport across all segments and junctions.
	active[0].samples[0].tan = firstTan
	active[0].samples[0].up = orthoUp(firstTan, Vec3Up())
	p.baseTan0 = firstTan
	p.baseUp0 = active[0].samples[0].up
	p.baseRight0 = firstTan.Cross(p.baseUp0)

	prev := active[0].samples[0]
	for i := range active {
		samples := active[i].samples
		startK := 0
		if i == 0 {
			startK = 1
		}
		for k := startK; k < len(samples); k++ {
			if samples[k].tan.LenSq() < 1e-12 {
				samples[k].tan = prev.tan
			} else {
				samples[k].tan = samples[k].tan.Norm()
			}
			if i > 0 && k == 0 {
				samples[k].up = junctionTransport(prev.tan, samples[k].tan, prev.up)
			} else {
				samples[k].up = doubleReflectionStep(
					prev.pos, prev.tan, prev.up,
					samples[k].pos, samples[k].tan,
				)
			}
			prev = samples[k]
		}
	}

	// Closed-loop holonomy twist correction so FrameAt(1) matches FrameAt(0)
	// (transporting across the closing junction by tangent rotation so tiny
	// float32 endpoint gaps cannot trigger a 180-degree double-reflection flip).
	if p.closed {
		first := active[0].samples[0]
		uEnd := junctionTransport(prev.tan, first.tan, prev.up)
		uEnd = uEnd.Sub(p.baseTan0.Scale(p.baseTan0.Dot(uEnd)))
		if uEnd.LenSq() > 1e-12 {
			uEnd = uEnd.Norm()
			cosPhi := float64(Clamp(uEnd.Dot(p.baseUp0), -1, 1))
			sinPhi := float64(uEnd.Dot(p.baseRight0))
			p.twistCorrection = -float32(math.Atan2(sinPhi, cosPhi))
		}
	}

	p.active = active
}

// junctionTransport parallel-transports u0 from tangent t0 to t1 by shortest-arc
// rotation followed by Gram-Schmidt orthogonalization against t1. Using pure
// tangent rotation at segment junctions and closing seams avoids the 180-degree
// reflection flip that Double Reflection produces on tiny perpendicular float32
// endpoint gaps.
func junctionTransport(t0, t1, u0 Vec3) Vec3 {
	u1 := shortestArcTransport(t0, t1, u0)
	u1 = u1.Sub(t1.Scale(t1.Dot(u1)))
	if u1.LenSq() < 1e-12 {
		return orthoUp(t1, u0)
	}
	return u1.Norm()
}

func (p *CurvePath3D) normalizeT(t float32) float32 {
	if p.closed {
		if t < 0 || t > 1 {
			t = float32(float64(t) - math.Floor(float64(t)))
			if t >= 1 {
				t = 0
			}
		}
		return t
	}
	return Clamp(t, 0, 1)
}

func (p *CurvePath3D) normalizeDist64(dist float32) float64 {
	if p.total <= 0 {
		return 0
	}
	d := float64(dist)
	if p.closed {
		if dist == float32(p.total) {
			return p.total
		}
		if d < 0 || d > p.total {
			d = math.Mod(d, p.total)
			if d < 0 {
				d += p.total
			}
		}
		if d <= 0 {
			return 0
		}
		if d >= p.total {
			return p.total
		}
		return d
	}
	if d <= 0 {
		return 0
	}
	if d >= p.total {
		return p.total
	}
	return d
}

// locateDist64 binary-searches active segments for global arc-length d in [0, total].
func (p *CurvePath3D) locateDist64(d float64) (int, float64) {
	n := len(p.active)
	if n == 1 {
		return 0, clamp64(d, 0, p.active[0].length)
	}
	if d <= 0 {
		return 0, 0
	}
	if d >= p.total {
		return n - 1, p.active[n-1].length
	}
	lo, hi := 0, n-1
	for lo < hi {
		mid := int(uint(lo+hi+1) >> 1)
		if p.active[mid].startS <= d {
			lo = mid
		} else {
			hi = mid - 1
		}
	}
	localD := d - p.active[lo].startS
	if localD < 0 {
		localD = 0
	} else if localD > p.active[lo].length {
		localD = p.active[lo].length
	}
	return lo, localD
}

// Closed reports whether the path forms a closed loop.
func (p *CurvePath3D) Closed() bool {
	if p == nil {
		return false
	}
	return p.closed
}

// Length returns the total cumulative arc length across all segments.
func (p *CurvePath3D) Length() float32 {
	if p == nil {
		return 0
	}
	return float32(p.total)
}

// DistanceToT maps an arc-length distance to parameter t in [0, 1].
func (p *CurvePath3D) DistanceToT(dist float32) float32 {
	if p == nil || p.total <= 0 {
		return 0
	}
	return Clamp(float32(p.normalizeDist64(dist)/p.total), 0, 1)
}

func pointOnSeg(seg curvePathSeg, localD float64) Vec3 {
	if localD <= 0 {
		return seg.curve.Point(0)
	}
	if localD >= seg.length {
		return seg.curve.Point(1)
	}
	return seg.curve.PointAtDistance(float32(localD))
}

func tangentOnSeg(seg curvePathSeg, localD float64) Vec3 {
	var tan Vec3
	switch {
	case localD <= 0:
		tan = seg.curve.Tangent(0)
	case localD >= seg.length:
		tan = seg.curve.Tangent(1)
	default:
		tan = seg.curve.TangentAtDistance(float32(localD))
	}
	if tan.LenSq() >= 1e-12 {
		return tan.Norm()
	}
	steps := len(seg.samples) - 1
	k := int((localD / seg.length) * float64(steps))
	if k < 0 {
		k = 0
	} else if k > steps {
		k = steps
	}
	return seg.samples[k].tan
}

func (p *CurvePath3D) pointAtDist64(d float64) Vec3 {
	if len(p.active) == 0 {
		return p.fallbackPoint
	}
	idx, localD := p.locateDist64(d)
	return pointOnSeg(p.active[idx], localD)
}

func (p *CurvePath3D) tangentAtDist64(d float64) Vec3 {
	if len(p.active) == 0 {
		return Vec3Zero()
	}
	idx, localD := p.locateDist64(d)
	return tangentOnSeg(p.active[idx], localD)
}

// Point evaluates the 3D position at arc-length fraction t in [0, 1].
func (p *CurvePath3D) Point(t float32) Vec3 {
	if p == nil {
		return Vec3Zero()
	}
	if len(p.active) == 0 {
		return p.fallbackPoint
	}
	return p.pointAtDist64(float64(p.normalizeT(t)) * p.total)
}

// Tangent evaluates the unit forward tangent at arc-length fraction t in [0, 1].
func (p *CurvePath3D) Tangent(t float32) Vec3 {
	if p == nil {
		return Vec3Zero()
	}
	if len(p.active) == 0 {
		return Vec3Zero()
	}
	return p.tangentAtDist64(float64(p.normalizeT(t)) * p.total)
}

// PointAtDistance evaluates the 3D position at arc-length distance dist.
func (p *CurvePath3D) PointAtDistance(dist float32) Vec3 {
	if p == nil {
		return Vec3Zero()
	}
	if len(p.active) == 0 {
		return p.fallbackPoint
	}
	return p.pointAtDist64(p.normalizeDist64(dist))
}

// TangentAtDistance evaluates the unit forward tangent at arc-length distance dist.
func (p *CurvePath3D) TangentAtDistance(dist float32) Vec3 {
	if p == nil {
		return Vec3Zero()
	}
	if len(p.active) == 0 {
		return Vec3Zero()
	}
	return p.tangentAtDist64(p.normalizeDist64(dist))
}

func (p *CurvePath3D) frameAtDist64(d float64, worldUp Vec3) CurveFrame {
	if len(p.active) == 0 || p.total <= 0 || p.baseTan0.LenSq() < 1e-12 {
		up := orthoUp(Vec3Forward(), worldUp)
		return CurveFrame{
			Position: p.fallbackPoint,
			Tangent:  Vec3Forward(),
			Up:       up,
			Right:    Vec3Forward().Cross(up),
		}
	}

	idx, localD := p.locateDist64(d)
	seg := p.active[idx]
	pos := pointOnSeg(seg, localD)
	tan := tangentOnSeg(seg, localD)
	if tan.LenSq() < 1e-12 {
		up := orthoUp(Vec3Forward(), worldUp)
		return CurveFrame{
			Position: pos,
			Tangent:  Vec3Forward(),
			Up:       up,
			Right:    Vec3Forward().Cross(up),
		}
	}

	steps := len(seg.samples) - 1
	scaled := (localD / seg.length) * float64(steps)
	k := int(scaled)
	if k >= steps {
		k = steps
	}
	if k < 0 {
		k = 0
	}
	sample := seg.samples[k]
	var u Vec3
	if k == steps || scaled == float64(k) {
		u = sample.up.Sub(tan.Scale(tan.Dot(sample.up)))
		if u.LenSq() < 1e-12 {
			u = orthoUp(tan, sample.up)
		} else {
			u = u.Norm()
		}
	} else {
		u = doubleReflectionStep(sample.pos, sample.tan, sample.up, pos, tan)
	}
	r := tan.Cross(u)

	cRot, sRot := float32(1), float32(0)
	if worldUp.LenSq() > 1e-12 {
		wantU0 := orthoUp(p.baseTan0, worldUp)
		cRot = wantU0.Dot(p.baseUp0)
		sRot = wantU0.Dot(p.baseRight0)
	}
	if p.closed && p.twistCorrection != 0 {
		frac := d / p.total
		sTw, cTw := math.Sincos(float64(p.twistCorrection) * frac)
		ct, st := float32(cTw), float32(sTw)
		cRot, sRot = cRot*ct-sRot*st, sRot*ct+cRot*st
	}
	if cRot != 1 || sRot != 0 {
		u = u.Scale(cRot).Add(r.Scale(sRot)).Norm()
		r = tan.Cross(u)
	}

	return CurveFrame{
		Position: pos,
		Tangent:  tan,
		Up:       u,
		Right:    r,
	}
}

// FrameAt evaluates the continuous Rotation-Minimizing Frame at parameter t in [0, 1],
// initialized at t=0 with worldUp (or Vec3Up if worldUp is zero).
func (p *CurvePath3D) FrameAt(t float32, worldUp Vec3) CurveFrame {
	if p == nil {
		return CurveFrame{Tangent: Vec3Forward(), Up: Vec3Up(), Right: Vec3Right()}
	}
	if len(p.active) == 0 || p.total <= 0 {
		up := orthoUp(Vec3Forward(), worldUp)
		return CurveFrame{
			Position: p.fallbackPoint,
			Tangent:  Vec3Forward(),
			Up:       up,
			Right:    Vec3Forward().Cross(up),
		}
	}
	return p.frameAtDist64(float64(p.normalizeT(t))*p.total, worldUp)
}

// FrameAtDistance evaluates the continuous Rotation-Minimizing Frame at arc-length
// distance dist using default world up (Vec3Up).
func (p *CurvePath3D) FrameAtDistance(dist float32) CurveFrame {
	if p == nil {
		return CurveFrame{Tangent: Vec3Forward(), Up: Vec3Up(), Right: Vec3Right()}
	}
	return p.frameAtDist64(p.normalizeDist64(dist), Vec3Up())
}

package math2d

import (
	"math"
	"slices"
)

type path2DSeg struct {
	curve  Curve2D
	startS float64
	length float64
}

// Path2D is a fluent 2D curve-path builder and composite Curve2D joining lines,
// quadratic and cubic Béziers, elliptical/circular arcs, and splines into one
// arc-length-parameterized curve.
//
// After construction calls finish, all Curve2D query and sampling methods are
// read-only and safe for concurrent use.
type Path2D struct {
	curves     []Curve2D
	active     []path2DSeg
	total      float64
	current    Vec2
	hasCurrent bool
	closed     bool
}

// NewPath2D returns an empty Path2D starting at the origin.
func NewPath2D() *Path2D {
	return &Path2D{}
}

// NewPath2DFromPoints constructs a Path2D moving to points[0] and connecting each
// subsequent point with a LineCurve2D.
func NewPath2DFromPoints(points []Vec2) *Path2D {
	p := &Path2D{}
	if len(points) == 0 {
		return p
	}
	if n := len(points) - 1; n > 0 {
		p.curves = make([]Curve2D, 0, n)
		p.active = make([]path2DSeg, 0, n)
	}
	p.MoveTo(points[0].X, points[0].Y)
	for _, pt := range points[1:] {
		p.LineTo(pt.X, pt.Y)
	}
	return p
}

// appendCurve appends seg to p.curves and updates the cumulative arc-length table
// in O(1) amortized time.
func (p *Path2D) appendCurve(seg Curve2D) {
	p.curves = append(p.curves, seg)
	l := float64(seg.Length())
	if l > 0 && !math.IsNaN(l) && !math.IsInf(l, 0) {
		p.active = append(p.active, path2DSeg{
			curve:  seg,
			startS: p.total,
			length: l,
		})
		p.total += l
	}
}

// MoveTo moves the current drawing point to (x, y) without adding a curve segment.
func (p *Path2D) MoveTo(x, y float32) *Path2D {
	if p == nil {
		return nil
	}
	p.current = Vec2{X: x, Y: y}
	p.hasCurrent = true
	return p
}

// LineTo appends a straight line segment from the current point to (x, y).
func (p *Path2D) LineTo(x, y float32) *Path2D {
	if p == nil {
		return nil
	}
	end := Vec2{X: x, Y: y}
	p.appendCurve(NewLineCurve2D(p.current, end))
	p.current = end
	p.hasCurrent = true
	return p
}

// QuadraticCurveTo appends a quadratic Bézier segment from the current point through
// control point (cpX, cpY) to (x, y).
func (p *Path2D) QuadraticCurveTo(cpX, cpY, x, y float32) *Path2D {
	if p == nil {
		return nil
	}
	end := Vec2{X: x, Y: y}
	p.appendCurve(NewQuadraticBezier2D(p.current, Vec2{X: cpX, Y: cpY}, end))
	p.current = end
	p.hasCurrent = true
	return p
}

// BezierCurveTo appends a cubic Bézier segment from the current point to (x, y)
// with control handles (cp1X, cp1Y) and (cp2X, cp2Y).
func (p *Path2D) BezierCurveTo(cp1X, cp1Y, cp2X, cp2Y, x, y float32) *Path2D {
	if p == nil {
		return nil
	}
	end := Vec2{X: x, Y: y}
	p.appendCurve(NewCubicBezier2D(p.current, Vec2{X: cp1X, Y: cp1Y}, Vec2{X: cp2X, Y: cp2Y}, end))
	p.current = end
	p.hasCurrent = true
	return p
}

// SplineThru appends a centripetal Catmull-Rom spline starting at the current point
// and interpolating through points.
func (p *Path2D) SplineThru(points []Vec2) *Path2D {
	if p == nil || len(points) == 0 {
		return p
	}
	all := make([]Vec2, 0, len(points)+1)
	all = append(all, p.current)
	all = append(all, points...)
	p.appendCurve(NewSplineCurve2D(all, false))
	p.current = points[len(points)-1]
	p.hasCurrent = true
	return p
}

// Arc appends a circular arc with absolute center (cx, cy), radius, and sweep from
// startAngle to endAngle (radians). If the path already has a current point that
// differs from the arc's start point, a connecting line segment is inserted first.
func (p *Path2D) Arc(cx, cy, radius, startAngle, endAngle float32, clockwise bool) *Path2D {
	return p.Ellipse(cx, cy, radius, radius, startAngle, endAngle, clockwise, 0)
}

// Ellipse appends an elliptical arc with absolute center (cx, cy), semi-axes
// (radiusX, radiusY), sweep from startAngle to endAngle (radians), and axis rotation.
// If the path already has a current point that differs from the ellipse's start point,
// a connecting line segment is inserted first.
func (p *Path2D) Ellipse(cx, cy, radiusX, radiusY, startAngle, endAngle float32, clockwise bool, rotation float32) *Path2D {
	if p == nil {
		return nil
	}
	arc := NewEllipseCurve2D(Vec2{X: cx, Y: cy}, radiusX, radiusY, startAngle, endAngle, clockwise, rotation)
	start := arc.Point(0)
	if p.hasCurrent && p.current.Dist(start) > 1e-5 {
		p.appendCurve(NewLineCurve2D(p.current, start))
	}
	p.appendCurve(arc)
	p.current = arc.Point(1)
	p.hasCurrent = true
	return p
}

// Add appends one or more non-nil Curve2D segments to the path and updates the
// current point to the final segment's end point.
func (p *Path2D) Add(curves ...Curve2D) *Path2D {
	if p == nil {
		return nil
	}
	for _, c := range curves {
		if c != nil {
			p.appendCurve(c)
			p.current = c.Point(1)
			p.hasCurrent = true
		}
	}
	return p
}

// ClosePath closes the path back to the first curve's start point, inserting a
// closing line segment when the current point differs from the start point.
func (p *Path2D) ClosePath() *Path2D {
	if p == nil {
		return nil
	}
	if len(p.curves) > 0 {
		start := p.curves[0].Point(0)
		if p.current.Dist(start) > 1e-5 {
			p.appendCurve(NewLineCurve2D(p.current, start))
			p.current = start
		}
	}
	p.closed = true
	return p
}

// Curves returns a copy of the segment slice in path order.
func (p *Path2D) Curves() []Curve2D {
	if p == nil || len(p.curves) == 0 {
		return nil
	}
	return slices.Clone(p.curves)
}

// CurrentPoint returns the path's current drawing position.
func (p *Path2D) CurrentPoint() Vec2 {
	if p == nil {
		return Vec2{}
	}
	return p.current
}

// Closed reports whether the path forms a closed loop (via ClosePath or a single
// closed curve such as a full EllipseCurve2D).
func (p *Path2D) Closed() bool {
	if p == nil {
		return false
	}
	if p.closed {
		return true
	}
	return len(p.curves) == 1 && p.curves[0].Closed()
}

// Length returns the total cumulative arc length across all segments.
func (p *Path2D) Length() float32 {
	if p == nil {
		return 0
	}
	return float32(p.total)
}

func (p *Path2D) normalizeT(t float32) float32 {
	if p.Closed() {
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

func (p *Path2D) normalizeDist64(dist float32) float64 {
	if p.total <= 0 {
		return 0
	}
	d := float64(dist)
	if p.Closed() {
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

func (p *Path2D) locateDist64(d float64) (int, float64) {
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
	return lo, clamp64(d-p.active[lo].startS, 0, p.active[lo].length)
}

func (p *Path2D) fallbackPoint() Vec2 {
	if len(p.curves) > 0 {
		return p.curves[0].Point(0)
	}
	return p.current
}

// DistanceToT maps an arc-length distance to parameter t in [0, 1].
func (p *Path2D) DistanceToT(dist float32) float32 {
	if p == nil || p.total <= 0 {
		return 0
	}
	return clamp32(float32(p.normalizeDist64(dist)/p.total), 0, 1)
}

// Point evaluates the 2D position at arc-length fraction t in [0, 1].
func (p *Path2D) Point(t float32) Vec2 {
	if p == nil {
		return Vec2{}
	}
	if len(p.active) == 0 {
		return p.fallbackPoint()
	}
	return p.pointAtDist64(float64(float64(p.normalizeT(t)) * p.total))
}

// Tangent evaluates the unit forward tangent at arc-length fraction t in [0, 1].
func (p *Path2D) Tangent(t float32) Vec2 {
	if p == nil || len(p.active) == 0 {
		return Vec2{}
	}
	return p.tangentAtDist64(float64(float64(p.normalizeT(t)) * p.total))
}

// PointAtDistance evaluates the 2D position at arc-length distance dist.
func (p *Path2D) PointAtDistance(dist float32) Vec2 {
	if p == nil {
		return Vec2{}
	}
	if len(p.active) == 0 {
		return p.fallbackPoint()
	}
	return p.pointAtDist64(p.normalizeDist64(dist))
}

// TangentAtDistance evaluates the unit forward tangent at arc-length distance dist.
func (p *Path2D) TangentAtDistance(dist float32) Vec2 {
	if p == nil || len(p.active) == 0 {
		return Vec2{}
	}
	return p.tangentAtDist64(p.normalizeDist64(dist))
}

func (p *Path2D) pointAtDist64(d float64) Vec2 {
	idx, localD := p.locateDist64(d)
	seg := p.active[idx]
	if localD <= 0 {
		return seg.curve.Point(0)
	}
	if localD >= seg.length {
		return seg.curve.Point(1)
	}
	return seg.curve.PointAtDistance(float32(localD))
}

func (p *Path2D) tangentAtDist64(d float64) Vec2 {
	idx, localD := p.locateDist64(d)
	seg := p.active[idx]
	if localD <= 0 {
		return seg.curve.Tangent(0)
	}
	if localD >= seg.length {
		return seg.curve.Tangent(1)
	}
	return seg.curve.TangentAtDistance(float32(localD))
}

// Points samples each segment according to its geometry: LineCurve2D emits only its
// endpoints, while curved segments use divisions subdivisions (default 12 when <= 0),
// deduplicating shared junction vertices. When Closed() is true, a trailing vertex
// duplicating the first vertex is omitted so the result is a clean polygon ring.
func (p *Path2D) Points(divisions int) []Vec2 {
	if p == nil || len(p.curves) == 0 {
		return nil
	}
	return p.samplePoints(divisions, p.Closed())
}

func (p *Path2D) samplePoints(divisions int, dropClosingDup bool) []Vec2 {
	div := normalizeDivisions(divisions)
	pts := make([]Vec2, 0, len(p.curves)*div+1)
	for _, seg := range p.curves {
		var segPts []Vec2
		switch s := seg.(type) {
		case *LineCurve2D:
			segPts = []Vec2{s.Start, s.End}
		case *EllipseCurve2D:
			segPts = sampleCurveParam(s, div, false)
		case *SplineCurve2D:
			segDiv := div
			if n := s.SegmentCount(); n > 1 {
				segDiv = div * n
			}
			segPts = sampleCurveParam(s, segDiv, false)
		default:
			segPts = sampleCurveParam(seg, div, false)
		}
		for _, pt := range segPts {
			if len(pts) > 0 && pts[len(pts)-1].DistSq(pt) <= 1e-10 {
				continue
			}
			pts = append(pts, pt)
		}
	}
	if dropClosingDup {
		for len(pts) >= 2 && pts[0].DistSq(pts[len(pts)-1]) <= 1e-10 {
			pts = pts[:len(pts)-1]
		}
	}
	return pts
}

// SpacedPoints samples points at uniform arc-length intervals along the path.
// When Closed() is true, it returns divisions points around the loop; when open,
// it returns divisions+1 points including both endpoints.
func (p *Path2D) SpacedPoints(divisions int) []Vec2 {
	if p == nil || len(p.curves) == 0 {
		return nil
	}
	return sampleCurveSpaced(p, normalizeDivisions(divisions), p.Closed())
}

// Shape2D is a closed 2D contour built from curve segments with optional inner Holes.
// Its fluent builder methods mirror Path2D and return *Shape2D for chaining.
type Shape2D struct {
	path Path2D
	// Holes holds optional inner cutout contours lying inside the outer contour.
	Holes []*Path2D
}

// NewShape2D returns an empty Shape2D starting at the origin.
func NewShape2D() *Shape2D {
	return &Shape2D{}
}

// NewShape2DFromPoints constructs a closed Shape2D from a polygon vertex slice.
func NewShape2DFromPoints(points []Vec2) *Shape2D {
	s := &Shape2D{}
	if len(points) == 0 {
		return s
	}
	s.path.curves = make([]Curve2D, 0, len(points))
	s.path.active = make([]path2DSeg, 0, len(points))
	s.MoveTo(points[0].X, points[0].Y)
	for _, pt := range points[1:] {
		s.LineTo(pt.X, pt.Y)
	}
	return s.ClosePath()
}

// MoveTo moves the outer contour's current drawing point to (x, y).
func (s *Shape2D) MoveTo(x, y float32) *Shape2D {
	if s == nil {
		return nil
	}
	s.path.MoveTo(x, y)
	return s
}

// LineTo appends a line segment to the outer contour from the current point to (x, y).
func (s *Shape2D) LineTo(x, y float32) *Shape2D {
	if s == nil {
		return nil
	}
	s.path.LineTo(x, y)
	return s
}

// QuadraticCurveTo appends a quadratic Bézier segment to the outer contour.
func (s *Shape2D) QuadraticCurveTo(cpX, cpY, x, y float32) *Shape2D {
	if s == nil {
		return nil
	}
	s.path.QuadraticCurveTo(cpX, cpY, x, y)
	return s
}

// BezierCurveTo appends a cubic Bézier segment to the outer contour.
func (s *Shape2D) BezierCurveTo(cp1X, cp1Y, cp2X, cp2Y, x, y float32) *Shape2D {
	if s == nil {
		return nil
	}
	s.path.BezierCurveTo(cp1X, cp1Y, cp2X, cp2Y, x, y)
	return s
}

// SplineThru appends a centripetal Catmull-Rom spline through points to the outer contour.
func (s *Shape2D) SplineThru(points []Vec2) *Shape2D {
	if s == nil {
		return nil
	}
	s.path.SplineThru(points)
	return s
}

// Arc appends a circular arc with absolute center (cx, cy) to the outer contour.
func (s *Shape2D) Arc(cx, cy, radius, startAngle, endAngle float32, clockwise bool) *Shape2D {
	if s == nil {
		return nil
	}
	s.path.Arc(cx, cy, radius, startAngle, endAngle, clockwise)
	return s
}

// Ellipse appends an elliptical arc with absolute center (cx, cy) to the outer contour.
func (s *Shape2D) Ellipse(cx, cy, radiusX, radiusY, startAngle, endAngle float32, clockwise bool, rotation float32) *Shape2D {
	if s == nil {
		return nil
	}
	s.path.Ellipse(cx, cy, radiusX, radiusY, startAngle, endAngle, clockwise, rotation)
	return s
}

// ClosePath closes the outer contour back to its start point.
func (s *Shape2D) ClosePath() *Shape2D {
	if s == nil {
		return nil
	}
	s.path.ClosePath()
	return s
}

// AddHole appends one or more non-nil hole paths to s.Holes and returns s for chaining.
func (s *Shape2D) AddHole(holes ...*Path2D) *Shape2D {
	if s == nil {
		return nil
	}
	for _, h := range holes {
		if h != nil {
			s.Holes = append(s.Holes, h)
		}
	}
	return s
}

// Path returns the underlying outer contour Path2D.
func (s *Shape2D) Path() *Path2D {
	if s == nil {
		return nil
	}
	return &s.path
}

// Point evaluates the outer contour at parameter t in [0, 1].
func (s *Shape2D) Point(t float32) Vec2 {
	if s == nil {
		return Vec2{}
	}
	return s.path.Point(t)
}

// Tangent evaluates the unit tangent of the outer contour at parameter t in [0, 1].
func (s *Shape2D) Tangent(t float32) Vec2 {
	if s == nil {
		return Vec2{}
	}
	return s.path.Tangent(t)
}

// Length returns the total arc length of the outer contour.
func (s *Shape2D) Length() float32 {
	if s == nil {
		return 0
	}
	return s.path.Length()
}

// DistanceToT maps an arc-length distance along the outer contour to parameter t in [0, 1].
func (s *Shape2D) DistanceToT(dist float32) float32 {
	if s == nil {
		return 0
	}
	return s.path.DistanceToT(dist)
}

// PointAtDistance evaluates the outer contour at arc-length distance dist.
func (s *Shape2D) PointAtDistance(dist float32) Vec2 {
	if s == nil {
		return Vec2{}
	}
	return s.path.PointAtDistance(dist)
}

// TangentAtDistance evaluates the outer contour's unit tangent at arc-length distance dist.
func (s *Shape2D) TangentAtDistance(dist float32) Vec2 {
	if s == nil {
		return Vec2{}
	}
	return s.path.TangentAtDistance(dist)
}

// Closed reports whether the outer contour is closed.
func (s *Shape2D) Closed() bool {
	if s == nil {
		return false
	}
	return s.path.Closed()
}

// Points samples the outer contour at divisions subdivisions per curved segment,
// omitting any trailing duplicate closing vertex so the result is a clean polygon ring.
func (s *Shape2D) Points(divisions int) []Vec2 {
	if s == nil || len(s.path.curves) == 0 {
		return nil
	}
	return s.path.samplePoints(divisions, true)
}

// SpacedPoints samples points uniformly by arc length along the outer contour.
// When the outer contour is closed (or its endpoints coincide), it returns divisions
// points omitting the duplicate closing vertex; otherwise it returns divisions+1 points.
func (s *Shape2D) SpacedPoints(divisions int) []Vec2 {
	if s == nil || len(s.path.curves) == 0 {
		return nil
	}
	omitClose := s.Closed() || s.path.Point(0).DistSq(s.path.Point(1)) <= 1e-10
	return sampleCurveSpaced(&s.path, normalizeDivisions(divisions), omitClose)
}

// HolePoints samples each non-nil hole contour in Holes at divisions subdivisions
// per curved segment, omitting duplicate closing vertices.
func (s *Shape2D) HolePoints(divisions int) [][]Vec2 {
	if s == nil || len(s.Holes) == 0 {
		return nil
	}
	out := make([][]Vec2, 0, len(s.Holes))
	for _, h := range s.Holes {
		if h == nil || len(h.curves) == 0 {
			continue
		}
		out = append(out, h.samplePoints(divisions, true))
	}
	return out
}

// SpacedHolePoints samples each non-nil hole contour at uniformly arc-length-spaced
// points (omitting the duplicate closing vertex when the hole is closed or its
// endpoints coincide).
func (s *Shape2D) SpacedHolePoints(divisions int) [][]Vec2 {
	if s == nil || len(s.Holes) == 0 {
		return nil
	}
	div := normalizeDivisions(divisions)
	out := make([][]Vec2, 0, len(s.Holes))
	for _, h := range s.Holes {
		if h == nil || len(h.curves) == 0 {
			continue
		}
		omitClose := h.Closed() || h.Point(0).DistSq(h.Point(1)) <= 1e-10
		out = append(out, sampleCurveSpaced(h, div, omitClose))
	}
	return out
}

// ExtractPoints samples both the outer contour and all hole contours at divisions
// subdivisions per curved segment, ready for TriangulatePolygon or 3D extrusion.
func (s *Shape2D) ExtractPoints(divisions int) (outer []Vec2, holes [][]Vec2) {
	if s == nil {
		return nil, nil
	}
	return s.Points(divisions), s.HolePoints(divisions)
}

// Triangulate samples the shape's outer contour and holes at divisions subdivisions
// per curved segment and triangulates the resulting polygon via TriangulatePolygon.
func (s *Shape2D) Triangulate(divisions int) (vertices []Vec2, triangles [][3]int, err error) {
	outer, holes := s.ExtractPoints(divisions)
	return TriangulatePolygon(outer, holes)
}

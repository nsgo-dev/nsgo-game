package camera

import (
	"cmp"
	"errors"
	"math"
	"slices"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/tilemap"
	"github.com/nsgo-dev/nsgo/core"
)

// ErrDegenerateConfiner2D is returned by NewPolygonConfiner2D when the points do not span a 2D area.
var ErrDegenerateConfiner2D = errors.New("camera: points do not span a convex 2D area")

// Confiner2D keeps the whole view of a 2D virtual camera inside a world rectangle, a convex polygon, or both, with optional exponential smoothing. A VirtualCamera applies it to its own pose before the Director blends, so a blend between two confined cameras moves smoothly from one confined view to the other.
//
// Bounds clamps the view the way tilemap.Camera.Clamp does, centering it on an axis where it is larger than the rectangle. Polygon keeps every corner of the turned view inside the polygon; where the view is too large to fit anywhere in it, the view is shrunk about its center until it fits and that smaller view is kept inside, which centers the camera on the polygon's widest part. When both are set, Bounds applies first and Polygon second.
type Confiner2D struct {
	// Bounds optionally keeps the view inside this world rectangle.
	Bounds *core.Bounds
	// Polygon optionally keeps the view inside the convex polygon with these world vertices, in either winding order. NewPolygonConfiner2D builds it from any point set; fewer than three vertices or no area leave the view unconfined by it.
	Polygon []core.Point
	// Smoothing is the exponential damping rate (1/s) applied when clamping or entering the confined area; <= 0 clamps immediately.
	Smoothing float32

	hasPrev      bool
	prevX, prevY float32
	// Scratch buffers so clamping to a polygon does not allocate once warmed up.
	planes []halfPlane2D
	clipA  []vec2D
	clipB  []vec2D
}

type vec2D struct{ x, y float64 }

// halfPlane2D is one edge of a convex polygon: a point p is inside when n·p <= d, with n the edge's outward unit normal.
type halfPlane2D struct {
	n vec2D
	d float64
}

func (a vec2D) sub(b vec2D) vec2D     { return vec2D{a.x - b.x, a.y - b.y} }
func (a vec2D) dot(b vec2D) float64   { return a.x*b.x + a.y*b.y }
func (a vec2D) cross(b vec2D) float64 { return a.x*b.y - a.y*b.x }

// NewPolygonConfiner2D returns a Confiner2D keeping the view inside the convex hull of points.
// It returns ErrDegenerateConfiner2D when fewer than three points are finite or they are collinear.
func NewPolygonConfiner2D(points []core.Point) (*Confiner2D, error) {
	hull, err := convexHull2D(points)
	if err != nil {
		return nil, err
	}
	return &Confiner2D{Polygon: hull}, nil
}

// convexHull2D returns the counter-clockwise (in a y-up frame) convex hull of points by Andrew's monotone chain, without collinear vertices.
func convexHull2D(points []core.Point) ([]core.Point, error) {
	pts := make([]vec2D, 0, len(points))
	for _, p := range points {
		x, y := float64(p.X), float64(p.Y)
		if !isFinite64(x) || !isFinite64(y) {
			continue
		}
		pts = append(pts, vec2D{x, y})
	}
	slices.SortFunc(pts, func(a, b vec2D) int {
		if c := cmp.Compare(a.x, b.x); c != 0 {
			return c
		}
		return cmp.Compare(a.y, b.y)
	})
	pts = slices.Compact(pts)
	if len(pts) < 3 {
		return nil, ErrDegenerateConfiner2D
	}
	hull := make([]vec2D, 0, 2*len(pts))
	for pass := range 2 {
		start := len(hull)
		for i := range pts {
			p := pts[i]
			if pass == 1 {
				p = pts[len(pts)-1-i]
			}
			for len(hull) >= start+2 && hull[len(hull)-1].sub(hull[len(hull)-2]).cross(p.sub(hull[len(hull)-2])) <= 0 {
				hull = hull[:len(hull)-1]
			}
			hull = append(hull, p)
		}
		// The last point of each chain is the first point of the other.
		hull = hull[:len(hull)-1]
	}
	if len(hull) < 3 {
		return nil, ErrDegenerateConfiner2D
	}
	var area2 float64
	for i, a := range hull {
		area2 += a.cross(hull[(i+1)%len(hull)])
	}
	minX, maxX, minY, maxY := hull[0].x, hull[0].x, hull[0].y, hull[0].y
	for _, p := range hull[1:] {
		minX, maxX = min(minX, p.x), max(maxX, p.x)
		minY, maxY = min(minY, p.y), max(maxY, p.y)
	}
	if extent := max(maxX-minX, maxY-minY); area2 <= 1e-9*extent*extent {
		return nil, ErrDegenerateConfiner2D
	}
	out := make([]core.Point, len(hull))
	for i, p := range hull {
		out[i] = core.Point{X: core.Points(p.x), Y: core.Points(p.y)}
	}
	return out, nil
}

// Reset clears the confiner's smoothed position history so the next Step initializes cleanly.
func (c *Confiner2D) Reset() {
	if c != nil {
		c.hasPrev = false
		c.prevX, c.prevY = 0, 0
	}
}

// Clamp returns pose with X and Y moved to the closest position at which a view of viewW by viewH points, at the pose's zoom and rotation, lies inside the confined area (without smoothing). A non-positive view size confines the pose's center point.
func (c *Confiner2D) Clamp(pose Pose2D, viewW, viewH float32) Pose2D {
	if c == nil {
		return pose
	}
	pose.X = finiteOrZero32(pose.X)
	pose.Y = finiteOrZero32(pose.Y)
	viewW = max(0, finiteOrZero32(viewW))
	viewH = max(0, finiteOrZero32(viewH))
	if c.Bounds != nil && finiteBounds2D(*c.Bounds) {
		bounds := *c.Bounds
		tmp := tilemap.Camera{
			X:        pose.X,
			Y:        pose.Y,
			Zoom:     pose.effectiveZoom(),
			Rotation: finiteOrZero32(pose.Rotation),
			Width:    viewW,
			Height:   viewH,
			Bounds:   &bounds,
		}
		tmp.Clamp()
		pose.X, pose.Y = tmp.X, tmp.Y
	}
	if len(c.Polygon) >= 3 {
		z := float64(pose.effectiveZoom())
		x, y := c.clampPolygon(vec2D{float64(pose.X), float64(pose.Y)}, float64(viewW)/2/z, float64(viewH)/2/z, float64(finiteOrZero32(pose.Rotation)))
		pose.X, pose.Y = float32(x), float32(y)
	}
	return pose
}

// Contains reports whether the view of viewW by viewH points at pose lies inside the confined area.
func (c *Confiner2D) Contains(pose Pose2D, viewW, viewH float32) bool {
	if c == nil {
		return true
	}
	if !isFinite32(pose.X) || !isFinite32(pose.Y) {
		return false
	}
	clamped := c.Clamp(pose, viewW, viewH)
	const eps = 1e-3
	return math.Abs(float64(clamped.X-pose.X)) <= eps && math.Abs(float64(clamped.Y-pose.Y)) <= eps
}

// Snap immediately clamps pose inside the confined area and resets smoothing history to the clamped position.
func (c *Confiner2D) Snap(pose Pose2D, viewW, viewH float32) Pose2D {
	clamped := c.Clamp(pose, viewW, viewH)
	if c != nil {
		c.prevX, c.prevY = clamped.X, clamped.Y
		c.hasPrev = true
	}
	return clamped
}

// Step confines pose over dt.
//
// Inside the confined area, Step introduces zero lag when the previous position was also inside; when the view leaves the area or the previous position was outside (such as after the area changed), Step eases smoothly toward Clamp(pose) at rate Smoothing (or clamps immediately when Smoothing <= 0).
func (c *Confiner2D) Step(pose Pose2D, viewW, viewH float32, dt time.Duration) Pose2D {
	if c == nil {
		return pose
	}
	clamped := c.Clamp(pose, viewW, viewH)
	if !isFinite32(c.Smoothing) || c.Smoothing <= 0 || !c.hasPrev {
		c.prevX, c.prevY = clamped.X, clamped.Y
		c.hasPrev = true
		return clamped
	}
	if dt <= 0 {
		pose.X, pose.Y = c.prevX, c.prevY
		return pose
	}
	prev := pose
	prev.X, prev.Y = c.prevX, c.prevY
	if clamped.X == pose.X && clamped.Y == pose.Y && c.Contains(prev, viewW, viewH) {
		c.prevX, c.prevY = pose.X, pose.Y
		return pose
	}
	alpha := expAlpha(c.Smoothing, dt)
	pose.X = c.prevX + (clamped.X-c.prevX)*alpha
	pose.Y = c.prevY + (clamped.Y-c.prevY)*alpha
	c.prevX, c.prevY = pose.X, pose.Y
	return pose
}

func finiteBounds2D(b core.Bounds) bool {
	return isFinite32(float32(b.Origin.X)) && isFinite32(float32(b.Origin.Y)) &&
		isFinite32(float32(b.Size.Width)) && isFinite32(float32(b.Size.Height))
}

// clampPolygon returns the center closest to p at which a view with half extents hw and hh, turned by rot, lies inside c.Polygon.
func (c *Confiner2D) clampPolygon(p vec2D, hw, hh, rot float64) (float64, float64) {
	if !c.buildPlanes() {
		return p.x, p.y
	}
	sin, cos := math.Sincos(rot)
	u := vec2D{cos, sin}
	v := vec2D{-sin, cos}
	support := func(n vec2D) float64 {
		return math.Abs(n.dot(u))*hw + math.Abs(n.dot(v))*hh
	}
	inside := func(q vec2D, k float64) bool {
		for _, pl := range c.planes {
			if pl.n.dot(q)+k*support(pl.n) > pl.d+1e-9*(1+math.Abs(pl.d)) {
				return false
			}
		}
		return true
	}
	if inside(p, 1) {
		return p.x, p.y
	}
	// The centers at which the view scaled by k fits form the polygon with every edge moved inward by k times the view's support along its normal.
	region := c.clipRegion(1, support)
	if len(region) == 0 {
		// The full view fits nowhere: find the largest scale that still fits (the whole polygon at scale 0 always does).
		lo, hi := 0.0, 1.0
		for range 40 {
			mid := 0.5 * (lo + hi)
			if len(c.clipRegion(mid, support)) > 0 {
				lo = mid
			} else {
				hi = mid
			}
		}
		if inside(p, lo) {
			return p.x, p.y
		}
		region = c.clipRegion(lo, support)
		if len(region) == 0 {
			return p.x, p.y
		}
	}
	return closestOnPolygon(region, p)
}

// buildPlanes fills c.planes with the outward edges of c.Polygon and reports whether the polygon has an area.
func (c *Confiner2D) buildPlanes() bool {
	c.planes = c.planes[:0]
	n := len(c.Polygon)
	var area2 float64
	for i := range n {
		a, b := c.Polygon[i], c.Polygon[(i+1)%n]
		area2 += float64(a.X)*float64(b.Y) - float64(a.Y)*float64(b.X)
	}
	if !isFinite64(area2) || math.Abs(area2) < 1e-12 {
		return false
	}
	sign := 1.0
	if area2 < 0 {
		sign = -1
	}
	for i := range n {
		a := vec2D{float64(c.Polygon[i].X), float64(c.Polygon[i].Y)}
		b := vec2D{float64(c.Polygon[(i+1)%n].X), float64(c.Polygon[(i+1)%n].Y)}
		e := b.sub(a)
		l := math.Hypot(e.x, e.y)
		if l < 1e-12 {
			continue
		}
		// For a counter-clockwise polygon (positive signed area) the outward normal of edge e is (e.y, -e.x).
		nrm := vec2D{sign * e.y / l, -sign * e.x / l}
		c.planes = append(c.planes, halfPlane2D{n: nrm, d: nrm.dot(a)})
	}
	return len(c.planes) >= 3
}

// clipRegion returns the polygon of centers at which the view scaled by k fits, clipping c.Polygon by each edge moved inward by k times support; the result is empty when no center fits. It reuses c's scratch buffers, so it is valid until the next call.
func (c *Confiner2D) clipRegion(k float64, support func(vec2D) float64) []vec2D {
	cur := c.clipA[:0]
	for _, p := range c.Polygon {
		cur = append(cur, vec2D{float64(p.X), float64(p.Y)})
	}
	next := c.clipB[:0]
	for _, pl := range c.planes {
		limit := pl.d - k*support(pl.n)
		next = next[:0]
		for i := range cur {
			a := cur[(i+len(cur)-1)%len(cur)]
			b := cur[i]
			da := pl.n.dot(a) - limit
			db := pl.n.dot(b) - limit
			if db <= 0 {
				if da > 0 {
					next = append(next, lerpVec2D(a, b, da/(da-db)))
				}
				next = append(next, b)
			} else if da <= 0 {
				next = append(next, lerpVec2D(a, b, da/(da-db)))
			}
		}
		cur, next = next, cur
		if len(cur) == 0 {
			break
		}
	}
	c.clipA, c.clipB = cur, next
	return cur
}

func lerpVec2D(a, b vec2D, t float64) vec2D {
	return vec2D{a.x + (b.x-a.x)*t, a.y + (b.y-a.y)*t}
}

// closestOnPolygon returns the point on the boundary of the convex polygon poly closest to p, which lies outside it.
func closestOnPolygon(poly []vec2D, p vec2D) (float64, float64) {
	best := poly[0]
	bestD := math.Inf(1)
	for i := range poly {
		a, b := poly[i], poly[(i+1)%len(poly)]
		ab := b.sub(a)
		t := 0.0
		if l2 := ab.dot(ab); l2 > 0 {
			t = min(1, max(0, p.sub(a).dot(ab)/l2))
		}
		q := lerpVec2D(a, b, t)
		if d := q.sub(p).dot(q.sub(p)); d < bestD {
			best, bestD = q, d
		}
	}
	return best.x, best.y
}

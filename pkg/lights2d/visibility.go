package lights2d

import (
	"math"
	"slices"

	"github.com/nsgo-dev/nsgo/core"
)

// DefaultLightMask is the default 32-bit light mask bit (bit 0) assigned to
// layers, objects, and occluders when no explicit mask is configured.
const DefaultLightMask uint32 = 1

// CullMode controls which side of an occluder's directed edges blocks light in
// Y-down 2D screen coordinates (+X right, +Y down), matching Godot 4's
// OccluderPolygon2D.cull_mode.
//
// For a directed edge A -> B relative to a point light at L (or a directional
// light traveling along unit vector dir, equivalent to L at -∞ * dir), the
// signed 2D cross product cross = (A.x - L.x)*(B.y - L.y) - (A.y - L.y)*(B.x - L.x)
// (limit dirCross = (B.y - A.y)*dir.x - (B.x - A.x)*dir.y) is positive when
// triangle (L, A, B) is wound clockwise on screen and negative when wound
// counter-clockwise:
//   - CullDisabled blocks light from both sides (default).
//   - CullClockwise culls edges whose (L, A, B) triangle is clockwise
//     (cross >= 0), letting light pass through the front face of a
//     counter-clockwise polygon while its back edges cast shadows behind it.
//   - CullCounterClockwise culls edges whose (L, A, B) triangle is
//     counter-clockwise (cross <= 0), letting light pass through the front face
//     of a clockwise polygon (such as RectOccluder) while its back edges cast
//     shadows behind it.
type CullMode uint8

const (
	// CullDisabled treats all occluder edges as double-sided (default).
	CullDisabled CullMode = iota
	// CullClockwise culls edges oriented clockwise relative to the light in
	// Y-down 2D coordinates.
	CullClockwise
	// CullCounterClockwise culls edges oriented counter-clockwise relative to
	// the light in Y-down 2D coordinates.
	CullCounterClockwise
)

// String returns "disabled", "clockwise", or "counterClockwise".
func (c CullMode) String() string {
	switch c {
	case CullClockwise:
		return "clockwise"
	case CullCounterClockwise:
		return "counterClockwise"
	default:
		return "disabled"
	}
}

func effectiveCullMode(c CullMode) CullMode {
	switch c {
	case CullClockwise, CullCounterClockwise:
		return c
	default:
		return CullDisabled
	}
}

// Segment is a 2D line segment from A to B that blocks light.
type Segment struct {
	A, B core.Point
}

// Occluder blocks light along its edges.
//
// Vertices form a closed polygon by default (each consecutive pair of vertices,
// plus the closing edge from the last vertex back to the first when there are
// at least three vertices). Setting Open to true leaves Vertices as an open
// polyline that omits the closing edge. Segments are additional explicit line
// segments. An Occluder may populate Vertices, Segments, or both.
//
// LightMask is a 32-bit bitmask matched against Light.ShadowMask and
// DirectionalLight.ShadowMask. A zero LightMask defaults to DefaultLightMask
// (bit 0).
//
// CullMode optionally enables one-sided face culling relative to each light's
// origin or travel direction (zero is CullDisabled, double-sided).
type Occluder struct {
	Vertices  []core.Point
	Segments  []Segment
	LightMask uint32
	CullMode  CullMode
	Open      bool
}

// EffectiveLightMask returns the occluder's effective 32-bit shadow mask,
// defaulting a zero LightMask to DefaultLightMask.
func (o Occluder) EffectiveLightMask() uint32 {
	if o.LightMask == 0 {
		return DefaultLightMask
	}
	return o.LightMask
}

// occluderMatchesMask reports whether an occluder with occMask casts shadows
// for a light with shadowMask (0 on shadowMask matches every occluder).
func occluderMatchesMask(occMask, shadowMask uint32) bool {
	if shadowMask == 0 {
		return true
	}
	if occMask == 0 {
		occMask = DefaultLightMask
	}
	return (occMask & shadowMask) != 0
}

// itemMatchesMask reports whether a light with lightItemMask illuminates an
// item/layer with itemMask. itemMask == 0 is unlit and matches no light;
// lightItemMask == 0 matches every non-zero itemMask.
func itemMatchesMask(itemMask, lightItemMask uint32) bool {
	if itemMask == 0 {
		return false
	}
	if lightItemMask == 0 {
		return true
	}
	return (itemMask & lightItemMask) != 0
}

// RectOccluder returns a closed rectangular Occluder for b.
func RectOccluder(b core.Bounds) Occluder {
	x0 := b.Origin.X
	y0 := b.Origin.Y
	x1 := x0 + b.Size.Width
	y1 := y0 + b.Size.Height
	return Occluder{
		Vertices: []core.Point{
			{X: x0, Y: y0},
			{X: x1, Y: y0},
			{X: x1, Y: y1},
			{X: x0, Y: y1},
		},
	}
}

// PolygonOccluder returns a closed polygon Occluder from vertices.
func PolygonOccluder(vertices ...core.Point) Occluder {
	var cp []core.Point
	if len(vertices) > 0 {
		cp = make([]core.Point, len(vertices))
		copy(cp, vertices)
	}
	return Occluder{Vertices: cp}
}

// PolylineOccluder returns an open polyline Occluder from vertices, omitting
// the closing edge from the last vertex back to the first.
func PolylineOccluder(vertices ...core.Point) Occluder {
	var cp []core.Point
	if len(vertices) > 0 {
		cp = make([]core.Point, len(vertices))
		copy(cp, vertices)
	}
	return Occluder{Vertices: cp, Open: true}
}

// SegmentOccluder returns an Occluder built from explicit line segments.
func SegmentOccluder(segments ...Segment) Occluder {
	var cp []Segment
	if len(segments) > 0 {
		cp = make([]Segment, len(segments))
		copy(cp, segments)
	}
	return Occluder{Segments: cp}
}

type seg64 struct {
	ax, ay float64
	bx, by float64
	minX   float64
	maxX   float64
	minY   float64
	maxY   float64
	cull   CullMode
}

// blocksPoint reports whether s blocks a point/spot light at (ox, oy) under
// s.cull in Y-down 2D coordinates (+X right, +Y down).
func (s seg64) blocksPoint(ox, oy float64) bool {
	if s.cull == CullDisabled {
		return true
	}
	// Signed area * 2 of triangle (L, A, B): > 0 is CW, < 0 is CCW in Y-down.
	ax, ay := s.ax-ox, s.ay-oy
	bx, by := s.bx-ox, s.by-oy
	cross := ax*by - ay*bx
	segLen := math.Hypot(s.bx-s.ax, s.by-s.ay)
	dist := math.Max(1.0, math.Hypot(ax, ay))
	eps := 1e-9 * segLen * dist
	switch s.cull {
	case CullClockwise:
		return cross < -eps
	case CullCounterClockwise:
		return cross > eps
	default:
		return true
	}
}

// blocksDirection reports whether s blocks a directional light traveling in
// direction (dx, dy) under s.cull in Y-down 2D coordinates (+X right, +Y down).
func (s seg64) blocksDirection(dx, dy float64) bool {
	if s.cull == CullDisabled {
		return true
	}
	// Limit of cross(A - t*dir, A, B) / t as t -> +inf:
	// (by - ay)*dx - (bx - ax)*dy. > 0 is CW, < 0 is CCW in Y-down.
	ex, ey := s.bx-s.ax, s.by-s.ay
	dirCross := ey*dx - ex*dy
	eps := 1e-9 * math.Hypot(ex, ey) * math.Max(1.0, math.Hypot(dx, dy))
	switch s.cull {
	case CullClockwise:
		return dirCross < -eps
	case CullCounterClockwise:
		return dirCross > eps
	default:
		return true
	}
}

func isFinite32(v float32) bool {
	return !math.IsNaN(float64(v)) && !math.IsInf(float64(v), 0)
}

func isFinite64(v float64) bool {
	return !math.IsNaN(v) && !math.IsInf(v, 0)
}

func makeSeg64(ax, ay, bx, by float64, cull CullMode) (seg64, bool) {
	if !isFinite64(ax) || !isFinite64(ay) || !isFinite64(bx) || !isFinite64(by) {
		return seg64{}, false
	}
	dx, dy := bx-ax, by-ay
	if dx*dx+dy*dy < 1e-18 {
		return seg64{}, false
	}
	return seg64{
		ax: ax, ay: ay,
		bx: bx, by: by,
		minX: math.Min(ax, bx),
		maxX: math.Max(ax, bx),
		minY: math.Min(ay, by),
		maxY: math.Max(ay, by),
		cull: effectiveCullMode(cull),
	}, true
}

func occluderVertexEdgeCount(occ Occluder) int {
	n := len(occ.Vertices)
	if n < 2 {
		return 0
	}
	if n == 2 || occ.Open {
		return n - 1
	}
	return n
}

func appendOccluderSegments(dst []seg64, occluders []Occluder) []seg64 {
	return appendOccluderSegmentsForMask(dst, occluders, 0)
}

func appendOccluderSegmentsForMask(dst []seg64, occluders []Occluder, shadowMask uint32) []seg64 {
	for _, occ := range occluders {
		if !occluderMatchesMask(occ.LightMask, shadowMask) {
			continue
		}
		cull := effectiveCullMode(occ.CullMode)
		n := len(occ.Vertices)
		edges := occluderVertexEdgeCount(occ)
		for i := range edges {
			a := occ.Vertices[i]
			b := occ.Vertices[(i+1)%n]
			if s, ok := makeSeg64(float64(a.X), float64(a.Y), float64(b.X), float64(b.Y), cull); ok {
				dst = append(dst, s)
			}
		}
		for _, seg := range occ.Segments {
			if s, ok := makeSeg64(float64(seg.A.X), float64(seg.A.Y), float64(seg.B.X), float64(seg.B.Y), cull); ok {
				dst = append(dst, s)
			}
		}
	}
	return dst
}

func appendOccluderSegmentsForMaskInBox(dst []seg64, occluders []Occluder, shadowMask uint32, minX, minY, maxX, maxY float64) []seg64 {
	for _, occ := range occluders {
		if !occluderMatchesMask(occ.LightMask, shadowMask) {
			continue
		}
		cull := effectiveCullMode(occ.CullMode)
		n := len(occ.Vertices)
		edges := occluderVertexEdgeCount(occ)
		for i := range edges {
			a := occ.Vertices[i]
			b := occ.Vertices[(i+1)%n]
			if s, ok := makeSeg64(float64(a.X), float64(a.Y), float64(b.X), float64(b.Y), cull); ok &&
				!(s.maxX < minX || s.minX > maxX || s.maxY < minY || s.minY > maxY) {
				dst = append(dst, s)
			}
		}
		for _, seg := range occ.Segments {
			if s, ok := makeSeg64(float64(seg.A.X), float64(seg.A.Y), float64(seg.B.X), float64(seg.B.Y), cull); ok &&
				!(s.maxX < minX || s.minX > maxX || s.maxY < minY || s.minY > maxY) {
				dst = append(dst, s)
			}
		}
	}
	return dst
}

func appendOccluderSegmentsForDirCorridor(dst []seg64, occluders []Occluder, shadowMask uint32, sx0, sy0, sx1, sy1, rx, ry, maxDist float64) []seg64 {
	// Project sprite AABB onto forward ray axis (rx, ry) and perpendicular axis (-ry, rx).
	// A segment can only intersect a ray from inside [sx0,sx1]x[sy0,sy1] along (rx, ry)
	// if its perpendicular interval overlaps the sprite's and its max forward projection
	// reaches at least the sprite's min forward projection (and min forward <= maxF + maxDist).
	px, py := -ry, rx
	c0f := sx0*rx + sy0*ry
	c1f := sx1*rx + sy0*ry
	c2f := sx0*rx + sy1*ry
	c3f := sx1*rx + sy1*ry
	minF := min(min(c0f, c1f), min(c2f, c3f)) - 1e-6
	maxF := max(max(c0f, c1f), max(c2f, c3f)) + 1e-6

	c0p := sx0*px + sy0*py
	c1p := sx1*px + sy0*py
	c2p := sx0*px + sy1*py
	c3p := sx1*px + sy1*py
	minP := min(min(c0p, c1p), min(c2p, c3p)) - 1e-6
	maxP := max(max(c0p, c1p), max(c2p, c3p)) + 1e-6

	hasMaxDist := maxDist > 0
	maxFReach := maxF + maxDist

	inCorridor := func(s seg64) bool {
		af := s.ax*rx + s.ay*ry
		bf := s.bx*rx + s.by*ry
		if max(af, bf) < minF {
			return false
		}
		if hasMaxDist && min(af, bf) > maxFReach {
			return false
		}
		ap := s.ax*px + s.ay*py
		bp := s.bx*px + s.by*py
		if max(ap, bp) < minP || min(ap, bp) > maxP {
			return false
		}
		return true
	}

	for _, occ := range occluders {
		if !occluderMatchesMask(occ.LightMask, shadowMask) {
			continue
		}
		cull := effectiveCullMode(occ.CullMode)
		n := len(occ.Vertices)
		edges := occluderVertexEdgeCount(occ)
		for i := range edges {
			a := occ.Vertices[i]
			b := occ.Vertices[(i+1)%n]
			if s, ok := makeSeg64(float64(a.X), float64(a.Y), float64(b.X), float64(b.Y), cull); ok && inCorridor(s) {
				dst = append(dst, s)
			}
		}
		for _, seg := range occ.Segments {
			if s, ok := makeSeg64(float64(seg.A.X), float64(seg.A.Y), float64(seg.B.X), float64(seg.B.Y), cull); ok && inCorridor(s) {
				dst = append(dst, s)
			}
		}
	}
	return dst
}

func occluderOverlapsBox(occ Occluder, minX, minY, maxX, maxY float64) bool {
	n := len(occ.Vertices)
	if n >= 2 {
		vMinX, vMaxX := math.Inf(1), math.Inf(-1)
		vMinY, vMaxY := math.Inf(1), math.Inf(-1)
		for _, pt := range occ.Vertices {
			px, py := float64(pt.X), float64(pt.Y)
			if px < vMinX {
				vMinX = px
			}
			if px > vMaxX {
				vMaxX = px
			}
			if py < vMinY {
				vMinY = py
			}
			if py > vMaxY {
				vMaxY = py
			}
		}
		if !(vMaxX < minX || vMinX > maxX || vMaxY < minY || vMinY > maxY) {
			return true
		}
	}
	for _, seg := range occ.Segments {
		ax, ay := float64(seg.A.X), float64(seg.A.Y)
		bx, by := float64(seg.B.X), float64(seg.B.Y)
		sMinX, sMaxX := ax, bx
		if sMinX > sMaxX {
			sMinX, sMaxX = sMaxX, sMinX
		}
		sMinY, sMaxY := ay, by
		if sMinY > sMaxY {
			sMinY, sMaxY = sMaxY, sMinY
		}
		if !(sMaxX < minX || sMinX > maxX || sMaxY < minY || sMinY > maxY) {
			return true
		}
	}
	return false
}

func filterOccludersByMask(occluders []Occluder, shadowMask uint32) []Occluder {
	if shadowMask == 0 || len(occluders) == 0 {
		return occluders
	}
	allMatch := true
	for _, occ := range occluders {
		if !occluderMatchesMask(occ.LightMask, shadowMask) {
			allMatch = false
			break
		}
	}
	if allMatch {
		return occluders
	}
	out := make([]Occluder, 0, len(occluders))
	for _, occ := range occluders {
		if occluderMatchesMask(occ.LightMask, shadowMask) {
			out = append(out, occ)
		}
	}
	return out
}

// VisibilityPolygon computes the exact 2D visibility polygon from origin within
// the bounding square [origin.X-radius, origin.X+radius] x [origin.Y-radius, origin.Y+radius]
// against occluders using radial ray casting.
//
// It returns nil when radius <= 0 or any input is non-finite.
func VisibilityPolygon(origin core.Point, radius float32, occluders []Occluder) []core.Point {
	if !isFinite32(float32(origin.X)) || !isFinite32(float32(origin.Y)) || !isFinite32(radius) || radius <= 0 {
		return nil
	}
	ox, oy := float64(origin.X), float64(origin.Y)
	r := float64(radius)
	minX, maxX := ox-r, ox+r
	minY, maxY := oy-r, oy+r

	// Start with the four bounding-box boundary edges around origin ± radius.
	var segBuf [32]seg64
	segs := segBuf[:0]
	bboxSegs := [4][4]float64{
		{minX, minY, maxX, minY},
		{maxX, minY, maxX, maxY},
		{maxX, maxY, minX, maxY},
		{minX, maxY, minX, minY},
	}
	for _, bs := range bboxSegs {
		if s, ok := makeSeg64(bs[0], bs[1], bs[2], bs[3], CullDisabled); ok {
			segs = append(segs, s)
		}
	}

	// Collect occluder segments that overlap the light's bounding box and pass
	// one-sided face culling relative to origin.
	occStart := len(segs)
	segs = appendOccluderSegmentsForMaskInBox(segs, occluders, 0, minX, minY, maxX, maxY)
	kept := occStart
	for i := occStart; i < len(segs); i++ {
		if segs[i].blocksPoint(ox, oy) {
			segs[kept] = segs[i]
			kept++
		}
	}
	segs = segs[:kept]

	// Gather critical ray angles to bounding-box corners, occluder endpoints
	// inside the bounding box, and segment intersections.
	const rayEps = 1e-5
	var angleBuf [128]float64
	angles := angleBuf[:0]
	addPoint := func(px, py float64) {
		dx, dy := px-ox, py-oy
		if dx*dx+dy*dy < 1e-18 {
			return
		}
		a := math.Atan2(dy, dx)
		angles = append(angles, wrapAngle64(a-rayEps), wrapAngle64(a), wrapAngle64(a+rayEps))
	}

	// Bounding-box corners.
	addPoint(minX, minY)
	addPoint(maxX, minY)
	addPoint(maxX, maxY)
	addPoint(minX, maxY)

	// Occluder endpoints and intersections (with bbox and with other occluder segments).
	for i := occStart; i < len(segs); i++ {
		s := segs[i]
		if s.ax >= minX && s.ax <= maxX && s.ay >= minY && s.ay <= maxY {
			addPoint(s.ax, s.ay)
		}
		if s.bx >= minX && s.bx <= maxX && s.by >= minY && s.by <= maxY {
			addPoint(s.bx, s.by)
		}
		// Intersections with the four bounding-box sides and prior occluder segments.
		for j := range i {
			o := segs[j]
			if s.maxX < o.minX || s.minX > o.maxX || s.maxY < o.minY || s.minY > o.maxY {
				continue
			}
			if ix, iy, ok := segmentIntersection(s, o); ok {
				if ix >= minX-1e-9 && ix <= maxX+1e-9 && iy >= minY-1e-9 && iy <= maxY+1e-9 {
					addPoint(ix, iy)
				}
			}
		}
	}

	slices.Sort(angles)

	// Deduplicate nearly identical ray angles.
	uniqueAngles := angles[:0]
	for _, a := range angles {
		if len(uniqueAngles) == 0 || a-uniqueAngles[len(uniqueAngles)-1] > 1e-9 {
			uniqueAngles = append(uniqueAngles, a)
		}
	}

	type pt64 struct{ x, y float64 }
	var hitBuf [128]pt64
	hits := hitBuf[:0]
	for _, a := range uniqueAngles {
		dy, dx := math.Sincos(a)
		bestT := math.Inf(1)
		for _, s := range segs {
			if t, ok := raySegmentIntersect(ox, oy, dx, dy, s); ok && t < bestT {
				bestT = t
			}
		}
		if !math.IsInf(bestT, 1) {
			hits = append(hits, pt64{x: ox + bestT*dx, y: oy + bestT*dy})
		}
	}

	if len(hits) < 3 {
		return nil
	}

	scale := math.Max(1.0, r)
	dupEps := scale * 1e-8
	dupEpsSq := dupEps * dupEps
	colEps := scale * 1e-5

	// Step 1: Drop exact/near-identical consecutive points in place.
	dedup := hits[:0]
	for _, p := range hits {
		if len(dedup) == 0 {
			dedup = append(dedup, p)
			continue
		}
		dx := p.x - dedup[len(dedup)-1].x
		dy := p.y - dedup[len(dedup)-1].y
		if dx*dx+dy*dy > dupEpsSq {
			dedup = append(dedup, p)
		}
	}
	for len(dedup) > 1 {
		dx := dedup[0].x - dedup[len(dedup)-1].x
		dy := dedup[0].y - dedup[len(dedup)-1].y
		if dx*dx+dy*dy > dupEpsSq {
			break
		}
		dedup = dedup[:len(dedup)-1]
	}

	// Step 2: Prune collinear intermediate vertices cyclically using ping-pong buffers.
	pruned := dedup
	var altBuf [128]pt64
	next := altBuf[:0]
	changed := true
	for changed && len(pruned) > 3 {
		changed = false
		next = next[:0]
		n := len(pruned)
		for i := range n {
			var prev pt64
			if len(next) > 0 {
				prev = next[len(next)-1]
			} else {
				prev = pruned[(i-1+n)%n]
			}
			curr := pruned[i]
			nxt := pruned[(i+1)%n]
			if isCollinearBetween(prev.x, prev.y, curr.x, curr.y, nxt.x, nxt.y, colEps) && len(pruned)-1 >= 3 {
				changed = true
				continue
			}
			next = append(next, curr)
		}
		// Check wrap-around for first vertex against final kept last vertex.
		if len(next) > 3 && isCollinearBetween(next[len(next)-1].x, next[len(next)-1].y, next[0].x, next[0].y, next[1].x, next[1].y, colEps) {
			next = next[1:]
			changed = true
		}
		if len(next) < 3 {
			break
		}
		pruned, next = next, pruned
	}

	// Step 3: Drop any remaining tightly coincident vertices.
	mergeEps := scale * 1e-6
	mergeEpsSq := mergeEps * mergeEps
	out := make([]core.Point, 0, len(pruned))
	for _, p := range pruned {
		pt := core.Point{X: core.Points(p.x), Y: core.Points(p.y)}
		if len(out) > 0 {
			last := out[len(out)-1]
			dx := float64(pt.X - last.X)
			dy := float64(pt.Y - last.Y)
			if dx*dx+dy*dy <= mergeEpsSq {
				continue
			}
		}
		out = append(out, pt)
	}
	if len(out) > 1 {
		first, last := out[0], out[len(out)-1]
		dx := float64(first.X - last.X)
		dy := float64(first.Y - last.Y)
		if dx*dx+dy*dy <= mergeEpsSq {
			out = out[:len(out)-1]
		}
	}
	if len(out) < 3 {
		return nil
	}
	return out
}

// Visible reports whether the line of sight from origin to target is
// unobstructed by occluders.
func Visible(origin, target core.Point, occluders []Occluder) bool {
	if len(occluders) == 0 {
		return true
	}
	segs := appendOccluderSegments(nil, occluders)
	return visibleSegments(float64(origin.X), float64(origin.Y), float64(target.X), float64(target.Y), segs)
}

// LineOfSight returns a function that reports Visible against *occluders, reading the slice on every call so a game that rebuilds its occluders keeps one function. It has the shape of ai.LineOfSight, so the occluders that cast shadows also block an agent's sight.
func LineOfSight(occluders *[]Occluder) func(from, to core.Point) bool {
	return func(from, to core.Point) bool {
		return Visible(from, to, *occluders)
	}
}

func visibleSegments(ox, oy, tx, ty float64, segs []seg64) bool {
	dx, dy := tx-ox, ty-oy
	if dx*dx+dy*dy < 1e-18 {
		return true
	}
	minX, maxX := math.Min(ox, tx), math.Max(ox, tx)
	minY, maxY := math.Min(oy, ty), math.Max(oy, ty)

	for _, s := range segs {
		if !s.blocksPoint(ox, oy) {
			continue
		}
		if s.maxX < minX || s.minX > maxX || s.maxY < minY || s.minY > maxY {
			continue
		}
		sx, sy := s.bx-s.ax, s.by-s.ay
		vx, vy := s.ax-ox, s.ay-oy
		denom := dx*sy - dy*sx
		if math.Abs(denom) <= 1e-12 {
			continue
		}
		invDenom := 1.0 / denom
		t := (vx*sy - vy*sx) * invDenom
		if t <= 1e-6 || t >= 1-1e-6 {
			continue
		}
		u := (vx*dy - vy*dx) * invDenom
		if u >= -1e-6 && u <= 1+1e-6 {
			return false
		}
	}
	return true
}

// directionalVisible reports whether point (px, py) is unshadowed by segs
// along a directional light traveling in unit direction (dx, dy) with maximum
// shadow extrusion distance maxDist (<= 0 means unbounded).
func directionalVisible(px, py, dx, dy, maxDist float64, segs []seg64) bool {
	if len(segs) == 0 {
		return true
	}
	// Trace backwards toward the light source along (-dx, -dy).
	rx, ry := -dx, -dy
	for _, s := range segs {
		if !s.blocksDirection(dx, dy) {
			continue
		}
		if t, ok := raySegmentIntersect(px, py, rx, ry, s); ok && t > 1e-6 {
			if maxDist <= 0 || t <= maxDist {
				return false
			}
		}
	}
	return true
}

// softPointOffsets returns the sample origins for point/spot shadow softening.
// When softness <= 0, it returns a single origin at (cx, cy). Otherwise it
// returns center plus 6 evenly spaced points on a ring of radius softness.
func softPointOffsets(cx, cy, softness float32) [7]core.Point {
	var pts [7]core.Point
	pts[0] = core.Point{X: core.Points(cx), Y: core.Points(cy)}
	if !isFinite32(softness) || softness <= 0 {
		return pts
	}
	r := float64(softness)
	for i := range 6 {
		ang := float64(i) * (math.Pi / 3.0)
		sy, sx := math.Sincos(ang)
		pts[i+1] = core.Point{
			X: core.Points(float64(cx) + r*sx),
			Y: core.Points(float64(cy) + r*sy),
		}
	}
	return pts
}

func softPointSampleCount(softness float32) int {
	if isFinite32(softness) && softness > 0 {
		return 7
	}
	return 1
}

// softDirectionalAngles returns the sample angles for directional shadow
// softening. When softness <= 0, only index 0 (angle) is used; otherwise 5
// evenly spaced angles span [angle-softness, angle+softness].
func softDirectionalAngles(angle, softness float32) ([5]float64, int) {
	var out [5]float64
	if !isFinite32(softness) || softness <= 0 {
		out[0] = float64(angle)
		return out, 1
	}
	a := float64(angle)
	s := float64(softness)
	out[0] = a - s
	out[1] = a - 0.5*s
	out[2] = a
	out[3] = a + 0.5*s
	out[4] = a + s
	return out, 5
}

// PointInPolygon reports whether p lies inside the closed polygon poly using
// the even-odd ray-casting rule.
func PointInPolygon(p core.Point, poly []core.Point) bool {
	n := len(poly)
	if n < 3 {
		return false
	}
	px, py := float64(p.X), float64(p.Y)
	inside := false
	j := n - 1
	for i := range n {
		xi, yi := float64(poly[i].X), float64(poly[i].Y)
		xj, yj := float64(poly[j].X), float64(poly[j].Y)
		if (yi > py) != (yj > py) {
			xIntersect := (xj-xi)*(py-yi)/(yj-yi) + xi
			if px < xIntersect {
				inside = !inside
			}
		}
		j = i
	}
	return inside
}

func raySegmentIntersect(ox, oy, dx, dy float64, s seg64) (float64, bool) {
	sx, sy := s.bx-s.ax, s.by-s.ay
	vx, vy := s.ax-ox, s.ay-oy
	denom := dx*sy - dy*sx
	if math.Abs(denom) > 1e-12 {
		invDenom := 1.0 / denom
		t := (vx*sy - vy*sx) * invDenom
		if t < -1e-9 {
			return 0, false
		}
		u := (vx*dy - vy*dx) * invDenom
		if u >= -1e-11 && u <= 1+1e-11 {
			if t < 0 {
				t = 0
			}
			return t, true
		}
		return 0, false
	}
	// Ray is parallel to segment: check collinearity (dx, dy is unit length).
	if math.Abs(vx*dy-vy*dx) <= 1e-9 {
		tA := vx*dx + vy*dy
		tB := (s.bx-ox)*dx + (s.by-oy)*dy
		if tA >= 0 && tB >= 0 {
			return math.Min(tA, tB), true
		}
		if tA >= 0 || tB >= 0 {
			return 0, true
		}
	}
	return 0, false
}

func segmentIntersection(a, b seg64) (float64, float64, bool) {
	dax, day := a.bx-a.ax, a.by-a.ay
	dbx, dby := b.bx-b.ax, b.by-b.ay
	denom := dax*dby - day*dbx
	if math.Abs(denom) <= 1e-12 {
		return 0, 0, false
	}
	invDenom := 1.0 / denom
	vx, vy := b.ax-a.ax, b.ay-a.ay
	t := (vx*dby - vy*dbx) * invDenom
	if t < -1e-9 || t > 1+1e-9 {
		return 0, 0, false
	}
	u := (vx*day - vy*dax) * invDenom
	if u >= -1e-9 && u <= 1+1e-9 {
		return a.ax + t*dax, a.ay + t*day, true
	}
	return 0, 0, false
}

func isCollinearBetween(ax, ay, bx, by, cx, cy, eps float64) bool {
	acx, acy := cx-ax, cy-ay
	acLen := math.Sqrt(acx*acx + acy*acy)
	if acLen <= eps {
		return true
	}
	// Perpendicular distance from B to line AC.
	cross := math.Abs((bx-ax)*acy - (by-ay)*acx)
	if cross > eps*acLen {
		return false
	}
	// Ensure B lies between A and C (not a reversal/spike).
	dot := (bx-ax)*(cx-bx) + (by-ay)*(cy-by)
	return dot >= -eps*acLen
}

// wrapAngle64 wraps angle a into (-pi, pi].
func wrapAngle64(a float64) float64 {
	a = math.Mod(a+math.Pi, 2*math.Pi)
	if a <= 0 {
		a += 2 * math.Pi
	}
	return a - math.Pi
}

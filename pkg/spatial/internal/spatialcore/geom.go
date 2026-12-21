// Package spatialcore provides shared, NSGo-free float64 geometry predicates,
// DDA stepping, and the generic 2D dynamic AABB tree backing both pkg/spatial
// and pkg/spatial/index.
package spatialcore

import (
	"cmp"
	"math"
	"slices"

	"github.com/nsgo-dev/nsgo-game/internal/detmath"
)

// AABB is a float64 2D axis-aligned bounding box [MinX, MaxX] x [MinY, MaxY].
type AABB struct {
	MinX, MinY float64
	MaxX, MaxY float64
}

// IsFinite reports whether v is neither NaN nor Inf.
func IsFinite(v float64) bool {
	return !math.IsNaN(v) && !math.IsInf(v, 0)
}

// Union returns the smallest AABB enclosing both a and b.
func Union(a, b AABB) AABB {
	return AABB{
		MinX: min(a.MinX, b.MinX),
		MinY: min(a.MinY, b.MinY),
		MaxX: max(a.MaxX, b.MaxX),
		MaxY: max(a.MaxY, b.MaxY),
	}
}

// IntersectsStrict reports whether a and b overlap with positive area.
func IntersectsStrict(a, b AABB) bool {
	return a.MinX < b.MaxX && a.MaxX > b.MinX && a.MinY < b.MaxY && a.MaxY > b.MinY
}

// IntersectsInclusive reports whether closed boxes a and b overlap or touch.
func IntersectsInclusive(a, b AABB) bool {
	return a.MinX <= b.MaxX && a.MaxX >= b.MinX && a.MinY <= b.MaxY && a.MaxY >= b.MinY
}

// ContainsPointHalfOpen reports whether (x, y) lies in [MinX, MaxX) x [MinY, MaxY).
func (b AABB) ContainsPointHalfOpen(x, y float64) bool {
	return x >= b.MinX && x < b.MaxX && y >= b.MinY && y < b.MaxY
}

// ContainsAABB reports whether outer encloses inner.
func (b AABB) ContainsAABB(inner AABB) bool {
	return b.MinX <= inner.MinX && b.MaxX >= inner.MaxX && b.MinY <= inner.MinY && b.MaxY >= inner.MaxY
}

// HalfPerimeter returns (MaxX - MinX) + (MaxY - MinY), monotone with perimeter
// and free of FMA differences across architectures.
func (b AABB) HalfPerimeter() float64 {
	return (b.MaxX - b.MinX) + (b.MaxY - b.MinY)
}

// BoundsDistanceSquared returns the squared Euclidean distance from (px, py) to
// the closest point on b (0 when inside or on the boundary).
func BoundsDistanceSquared(px, py float64, b AABB) float64 {
	dx := max(b.MinX-px, px-b.MaxX, 0)
	dy := max(b.MinY-py, py-b.MaxY, 0)
	return detmath.MulAdd64(dx, dx, float64(dy*dy))
}

// CircleIntersects reports whether the closed circle (cx, cy, sqrt(r2)) intersects b.
func CircleIntersects(cx, cy, r2 float64, b AABB) bool {
	return BoundsDistanceSquared(cx, cy, b) <= r2
}

// Ray is a validated, unit-direction 2D ray P(t) = (OX, OY) + t*(UX, UY) for
// t in [0, MaxDist]. MaxDist may be +Inf.
type Ray struct {
	OX, OY  float64
	UX, UY  float64
	InvX    float64
	InvY    float64
	HasInvX bool
	HasInvY bool
	MaxDist float64
	Valid   bool
}

// MakeRay builds a validated Ray from origin, direction, and maxDist.
// Direction is normalized so T and maxDist are always in Euclidean distance units.
// Non-finite origin/dir, zero-length dir, NaN maxDist, or maxDist <= 0 produce
// an invalid Ray. maxDist == +Inf is valid.
func MakeRay(ox, oy, dx, dy, maxDist float64) Ray {
	if !IsFinite(ox) || !IsFinite(oy) || !IsFinite(dx) || !IsFinite(dy) || !(maxDist > 0) {
		return Ray{}
	}
	length := math.Hypot(dx, dy)
	if math.IsInf(length, 0) {
		dx *= 0.5
		dy *= 0.5
		length = math.Hypot(dx, dy)
	}
	if !(length > 0) || math.IsInf(length, 0) {
		return Ray{}
	}
	ux := dx / length
	uy := dy / length
	var invX, invY float64
	var hasInvX, hasInvY bool
	if ux != 0 {
		invX = 1.0 / ux
		hasInvX = IsFinite(invX)
	}
	if uy != 0 {
		invY = 1.0 / uy
		hasInvY = IsFinite(invY)
	}
	return Ray{
		OX:      ox,
		OY:      oy,
		UX:      ux,
		UY:      uy,
		InvX:    invX,
		InvY:    invY,
		HasInvX: hasInvX,
		HasInvY: hasInvY,
		MaxDist: maxDist,
		Valid:   true,
	}
}

// RayAABB computes the exact slab intersection of r with closed box b.
//
// When the ray starts strictly inside b (tEnter < 0 <= tExit), it returns
// t = 0 and normal (0, 0). When the ray enters a face at t >= 0, normal is
// the outward unit normal of that face, with exact corner hits deterministically
// selecting the X face normal.
func RayAABB(r Ray, b AABB) (t, nx, ny float64, hit bool) {
	if !r.Valid {
		return 0, 0, 0, false
	}
	var tMinX, tMaxX, nxEntry float64
	if r.UX == 0 {
		if r.OX < b.MinX || r.OX > b.MaxX {
			return 0, 0, 0, false
		}
		tMinX = math.Inf(-1)
		tMaxX = math.Inf(1)
	} else {
		var t1, t2 float64
		if r.HasInvX {
			t1 = (b.MinX - r.OX) * r.InvX
			t2 = (b.MaxX - r.OX) * r.InvX
		} else {
			t1 = (b.MinX - r.OX) / r.UX
			t2 = (b.MaxX - r.OX) / r.UX
		}
		if r.UX > 0 {
			tMinX, tMaxX, nxEntry = t1, t2, -1
		} else {
			tMinX, tMaxX, nxEntry = t2, t1, 1
		}
	}

	var tMinY, tMaxY, nyEntry float64
	if r.UY == 0 {
		if r.OY < b.MinY || r.OY > b.MaxY {
			return 0, 0, 0, false
		}
		tMinY = math.Inf(-1)
		tMaxY = math.Inf(1)
	} else {
		var t1, t2 float64
		if r.HasInvY {
			t1 = (b.MinY - r.OY) * r.InvY
			t2 = (b.MaxY - r.OY) * r.InvY
		} else {
			t1 = (b.MinY - r.OY) / r.UY
			t2 = (b.MaxY - r.OY) / r.UY
		}
		if r.UY > 0 {
			tMinY, tMaxY, nyEntry = t1, t2, -1
		} else {
			tMinY, tMaxY, nyEntry = t2, t1, 1
		}
	}

	tEnter := max(tMinX, tMinY)
	tExit := min(tMaxX, tMaxY)
	if tExit < 0 || tEnter > tExit || tEnter > r.MaxDist {
		return 0, 0, 0, false
	}
	if tEnter < 0 {
		return 0, 0, 0, true
	}
	if tEnter == 0 {
		tEnter = 0 // normalize -0.0
	}
	if r.UX != 0 && tMinX >= tMinY {
		return tEnter, nxEntry, 0, true
	}
	return tEnter, 0, nyEntry, true
}

// RayAABBInterval returns the entry and exit parameters [tMin, tMax] of r
// against closed box b, clamped so tMin >= 0. Returns ok = false when the ray
// misses b or exceeds maxLimit.
func RayAABBInterval(r Ray, b AABB, maxLimit float64) (tMin, tMax float64, ok bool) {
	if !r.Valid {
		return 0, 0, false
	}
	var tMinX, tMaxX float64
	if r.UX == 0 {
		if r.OX < b.MinX || r.OX > b.MaxX {
			return 0, 0, false
		}
		tMinX = math.Inf(-1)
		tMaxX = math.Inf(1)
	} else {
		var t1, t2 float64
		if r.HasInvX {
			t1 = (b.MinX - r.OX) * r.InvX
			t2 = (b.MaxX - r.OX) * r.InvX
		} else {
			t1 = (b.MinX - r.OX) / r.UX
			t2 = (b.MaxX - r.OX) / r.UX
		}
		if r.UX > 0 {
			tMinX, tMaxX = t1, t2
		} else {
			tMinX, tMaxX = t2, t1
		}
	}

	var tMinY, tMaxY float64
	if r.UY == 0 {
		if r.OY < b.MinY || r.OY > b.MaxY {
			return 0, 0, false
		}
		tMinY = math.Inf(-1)
		tMaxY = math.Inf(1)
	} else {
		var t1, t2 float64
		if r.HasInvY {
			t1 = (b.MinY - r.OY) * r.InvY
			t2 = (b.MaxY - r.OY) * r.InvY
		} else {
			t1 = (b.MinY - r.OY) / r.UY
			t2 = (b.MaxY - r.OY) / r.UY
		}
		if r.UY > 0 {
			tMinY, tMaxY = t1, t2
		} else {
			tMinY, tMaxY = t2, t1
		}
	}

	tEnter := max(tMinX, tMinY)
	tExit := min(tMaxX, tMaxY)
	if tExit < 0 || tEnter > tExit || tEnter > maxLimit {
		return 0, 0, false
	}
	if tEnter < 0 {
		tEnter = 0
	}
	return tEnter, tExit, true
}

// SegmentAABB reports whether the closed line segment from (ax, ay) to (bx, by)
// intersects closed box b. A degenerate segment (a == b) tests closed point
// containment in b. Non-finite endpoints never intersect.
func SegmentAABB(ax, ay, bx, by float64, b AABB) bool {
	if !IsFinite(ax) || !IsFinite(ay) || !IsFinite(bx) || !IsFinite(by) {
		return false
	}
	segMinX, segMaxX := min(ax, bx), max(ax, bx)
	segMinY, segMaxY := min(ay, by), max(ay, by)
	if segMaxX < b.MinX || segMinX > b.MaxX || segMaxY < b.MinY || segMinY > b.MaxY {
		return false
	}
	if ax == bx && ay == by {
		return true
	}

	dx := bx - ax
	dy := by - ay
	if math.IsInf(dx, 0) || math.IsInf(dy, 0) {
		// Scale down extreme coordinates to avoid Inf/Inf -> NaN.
		return segmentAABBScaled(ax, ay, bx, by, b)
	}

	tEnter := 0.0
	tExit := 1.0
	if dx != 0 {
		t1 := (b.MinX - ax) / dx
		t2 := (b.MaxX - ax) / dx
		if t1 > t2 {
			t1, t2 = t2, t1
		}
		if t1 > tEnter {
			tEnter = t1
		}
		if t2 < tExit {
			tExit = t2
		}
		if tEnter > tExit {
			return false
		}
	}
	if dy != 0 {
		t1 := (b.MinY - ay) / dy
		t2 := (b.MaxY - ay) / dy
		if t1 > t2 {
			t1, t2 = t2, t1
		}
		if t1 > tEnter {
			tEnter = t1
		}
		if t2 < tExit {
			tExit = t2
		}
		if tEnter > tExit {
			return false
		}
	}
	return tEnter <= tExit
}

func segmentAABBScaled(ax, ay, bx, by float64, b AABB) bool {
	ax *= 0.5
	ay *= 0.5
	bx *= 0.5
	by *= 0.5
	sb := AABB{MinX: b.MinX * 0.5, MinY: b.MinY * 0.5, MaxX: b.MaxX * 0.5, MaxY: b.MaxY * 0.5}
	dx := bx - ax
	dy := by - ay
	tEnter := 0.0
	tExit := 1.0
	if dx != 0 {
		t1 := (sb.MinX - ax) / dx
		t2 := (sb.MaxX - ax) / dx
		if t1 > t2 {
			t1, t2 = t2, t1
		}
		tEnter = max(tEnter, t1)
		tExit = min(tExit, t2)
		if tEnter > tExit {
			return false
		}
	}
	if dy != 0 {
		t1 := (sb.MinY - ay) / dy
		t2 := (sb.MaxY - ay) / dy
		if t1 > t2 {
			t1, t2 = t2, t1
		}
		tEnter = max(tEnter, t1)
		tExit = min(tExit, t2)
		if tEnter > tExit {
			return false
		}
	}
	return tEnter <= tExit
}

const maxInlinePolyAxes = 16

// PolyAxis stores one normalized edge normal of a convex polygon and the
// polygon's projection interval relative to edge origin (OX, OY).
type PolyAxis struct {
	OX, OY float64
	NX, NY float64
	PMin   float64
	PMax   float64
}

// ConvexPoly is a precomputed 2D convex polygon for exact SAT tests against
// AABBs. Polygons up to 16 vertices keep their axes inline on the stack with
// zero heap allocations; larger polygons reuse a caller-supplied scratch slice.
type ConvexPoly struct {
	Bounds     AABB
	inlineAxes [maxInlinePolyAxes]PolyAxis
	heapAxes   []PolyAxis
	axisCount  int
	scale      float64
	Valid      bool
}

func relDot(x, y, ox, oy, nx, ny float64) float64 {
	var sum float64
	if nx != 0 {
		sum = float64((x - ox) * nx)
	}
	if ny != 0 {
		sum += float64((y - oy) * ny)
	}
	return sum
}

// PrepareConvex builds a ConvexPoly from verts using non-capturing coordinate
// extractor xy. Supports both CW and CCW winding. Rejects polygons with < 3
// vertices, any non-finite coordinate, or zero signed area (collinear /
// degenerate).
func PrepareConvex[P any](verts []P, xy func(P) (float64, float64), scratch *[]PolyAxis) ConvexPoly {
	var p ConvexPoly
	n := len(verts)
	if n < 3 {
		return p
	}
	x0, y0 := xy(verts[0])
	if !IsFinite(x0) || !IsFinite(y0) {
		return p
	}
	minX, maxX := x0, x0
	minY, maxY := y0, y0
	for i := 1; i < n; i++ {
		x, y := xy(verts[i])
		if !IsFinite(x) || !IsFinite(y) {
			return p
		}
		minX = min(minX, x)
		maxX = max(maxX, x)
		minY = min(minY, y)
		maxY = max(maxY, y)
	}
	// Scale by 0.5 before subtracting so spans near +/-MaxFloat64 never overflow.
	halfSpanX := maxX*0.5 - minX*0.5
	halfSpanY := maxY*0.5 - minY*0.5
	maxHalfSpan := max(halfSpanX, halfSpanY)
	if !(maxHalfSpan > 0) || !IsFinite(maxHalfSpan) {
		return p
	}
	// Pick a power-of-10 scale so area2 neither overflows nor underflows.
	areaScale := 1.0
	switch {
	case maxHalfSpan > 1e150:
		areaScale = 1e-200
	case maxHalfSpan > 1e50:
		areaScale = 1e-100
	case maxHalfSpan < 1e-150:
		areaScale = 1e200
	case maxHalfSpan < 1e-50:
		areaScale = 1e100
	}
	sx0 := x0 * areaScale
	sy0 := y0 * areaScale
	area2 := 0.0
	for i := 1; i < n-1; i++ {
		xi, yi := xy(verts[i])
		xj, yj := xy(verts[i+1])
		ax := xi*areaScale - sx0
		ay := yi*areaScale - sy0
		bx := xj*areaScale - sx0
		by := yj*areaScale - sy0
		area2 += float64(ax*by) - float64(ay*bx)
	}
	if area2 == 0 || !IsFinite(area2) {
		return p
	}

	// Pre-scale stored axis origins and projections by 0.25 (exact exponent step)
	// when coordinates are near MaxFloat64 so dot products cannot overflow.
	maxAbs := max(math.Abs(minX), math.Abs(maxX), math.Abs(minY), math.Abs(maxY))
	projScale := 1.0
	if maxAbs > 1e307 {
		projScale = 0.25
	}

	useInline := n <= maxInlinePolyAxes
	var heapAxes []PolyAxis
	if !useInline {
		if scratch != nil {
			heapAxes = (*scratch)[:0]
		} else {
			heapAxes = make([]PolyAxis, 0, n)
		}
	}

	ccw := area2 > 0
	axisCount := 0
	for i := range n {
		xi, yi := xy(verts[i])
		j := i + 1
		if j == n {
			j = 0
		}
		xj, yj := xy(verts[j])
		ex := xj - xi
		ey := yj - yi
		if !IsFinite(ex) || !IsFinite(ey) {
			ex = xj*0.5 - xi*0.5
			ey = yj*0.5 - yi*0.5
		}
		elen := math.Hypot(ex, ey)
		if math.IsInf(elen, 0) {
			ex *= 0.5
			ey *= 0.5
			elen = math.Hypot(ex, ey)
		}
		if !(elen > 0) {
			continue
		}
		var nx, ny float64
		if ccw {
			nx = ey / elen
			ny = -ex / elen
		} else {
			nx = -ey / elen
			ny = ex / elen
		}
		ox := xi * projScale
		oy := yi * projScale
		pMin := 0.0
		pMax := 0.0
		for k := range n {
			xk, yk := xy(verts[k])
			d := relDot(xk*projScale, yk*projScale, ox, oy, nx, ny)
			if d < pMin {
				pMin = d
			}
			if d > pMax {
				pMax = d
			}
		}
		ax := PolyAxis{
			OX:   ox,
			OY:   oy,
			NX:   nx,
			NY:   ny,
			PMin: pMin,
			PMax: pMax,
		}
		if useInline {
			p.inlineAxes[axisCount] = ax
			axisCount++
		} else {
			heapAxes = append(heapAxes, ax)
			axisCount++
		}
	}
	if axisCount == 0 {
		return p
	}
	if !useInline {
		if scratch != nil {
			*scratch = heapAxes[:0]
		}
		p.heapAxes = heapAxes
	}
	p.Bounds = AABB{MinX: minX, MinY: minY, MaxX: maxX, MaxY: maxY}
	p.axisCount = axisCount
	p.scale = projScale
	p.Valid = true
	return p
}

// IntersectsAABB performs an exact 2D Separating Axis Theorem test between
// convex polygon p and closed box b.
func (p *ConvexPoly) IntersectsAABB(b AABB) bool {
	if !p.Valid {
		return false
	}
	if !IntersectsInclusive(p.Bounds, b) {
		return false
	}
	var axes []PolyAxis
	if p.heapAxes != nil {
		axes = p.heapAxes[:p.axisCount]
	} else {
		axes = p.inlineAxes[:p.axisCount]
	}
	s := p.scale
	for i := range axes {
		ax := &axes[i]
		var minCX, maxCX float64
		if ax.NX >= 0 {
			minCX, maxCX = b.MinX, b.MaxX
		} else {
			minCX, maxCX = b.MaxX, b.MinX
		}
		var minCY, maxCY float64
		if ax.NY >= 0 {
			minCY, maxCY = b.MinY, b.MaxY
		} else {
			minCY, maxCY = b.MaxY, b.MinY
		}
		bMin := relDot(minCX*s, minCY*s, ax.OX, ax.OY, ax.NX, ax.NY)
		if !IsFinite(bMin) {
			bMin = relDot(minCX*0.25, minCY*0.25, ax.OX*0.25, ax.OY*0.25, ax.NX, ax.NY)
			if bMin > ax.PMax*0.25 {
				return false
			}
		} else if bMin > ax.PMax {
			return false
		}
		bMax := relDot(maxCX*s, maxCY*s, ax.OX, ax.OY, ax.NX, ax.NY)
		if !IsFinite(bMax) {
			bMax = relDot(maxCX*0.25, maxCY*0.25, ax.OX*0.25, ax.OY*0.25, ax.NX, ax.NY)
			if bMax < ax.PMin*0.25 {
				return false
			}
		} else if bMax < ax.PMin {
			return false
		}
	}
	return true
}

// RayCandidate stores a single ray intersection candidate for sorting.
type RayCandidate struct {
	EntryIdx int32
	T        float64
	NX, NY   float64
	Order    uint64
}

// Precedes reports whether a sorts before b (distance ascending, then insertion
// order ascending).
func (a RayCandidate) Precedes(b RayCandidate) bool {
	return a.T < b.T || (a.T == b.T && a.Order < b.Order)
}

// SortRayCandidates sorts hits in deterministic distance order with insertion
// order tie-breaking.
func SortRayCandidates(hits []RayCandidate) {
	slices.SortFunc(hits, func(a, b RayCandidate) int {
		if c := cmp.Compare(a.T, b.T); c != 0 {
			return c
		}
		return cmp.Compare(a.Order, b.Order)
	})
}

// NearestCandidate stores a single nearest-neighbor candidate.
type NearestCandidate struct {
	Squared float64
	Order   uint64
	Index   int32
}

// Precedes reports whether c sorts before other.
func (c NearestCandidate) Precedes(other NearestCandidate) bool {
	return c.Squared < other.Squared || (c.Squared == other.Squared && c.Order < other.Order)
}

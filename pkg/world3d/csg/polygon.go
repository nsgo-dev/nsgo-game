package csg

import (
	"fmt"
	"math"
	"slices"

	"github.com/nsgo-dev/game/internal/csgpoly"
	"github.com/nsgo-dev/game/pkg/math3d"
)

// PolygonMode selects how a 2D polygon is extruded into a 3D Solid.
type PolygonMode int

const (
	// PolygonDepth extrudes the 2D polygon straight along Z from -Depth/2 to +Depth/2.
	PolygonDepth PolygonMode = iota
	// PolygonSpin revolves the 2D polygon around the Y axis by SpinDegrees in SpinSides steps.
	PolygonSpin
	// PolygonPath sweeps the 2D polygon along Path at Interval arc-length spacing.
	PolygonPath
)

// ParsePolygonMode parses a scene-file polygon extrusion mode ("depth", "spin", "path").
// An empty string defaults to PolygonDepth.
func ParsePolygonMode(s string) (PolygonMode, error) {
	switch s {
	case "", "depth":
		return PolygonDepth, nil
	case "spin":
		return PolygonSpin, nil
	case "path":
		return PolygonPath, nil
	default:
		return 0, fmt.Errorf("%w: unknown polygon mode %q", ErrInvalidInput, s)
	}
}

// PathRotation controls how a 2D polygon cross-section rotates along a Path.
type PathRotation int

const (
	// PathRotationPath aligns the cross-section with the curve's smooth
	// Rotation-Minimizing Frame (local +X -> Right, local +Y -> Up, sweep along Tangent).
	PathRotationPath PathRotation = iota
	// PathRotationPolygon keeps the cross-section in its fixed local XY
	// orientation while translating along the path.
	PathRotationPolygon
	// PathRotationPathFollow aligns the cross-section with the curve tangent
	// while keeping local +Y as close to world +Y as possible (ideal for roads).
	PathRotationPathFollow
)

// ParsePathRotation parses a scene-file polygon path rotation mode
// ("polygon", "path", "pathFollow"). An empty string defaults to PathRotationPath.
func ParsePathRotation(s string) (PathRotation, error) {
	switch s {
	case "", "path":
		return PathRotationPath, nil
	case "polygon":
		return PathRotationPolygon, nil
	case "pathFollow":
		return PathRotationPathFollow, nil
	default:
		return 0, fmt.Errorf("%w: unknown path rotation %q", ErrInvalidInput, s)
	}
}

const (
	defaultSpinSides = 16
	maxSpinSides     = 256
	defaultPathSteps = 16
	maxPathSteps     = 512
)

// Polygon describes a 2D cross-section polygon extruded by depth, spun around Y,
// or swept along a 3D curve into a closed Solid.
type Polygon struct {
	// Points are the 2D XY vertices of a simple closed polygon (at least 3 points).
	Points []math3d.Vec2
	// Holes are inner outlines cut out of the cross-section: each a simple closed polygon strictly inside Points that does not cross, touch or contain another hole. Every extrusion mode builds a wall around each hole and cuts it out of the caps.
	Holes [][]math3d.Vec2
	// Mode selects Depth, Spin, or Path extrusion (default PolygonDepth).
	Mode PolygonMode
	// Depth is the extrusion distance along Z for PolygonDepth.
	Depth float32
	// SpinDegrees is the revolution angle in degrees for PolygonSpin, in (0, 360] (0 defaults to 360).
	SpinDegrees float32
	// SpinSides is the number of revolution steps for PolygonSpin (0 defaults to 16).
	SpinSides int
	// Path is the 3D curve for PolygonPath.
	Path math3d.Curve3D
	// Interval is the arc-length spacing between cross-sections for PolygonPath (<= 0 picks a default).
	Interval float32
	// Rotation controls cross-section orientation along Path (default PathRotationPath).
	Rotation PathRotation
	// Joined connects the last cross-section back to the first without end caps for PolygonPath.
	Joined bool
}

// Build constructs a closed Solid from p.
func (p Polygon) Build() (*Solid, error) {
	pts, holes, err := normalizePolygon(p.Points, p.Holes, p.Mode)
	if err != nil {
		return nil, err
	}
	all, tris, err := triangulateWithHoles(pts, holes)
	if err != nil {
		return nil, err
	}
	loops := append([][]v2{pts}, holes...)
	switch p.Mode {
	case PolygonDepth:
		return extrudeDepth(all, loops, tris, p.Depth)
	case PolygonSpin:
		return extrudeSpin(all, loops, tris, p.SpinDegrees, p.SpinSides)
	case PolygonPath:
		return extrudePath(all, loops, tris, p.Path, p.Interval, p.Rotation, p.Joined)
	default:
		return nil, fmt.Errorf("%w: unsupported polygon mode %d", ErrInvalidInput, int(p.Mode))
	}
}

// ValidatePolygon checks that points form an outline Polygon.Build accepts for mode: a simple polygon of 3 to 2048 finite points with non-zero area that does not cross or touch itself, and for PolygonSpin every point at X >= 0 with at least one at X > 0. It does not build the solid, so it does not check the parameters other than the outline. An error about one point is a *PolygonPointError naming it; every error wraps ErrInvalidInput, or ErrComplexityLimit for too many points.
func ValidatePolygon(points []math3d.Vec2, mode PolygonMode) error {
	_, _, err := normalizePolygon(points, nil, mode)
	return err
}

// ValidatePolygonHoles checks that points and holes form a cross-section Polygon.Build accepts for mode: points as ValidatePolygon checks them, and holes by the rules Polygon.Holes lists, with points and every hole together at most 2048 points. An error about the outline is what ValidatePolygon returns; an error about one hole, or one point in it, is a *PolygonHoleError naming it; every error wraps ErrInvalidInput, or ErrComplexityLimit for too many points.
func ValidatePolygonHoles(points []math3d.Vec2, holes [][]math3d.Vec2, mode PolygonMode) error {
	_, _, err := normalizePolygon(points, holes, mode)
	return err
}

// PolygonHoleError reports the hole at Hole, or its point at Index, that breaks a Polygon rule. It wraps ErrInvalidInput.
type PolygonHoleError struct {
	// Hole is the hole's index in Polygon.Holes.
	Hole int
	// Index is the point's index in Polygon.Holes[Hole], or -1 when the rule is about the hole as a whole.
	Index int
	// Reason describes the broken rule.
	Reason string
}

// Error returns the error's message.
func (e *PolygonHoleError) Error() string {
	return fmt.Sprintf("%s: hole %d: %s", ErrInvalidInput.Error(), e.Hole, e.Reason)
}

// Unwrap returns ErrInvalidInput.
func (e *PolygonHoleError) Unwrap() error { return ErrInvalidInput }

// PolygonPointError reports the outline point at Index that breaks a Polygon rule. It wraps ErrInvalidInput.
type PolygonPointError struct {
	// Index is the point's index in Polygon.Points.
	Index int
	// Reason describes the broken rule.
	Reason string
}

// Error returns the error's message.
func (e *PolygonPointError) Error() string { return ErrInvalidInput.Error() + ": " + e.Reason }

// Unwrap returns ErrInvalidInput.
func (e *PolygonPointError) Unwrap() error { return ErrInvalidInput }

// polygonError turns a broken csgpoly rule into this package's error.
func polygonError(e *csgpoly.Error) error {
	switch {
	case e.TooComplex:
		return fmt.Errorf("%w: %s", ErrComplexityLimit, e.Reason)
	case e.Index >= 0:
		return &PolygonPointError{Index: e.Index, Reason: e.Reason}
	default:
		return fmt.Errorf("%w: %s", ErrInvalidInput, e.Reason)
	}
}

// normalizePolygon validates the outline in and its holes for mode with the rules in internal/csgpoly, which sceneformat also applies, deduplicates consecutive points and returns the outline counter-clockwise and each hole clockwise in the XY plane.
func normalizePolygon(in []math3d.Vec2, holes [][]math3d.Vec2, mode PolygonMode) ([]v2, [][]v2, error) {
	outline := toCSGPolyPoints(in)
	norm, perr := csgpoly.Normalize(outline)
	if perr != nil {
		return nil, nil, polygonError(perr)
	}
	if mode == PolygonSpin {
		if perr := csgpoly.CheckSpin(outline); perr != nil {
			return nil, nil, polygonError(perr)
		}
	}
	pts := make([]v2, len(norm))
	for i, p := range norm {
		pts[i] = v2{p.X, p.Y}
	}
	if len(holes) == 0 {
		return pts, nil, nil
	}
	holePts := make([][]csgpoly.Point, len(holes))
	for h, ring := range holes {
		holePts[h] = toCSGPolyPoints(ring)
	}
	normHoles, h, perr := csgpoly.NormalizeHoles(norm, holePts)
	switch {
	case perr == nil:
	case perr.TooComplex:
		return nil, nil, fmt.Errorf("%w: %s", ErrComplexityLimit, perr.Reason)
	case h < 0:
		return nil, nil, fmt.Errorf("%w: %s", ErrInvalidInput, perr.Reason)
	default:
		return nil, nil, &PolygonHoleError{Hole: h, Index: perr.Index, Reason: perr.Reason}
	}
	out := make([][]v2, len(normHoles))
	for h, ring := range normHoles {
		out[h] = make([]v2, len(ring))
		for i, p := range ring {
			// csgpoly returns holes counter-clockwise; a hole loop runs clockwise so the solid stays on its left.
			out[h][len(ring)-1-i] = v2{p.X, p.Y}
		}
	}
	return pts, out, nil
}

func toCSGPolyPoints(in []math3d.Vec2) []csgpoly.Point {
	out := make([]csgpoly.Point, len(in))
	for i, p := range in {
		out[i] = csgpoly.Point{X: float64(p.X), Y: float64(p.Y)}
	}
	return out
}

func cross2D(a, b, c v2) float64 {
	return (b.x-a.x)*(c.y-a.y) - (b.y-a.y)*(c.x-a.x)
}

func pointInTri2D(p, a, b, c v2) bool {
	const eps = -1e-9
	return cross2D(a, b, p) >= eps && cross2D(b, c, p) >= eps && cross2D(c, a, p) >= eps
}

// triangulate2D triangulates a simple CCW 2D polygon using ear clipping.
func triangulate2D(pts []v2) ([][3]int, error) {
	n := len(pts)
	if n < 3 {
		return nil, fmt.Errorf("%w: cannot triangulate fewer than 3 points", ErrInvalidInput)
	}
	if n == 3 {
		return [][3]int{{0, 1, 2}}, nil
	}
	idx := make([]int, n)
	for i := range n {
		idx[i] = i
	}
	return earClip(pts, idx)
}

// earClip triangulates the simple CCW polygon that visits pts in the order idx. An index may appear more than once, as where a bridge joins a hole to the outline; a vertex is never tested against a triangle that uses its own index.
func earClip(pts []v2, idx []int) ([][3]int, error) {
	n := len(idx)
	tris := make([][3]int, 0, n-2)
	maxIter := n * n
	for len(idx) > 3 && maxIter > 0 {
		maxIter--
		earFound := false
		m := len(idx)
		for i := range m {
			ia := idx[(i+m-1)%m]
			ib := idx[i]
			ic := idx[(i+1)%m]
			a, b, c := pts[ia], pts[ib], pts[ic]
			if cross2D(a, b, c) <= 1e-10 {
				continue
			}
			contains := false
			for j := range m {
				ij := idx[j]
				if ij == ia || ij == ib || ij == ic {
					continue
				}
				if pointInTri2D(pts[ij], a, b, c) {
					contains = true
					break
				}
			}
			if contains {
				continue
			}
			tris = append(tris, [3]int{ia, ib, ic})
			idx = slices.Delete(idx, i, i+1)
			earFound = true
			break
		}
		if !earFound {
			// Handle collinear boundary vertices cleanly before failing.
			collinear := false
			for i := range m {
				ia := idx[(i+m-1)%m]
				ib := idx[i]
				ic := idx[(i+1)%m]
				if math.Abs(cross2D(pts[ia], pts[ib], pts[ic])) <= 1e-10 {
					idx = slices.Delete(idx, i, i+1)
					collinear = true
					break
				}
			}
			if !collinear {
				return nil, fmt.Errorf("%w: polygon cannot be triangulated (possibly self-intersecting)", ErrInvalidInput)
			}
		}
	}
	if len(idx) == 3 {
		if cross2D(pts[idx[0]], pts[idx[1]], pts[idx[2]]) > 1e-12 {
			tris = append(tris, [3]int{idx[0], idx[1], idx[2]})
		}
	}
	if len(tris) == 0 {
		return nil, fmt.Errorf("%w: polygon produced no triangles", ErrInvalidInput)
	}
	return tris, nil
}

func polygonUVBounds(pts []v2) (minX, minY, invW, invH float64) {
	minX, maxX := pts[0].x, pts[0].x
	minY, maxY := pts[0].y, pts[0].y
	for _, p := range pts[1:] {
		minX, maxX = min(minX, p.x), max(maxX, p.x)
		minY, maxY = min(minY, p.y), max(maxY, p.y)
	}
	w, h := maxX-minX, maxY-minY
	if w > 1e-9 {
		invW = 1.0 / w
	}
	if h > 1e-9 {
		invH = 1.0 / h
	}
	return minX, minY, invW, invH
}

func perimeterCoords(pts []v2) []float64 {
	u := make([]float64, len(pts)+1)
	var acc float64
	for i := range pts {
		j := (i + 1) % len(pts)
		acc += math.Hypot(pts[j].x-pts[i].x, pts[j].y-pts[i].y)
		u[i+1] = acc
	}
	if acc > 1e-9 {
		for i := range u {
			u[i] /= acc
		}
	}
	return u
}

func extrudeDepth(all []v2, loops [][]v2, tris [][3]int, depth float32) (*Solid, error) {
	if !isFinite32(depth) || depth <= 0 {
		return nil, fmt.Errorf("%w: polygon depth %v must be finite and positive", ErrInvalidInput, depth)
	}
	h := float64(depth) * 0.5
	minX, minY, invW, invH := polygonUVBounds(loops[0])
	polys := make([]*poly, 0, len(tris)*2+len(all)*2)

	capUV := func(p v2) v2 { return v2{(p.x - minX) * invW, (p.y - minY) * invH} }

	// Front (+Z) and back (-Z) caps.
	frontN := v3{0, 0, 1}
	backN := v3{0, 0, -1}
	for _, t := range tris {
		a, b, c := all[t[0]], all[t[1]], all[t[2]]
		if p, ok := newPoly([]vertex{
			{pos: v3{a.x, a.y, h}, nrm: frontN, uv: capUV(a)},
			{pos: v3{b.x, b.y, h}, nrm: frontN, uv: capUV(b)},
			{pos: v3{c.x, c.y, h}, nrm: frontN, uv: capUV(c)},
		}, 0); ok {
			polys = append(polys, p)
		}
		if p, ok := newPoly([]vertex{
			{pos: v3{a.x, a.y, -h}, nrm: backN, uv: capUV(a)},
			{pos: v3{c.x, c.y, -h}, nrm: backN, uv: capUV(c)},
			{pos: v3{b.x, b.y, -h}, nrm: backN, uv: capUV(b)},
		}, 0); ok {
			polys = append(polys, p)
		}
	}

	// Side walls, around the outline and every hole.
	for _, pts := range loops {
		perim := perimeterCoords(pts)
		for i := range pts {
			j := (i + 1) % len(pts)
			pi, pj := pts[i], pts[j]
			nrm, ok := (v3{pj.y - pi.y, -(pj.x - pi.x), 0}).norm()
			if !ok {
				continue
			}
			v0 := vertex{pos: v3{pi.x, pi.y, h}, nrm: nrm, uv: v2{perim[i], 0}}
			v1 := vertex{pos: v3{pi.x, pi.y, -h}, nrm: nrm, uv: v2{perim[i], 1}}
			v2v := vertex{pos: v3{pj.x, pj.y, -h}, nrm: nrm, uv: v2{perim[i+1], 1}}
			v3v := vertex{pos: v3{pj.x, pj.y, h}, nrm: nrm, uv: v2{perim[i+1], 0}}
			if p, ok := newPoly([]vertex{v0, v1, v2v, v3v}, 0); ok {
				polys = append(polys, p)
			}
		}
	}
	return &Solid{polys: polys}, nil
}

func extrudeSpin(all []v2, loops [][]v2, tris [][3]int, spinDegrees float32, spinSides int) (*Solid, error) {
	deg := float64(spinDegrees)
	if deg == 0 {
		deg = 360
	}
	if !isFinite64(deg) || deg <= 0 || deg > 360 {
		return nil, fmt.Errorf("%w: polygon spinDegrees %v must be in (0, 360]", ErrInvalidInput, spinDegrees)
	}
	// normalizePolygon has checked that the profile stays on one side of the Y spin axis (x >= 0), which keeps the revolved solid from intersecting itself.

	sides := spinSides
	if sides <= 0 {
		sides = defaultSpinSides
	}
	if sides < 3 {
		sides = 3
	}
	if sides > maxSpinSides {
		sides = maxSpinSides
	}

	full := deg >= 360.0-1e-4
	radTotal := deg * math.Pi / 180.0
	if full {
		radTotal = 2.0 * math.Pi
	}

	minX, minY, invW, invH := polygonUVBounds(loops[0])
	capUV := func(p v2) v2 { return v2{(p.x - minX) * invW, (p.y - minY) * invH} }

	ringPoint := func(p v2, step int) v3 {
		if full && step == sides {
			step = 0
		}
		x := p.x
		if x < csgpoly.AxisTolerance {
			x = 0
		}
		theta := radTotal * float64(step) / float64(sides)
		return v3{x * math.Cos(theta), p.y, -x * math.Sin(theta)}
	}
	rotVec := func(v v3, step int) v3 {
		if full && step == sides {
			step = 0
		}
		theta := radTotal * float64(step) / float64(sides)
		c, s := math.Cos(theta), math.Sin(theta)
		return v3{v.x*c + v.z*s, v.y, -v.x*s + v.z*c}
	}

	perims := loopPerimeters(loops)
	estPolys := sides*len(all)*2 + len(tris)*2
	if estPolys > maxPolygonBudget {
		return nil, ErrComplexityLimit
	}
	polys := make([]*poly, 0, estPolys)

	for s := range sides {
		v0t := float64(s) / float64(sides)
		v1t := float64(s+1) / float64(sides)
		for l, pts := range loops {
			perim := perims[l]
			for i := range pts {
				j := (i + 1) % len(pts)
				pi, pj := pts[i], pts[j]
				edgeN, ok := (v3{pj.y - pi.y, -(pj.x - pi.x), 0}).norm()
				if !ok {
					continue
				}
				n0 := rotVec(edgeN, s)
				n1 := rotVec(edgeN, s+1)

				p0 := ringPoint(pi, s)
				p1 := ringPoint(pi, s+1)
				p2 := ringPoint(pj, s+1)
				p3 := ringPoint(pj, s)

				va := vertex{pos: p0, nrm: n0, uv: v2{perim[i], v0t}}
				vb := vertex{pos: p1, nrm: n1, uv: v2{perim[i], v1t}}
				vc := vertex{pos: p2, nrm: n1, uv: v2{perim[i+1], v1t}}
				vd := vertex{pos: p3, nrm: n0, uv: v2{perim[i+1], v0t}}

				// Emit non-degenerate triangles (handles vertices lying directly on the Y axis cleanly).
				if p, ok := newPoly([]vertex{va, vb, vc}, 0); ok {
					polys = append(polys, p)
				}
				if p, ok := newPoly([]vertex{va, vc, vd}, 0); ok {
					polys = append(polys, p)
				}
			}
		}
	}

	if !full {
		startN := v3{0, 0, 1}
		endN := rotVec(v3{0, 0, -1}, sides)
		for _, t := range tris {
			a, b, c := all[t[0]], all[t[1]], all[t[2]]
			if p, ok := newPoly([]vertex{
				{pos: ringPoint(a, 0), nrm: startN, uv: capUV(a)},
				{pos: ringPoint(b, 0), nrm: startN, uv: capUV(b)},
				{pos: ringPoint(c, 0), nrm: startN, uv: capUV(c)},
			}, 0); ok {
				polys = append(polys, p)
			}
			if p, ok := newPoly([]vertex{
				{pos: ringPoint(a, sides), nrm: endN, uv: capUV(a)},
				{pos: ringPoint(c, sides), nrm: endN, uv: capUV(c)},
				{pos: ringPoint(b, sides), nrm: endN, uv: capUV(b)},
			}, 0); ok {
				polys = append(polys, p)
			}
		}
	}

	return &Solid{polys: polys}, nil
}

type sweepFrame struct {
	pos   v3
	right v3
	up    v3
	tan   v3
	dist  float64
}

func extrudePath(all []v2, loops [][]v2, tris [][3]int, curve math3d.Curve3D, interval float32, rotation PathRotation, joined bool) (*Solid, error) {
	if curve == nil {
		return nil, fmt.Errorf("%w: polygon path mode requires a non-nil Path", ErrInvalidInput)
	}
	if !isFinite32(interval) || interval < 0 {
		return nil, fmt.Errorf("%w: polygon path interval %v must be finite and non-negative", ErrInvalidInput, interval)
	}
	length := float64(curve.Length())
	if !isFinite64(length) || length <= 1e-6 {
		return nil, fmt.Errorf("%w: polygon path length %v must be positive", ErrInvalidInput, length)
	}

	steps := defaultPathSteps
	if interval > 0 {
		raw := math.Round(length / float64(interval))
		if !isFinite64(raw) || raw > float64(maxPathSteps) {
			steps = maxPathSteps
		} else if raw < 1 {
			steps = 1
		} else {
			steps = int(raw)
		}
	}
	if joined && steps < 3 {
		steps = 3
	}
	if steps > maxPathSteps {
		steps = maxPathSteps
	}
	if rotation != PathRotationPath && rotation != PathRotationPolygon && rotation != PathRotationPathFollow {
		return nil, fmt.Errorf("%w: unsupported path rotation %d", ErrInvalidInput, int(rotation))
	}

	frames := make([]sweepFrame, steps+1)
	var prevRight v3
	hasPrevRight := false
	worldUp := v3{0, 1, 0}

	for k := 0; k <= steps; k++ {
		dist := length * float64(k) / float64(steps)
		if joined && k == steps {
			frames[k] = frames[0]
			frames[k].dist = length
			break
		}
		var pos, right, up, tan v3
		switch rotation {
		case PathRotationPolygon:
			pos = v3From32(curve.PointAtDistance(float32(dist)))
			tan32 := curve.TangentAtDistance(float32(dist))
			if t, ok := v3From32(tan32).norm(); ok {
				tan = t
			} else {
				tan = v3{0, 0, -1}
			}
			right = v3{1, 0, 0}
			up = v3{0, 1, 0}
		case PathRotationPathFollow:
			pos = v3From32(curve.PointAtDistance(float32(dist)))
			tan32 := curve.TangentAtDistance(float32(dist))
			t, ok := v3From32(tan32).norm()
			if !ok {
				t = v3{0, 0, -1}
			}
			tan = t
			r, okR := tan.cross(worldUp).norm()
			if !okR {
				if hasPrevRight {
					r = prevRight
				} else {
					r = v3{1, 0, 0}
				}
			}
			right = r
			hasPrevRight = true
			prevRight = right
			u, okU := right.cross(tan).norm()
			if !okU {
				u = worldUp
			}
			up = u
		case PathRotationPath:
			f := curve.FrameAtDistance(float32(dist))
			pos = v3From32(f.Position)
			right = v3From32(f.Right)
			up = v3From32(f.Up)
			tan = v3From32(f.Tangent)
			if r, ok := right.norm(); ok {
				right = r
			} else {
				right = v3{1, 0, 0}
			}
			if u, ok := up.norm(); ok {
				up = u
			} else {
				up = v3{0, 1, 0}
			}
			if t, ok := tan.norm(); ok {
				tan = t
			} else {
				tan = v3{0, 0, -1}
			}
		}
		if !pos.finite() {
			return nil, fmt.Errorf("%w: polygon path produced non-finite position at step %d", ErrInvalidInput, k)
		}
		frames[k] = sweepFrame{pos: pos, right: right, up: up, tan: tan, dist: dist}
	}

	// For PathRotationPolygon, check if the curve moves predominantly along +Z
	// (same side as right × up) rather than -Z, and flip winding so outward normals stay outward.
	flipWinding := false
	if rotation == PathRotationPolygon {
		var dotSum float64
		for k := range steps {
			seg := frames[k+1].pos.sub(frames[k].pos)
			dotSum += seg.dot(frames[k].right.cross(frames[k].up))
		}
		if dotSum > 0 {
			flipWinding = true
		}
	}

	minX, minY, invW, invH := polygonUVBounds(loops[0])
	capUV := func(p v2) v2 { return v2{(p.x - minX) * invW, (p.y - minY) * invH} }
	mapPoint := func(p v2, f sweepFrame) v3 {
		return f.pos.add(f.right.scale(p.x)).add(f.up.scale(p.y))
	}

	perims := loopPerimeters(loops)
	estPolys := steps*len(all)*2 + len(tris)*2
	if estPolys > maxPolygonBudget {
		return nil, ErrComplexityLimit
	}
	polys := make([]*poly, 0, estPolys)

	for k := range steps {
		f0 := frames[k]
		f1 := frames[k+1]
		v0t := f0.dist / length
		v1t := f1.dist / length
		for l, pts := range loops {
			perim := perims[l]
			for i := range pts {
				j := (i + 1) % len(pts)
				pi, pj := pts[i], pts[j]
				dx, dy := pj.x-pi.x, pj.y-pi.y
				n0, ok0 := f0.right.scale(dy).add(f0.up.scale(-dx)).norm()
				n1, ok1 := f1.right.scale(dy).add(f1.up.scale(-dx)).norm()
				if !ok0 || !ok1 {
					continue
				}
				if flipWinding {
					n0 = n0.neg()
					n1 = n1.neg()
				}
				va := vertex{pos: mapPoint(pi, f0), nrm: n0, uv: v2{perim[i], v0t}}
				vb := vertex{pos: mapPoint(pi, f1), nrm: n1, uv: v2{perim[i], v1t}}
				vc := vertex{pos: mapPoint(pj, f1), nrm: n1, uv: v2{perim[i+1], v1t}}
				vd := vertex{pos: mapPoint(pj, f0), nrm: n0, uv: v2{perim[i+1], v0t}}
				if flipWinding {
					if p, ok := newPoly([]vertex{va, vc, vb}, 0); ok {
						polys = append(polys, p)
					}
					if p, ok := newPoly([]vertex{va, vd, vc}, 0); ok {
						polys = append(polys, p)
					}
				} else {
					if p, ok := newPoly([]vertex{va, vb, vc}, 0); ok {
						polys = append(polys, p)
					}
					if p, ok := newPoly([]vertex{va, vc, vd}, 0); ok {
						polys = append(polys, p)
					}
				}
			}
		}
	}

	if !joined {
		fStart := frames[0]
		fEnd := frames[steps]
		startN := fStart.right.cross(fStart.up)
		if nn, ok := startN.norm(); ok {
			startN = nn
		}
		endN := fEnd.right.cross(fEnd.up).neg()
		if nn, ok := endN.norm(); ok {
			endN = nn
		}
		if flipWinding {
			startN = startN.neg()
			endN = endN.neg()
		}
		for _, t := range tris {
			a, b, c := all[t[0]], all[t[1]], all[t[2]]
			sa := vertex{pos: mapPoint(a, fStart), nrm: startN, uv: capUV(a)}
			sb := vertex{pos: mapPoint(b, fStart), nrm: startN, uv: capUV(b)}
			sc := vertex{pos: mapPoint(c, fStart), nrm: startN, uv: capUV(c)}
			ea := vertex{pos: mapPoint(a, fEnd), nrm: endN, uv: capUV(a)}
			eb := vertex{pos: mapPoint(b, fEnd), nrm: endN, uv: capUV(b)}
			ec := vertex{pos: mapPoint(c, fEnd), nrm: endN, uv: capUV(c)}
			if flipWinding {
				if p, ok := newPoly([]vertex{sa, sc, sb}, 0); ok {
					polys = append(polys, p)
				}
				if p, ok := newPoly([]vertex{ea, eb, ec}, 0); ok {
					polys = append(polys, p)
				}
			} else {
				if p, ok := newPoly([]vertex{sa, sb, sc}, 0); ok {
					polys = append(polys, p)
				}
				if p, ok := newPoly([]vertex{ea, ec, eb}, 0); ok {
					polys = append(polys, p)
				}
			}
		}
	}

	return &Solid{polys: polys}, nil
}

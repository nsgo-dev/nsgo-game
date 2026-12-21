package csg

import (
	"fmt"
	"math"
	"slices"

	"github.com/nsgo-dev/nsgo-game/internal/csgpoly"
	"github.com/nsgo-dev/nsgo-game/pkg/math2d"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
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
	// Holes are optional inner 2D XY outlines cut out of the polygon. Each hole must be a simple polygon with non-zero area lying strictly inside Points without touching or crossing Points or another hole, and no hole may enclose another.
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
	// BevelThickness is the axial bevel extension along +Z and -Z on each cap for PolygonDepth.
	// Both BevelThickness and BevelSize must be positive to enable beveling; zero disables beveling.
	BevelThickness float32
	// BevelSize is the radial XY bevel expansion from the cap outline to the straight side wall for PolygonDepth.
	BevelSize float32
	// BevelSegments is the number of bevel steps per cap for PolygonDepth (0 defaults to 4, clamped to 8; 1 gives a flat chamfer).
	BevelSegments int
	// BevelOffset shifts the starting XY offset of the beveled cap outline (negative insets the cap, positive expands it).
	BevelOffset float32
}

// Tube describes a round cross-section swept along a 3D curve into a closed Solid: a pipe, cable or rope. It sweeps a regular polygon of Segments sides with the same frames as Polygon in PolygonPath mode, but gives each side vertex the radial normal of its frame, so the side is smooth-shaded instead of faceted.
type Tube struct {
	// Path is the 3D curve the tube follows.
	Path math3d.Curve3D
	// Radius is the cross-section's radius; must be finite and positive.
	Radius float32
	// Segments is the number of sides around the circumference (<= 0 picks 24, clamped to [3, 128]).
	Segments int
	// Interval is the arc-length spacing between cross-sections (<= 0 picks a default).
	Interval float32
	// Rotation controls the cross-section's orientation along Path (default PathRotationPath).
	Rotation PathRotation
	// Joined connects the last cross-section back to the first without end caps.
	Joined bool
}

// Build constructs a closed Solid from t: the side, plus a flat disc cap at each end unless Joined. The side's U runs around the circumference in [0, 1] and its V along the arc length in [0, 1].
func (t Tube) Build() (*Solid, error) {
	if !isFinite32(t.Radius) || t.Radius <= 0 {
		return nil, fmt.Errorf("%w: tube radius %v must be finite and positive", ErrInvalidInput, t.Radius)
	}
	seg := clampSegments(t.Segments, defaultRoundSegments)
	ring := make([]math3d.Vec2, seg)
	for i := range seg {
		a := 2 * math.Pi * float64(i) / float64(seg)
		ring[i] = math3d.Vec2{X: t.Radius * float32(math.Cos(a)), Y: t.Radius * float32(math.Sin(a))}
	}
	pts, _, err := normalizePolygon(ring, nil, PolygonPath)
	if err != nil {
		return nil, err
	}
	tris, err := triangulate2D(pts)
	if err != nil {
		return nil, err
	}
	// The ring is centred on the origin, so each point's direction is its radial normal in the cross-section's plane.
	radial := make([]v2, len(pts))
	for i, p := range pts {
		l := math.Hypot(p.x, p.y)
		radial[i] = v2{p.x / l, p.y / l}
	}
	return extrudePath(pts, [][]v2{pts}, tris, t.Path, t.Interval, t.Rotation, t.Joined, radial)
}

// PolygonFromShape returns a Polygon populated with the outer contour and holes
// sampled from shape at divisions subdivisions per curve segment. Set extrusion
// fields (Mode, Depth, SpinDegrees, Path, etc.) on the returned Polygon before
// calling Build.
func PolygonFromShape(shape *math2d.Shape2D, divisions int) Polygon {
	if shape == nil {
		return Polygon{}
	}
	outer, holes := shape.ExtractPoints(divisions)
	pts := make([]math3d.Vec2, len(outer))
	for i, p := range outer {
		pts[i] = math3d.Vec2{X: p.X, Y: p.Y}
	}
	var csgHoles [][]math3d.Vec2
	if len(holes) > 0 {
		csgHoles = make([][]math3d.Vec2, len(holes))
		for h, ring := range holes {
			hr := make([]math3d.Vec2, len(ring))
			for i, p := range ring {
				hr[i] = math3d.Vec2{X: p.X, Y: p.Y}
			}
			csgHoles[h] = hr
		}
	}
	return Polygon{Points: pts, Holes: csgHoles}
}

// Build constructs a closed Solid from p.
func (p Polygon) Build() (*Solid, error) {
	outline, holes, err := normalizePolygon(p.Points, p.Holes, p.Mode)
	if err != nil {
		return nil, err
	}
	spec, hasBevel, err := parseBevel(p.BevelThickness, p.BevelSize, p.BevelOffset, p.BevelSegments, "polygon")
	if err != nil {
		return nil, err
	}
	if hasBevel && p.Mode != PolygonDepth {
		return nil, fmt.Errorf("%w: polygon bevel is only supported in PolygonDepth mode", ErrInvalidInput)
	}
	if p.Mode == PolygonDepth && hasBevel {
		return extrudeDepthBeveled(outline, holes, p.Depth, spec)
	}
	var (
		capPts []v2
		tris   [][3]int
		loops  [][]v2
	)
	if len(holes) == 0 {
		tris, err = triangulate2D(outline)
		if err != nil {
			return nil, err
		}
		capPts = outline
		loops = [][]v2{outline}
	} else {
		capPts, tris, err = triangulateWithHoles(outline, holes)
		if err != nil {
			return nil, err
		}
		loops = make([][]v2, 1+len(holes))
		loops[0] = outline
		copy(loops[1:], holes)
	}
	switch p.Mode {
	case PolygonDepth:
		return extrudeDepth(capPts, loops, tris, p.Depth)
	case PolygonSpin:
		return extrudeSpin(capPts, loops, tris, p.SpinDegrees, p.SpinSides)
	case PolygonPath:
		return extrudePath(capPts, loops, tris, p.Path, p.Interval, p.Rotation, p.Joined, nil)
	default:
		return nil, fmt.Errorf("%w: unsupported polygon mode %d", ErrInvalidInput, int(p.Mode))
	}
}

// ValidatePolygon checks that points form an outline Polygon.Build accepts for mode: a simple polygon of 3 to 2048 finite points with non-zero area that does not cross or touch itself, and for PolygonSpin every point at X >= 0 with at least one at X > 0. It does not build the solid, so it does not check the parameters other than the outline. An error about one point is a *PolygonPointError naming it; every error wraps ErrInvalidInput, or ErrComplexityLimit for too many points.
func ValidatePolygon(points []math3d.Vec2, mode PolygonMode) error {
	return ValidatePolygonHoles(points, nil, mode)
}

// ValidatePolygonHoles checks that points and holes form an outline and inner outlines Polygon.Build accepts for mode: the outline and each hole are simple polygons with non-zero area, total points across outline and holes do not exceed 2048, every hole lies strictly inside the outline without touching or crossing the outline or another hole, no hole encloses another, and for PolygonSpin every outline point has X >= 0 with at least one at X > 0. An error about one point is a *PolygonPointError naming its Hole (-1 for the outline) and Index; every error wraps ErrInvalidInput, or ErrComplexityLimit for too many points.
func ValidatePolygonHoles(points []math3d.Vec2, holes [][]math3d.Vec2, mode PolygonMode) error {
	_, _, err := normalizePolygon(points, holes, mode)
	return err
}

// PolygonPointError reports the outline or hole point at Index that breaks a Polygon rule. It wraps ErrInvalidInput.
type PolygonPointError struct {
	// Hole is the hole index in Polygon.Holes, or -1 when the point is in Polygon.Points.
	Hole int
	// Index is the point's index in Polygon.Points (when Hole < 0) or Polygon.Holes[Hole].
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
		return &PolygonPointError{Hole: e.Hole, Index: e.Index, Reason: e.Reason}
	default:
		return fmt.Errorf("%w: %s", ErrInvalidInput, e.Reason)
	}
}

// normalizePolygon validates the outline and optional holes for mode with the rules in internal/csgpoly, which sceneformat also applies, deduplicates consecutive points and returns the outline counter-clockwise and each hole clockwise in the XY plane.
func normalizePolygon(in []math3d.Vec2, inHoles [][]math3d.Vec2, mode PolygonMode) ([]v2, [][]v2, error) {
	outline := make([]csgpoly.Point, len(in))
	for i, p := range in {
		outline[i] = csgpoly.Point{X: float64(p.X), Y: float64(p.Y)}
	}
	var holes [][]csgpoly.Point
	if len(inHoles) > 0 {
		holes = make([][]csgpoly.Point, len(inHoles))
		for h, ring := range inHoles {
			pts := make([]csgpoly.Point, len(ring))
			for i, p := range ring {
				pts[i] = csgpoly.Point{X: float64(p.X), Y: float64(p.Y)}
			}
			holes[h] = pts
		}
	}
	normOutline, normHoles, perr := csgpoly.NormalizeWithHoles(outline, holes)
	if perr != nil {
		return nil, nil, polygonError(perr)
	}
	if mode == PolygonSpin {
		if perr := csgpoly.CheckSpin(outline); perr != nil {
			return nil, nil, polygonError(perr)
		}
	}
	pts := make([]v2, len(normOutline))
	for i, p := range normOutline {
		pts[i] = v2{p.X, p.Y}
	}
	var outHoles [][]v2
	if len(normHoles) > 0 {
		outHoles = make([][]v2, len(normHoles))
		for h, ring := range normHoles {
			hp := make([]v2, len(ring))
			for i, p := range ring {
				hp[i] = v2{p.X, p.Y}
			}
			outHoles[h] = hp
		}
	}
	return pts, outHoles, nil
}

func cross2D(a, b, c v2) float64 {
	return (b.x-a.x)*(c.y-a.y) - (b.y-a.y)*(c.x-a.x)
}

func pointInTri2D(p, a, b, c v2) bool {
	const eps = -1e-9
	return cross2D(a, b, p) >= eps && cross2D(b, c, p) >= eps && cross2D(c, a, p) >= eps
}

// triangulate2D triangulates a simple CCW 2D polygon using math2d.TriangulatePolygon.
func triangulate2D(pts []v2) ([][3]int, error) {
	if len(pts) < 3 {
		return nil, fmt.Errorf("%w: cannot triangulate fewer than 3 points", ErrInvalidInput)
	}
	outer := make([]math2d.Vec2, len(pts))
	for i, p := range pts {
		outer[i] = math2d.Vec2{X: float32(p.x), Y: float32(p.y)}
	}
	verts, tris, err := math2d.TriangulatePolygon(outer, nil)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrInvalidInput, err)
	}
	if len(verts) != len(pts) {
		return nil, fmt.Errorf("%w: polygon vertex count changed during triangulation (%d -> %d)", ErrInvalidInput, len(pts), len(verts))
	}
	return tris, nil
}

// triangulateRing ear-clips the CCW ring idx of indices into pts, consuming idx. A ring that bridges holes into its outline visits each bridge end twice under the same index, so the ear test skips those copies the way it skips the ear's own corners. A positive clear first looks for ears whose tip is farther than clear from the new diagonal and whose diagonal passes no other ring point closer than clear, so the triangles stay wider than the distance ToMesh welds T-junctions at; it takes any ear only when no such ear is left.
func triangulateRing(pts []v2, idx []int, clear float64) ([][3]int, error) {
	n := len(idx)
	tris := make([][3]int, 0, n-2)
	maxIter := n * n
	findEar := func(clear float64) int {
		m := len(idx)
		clearSq := clear * clear
		for i := range m {
			ia := idx[(i+m-1)%m]
			ib := idx[i]
			ic := idx[(i+1)%m]
			a, b, c := pts[ia], pts[ib], pts[ic]
			cr := cross2D(a, b, c)
			if cr <= 1e-10 {
				continue
			}
			acx, acy := c.x-a.x, c.y-a.y
			acLenSq := acx*acx + acy*acy
			if clear > 0 && cr*cr <= clearSq*acLenSq {
				continue
			}
			contains := false
			for j := range m {
				ij := idx[j]
				if ij == ia || ij == ib || ij == ic {
					continue
				}
				p := pts[ij]
				if pointInTri2D(p, a, b, c) {
					contains = true
					break
				}
				if clear > 0 {
					// Distance from p to the segment a-c.
					u := ((p.x-a.x)*acx + (p.y-a.y)*acy) / acLenSq
					u = max(0, min(1, u))
					dx, dy := p.x-(a.x+u*acx), p.y-(a.y+u*acy)
					if dx*dx+dy*dy <= clearSq {
						contains = true
						break
					}
				}
			}
			if !contains {
				return i
			}
		}
		return -1
	}
	for len(idx) > 3 && maxIter > 0 {
		maxIter--
		m := len(idx)
		ear := findEar(clear)
		if ear < 0 && clear > 0 {
			ear = findEar(0)
		}
		if ear >= 0 {
			tris = append(tris, [3]int{idx[(ear+m-1)%m], idx[ear], idx[(ear+1)%m]})
			idx = slices.Delete(idx, ear, ear+1)
			continue
		}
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

// triangulateWithHoles delegates hole-bridged 2D polygon triangulation to math2d.TriangulatePolygon.
func triangulateWithHoles(outline []v2, holes [][]v2) ([]v2, [][3]int, error) {
	outer := make([]math2d.Vec2, len(outline))
	for i, p := range outline {
		outer[i] = math2d.Vec2{X: float32(p.x), Y: float32(p.y)}
	}
	holeRings := make([][]math2d.Vec2, len(holes))
	for h, ring := range holes {
		hr := make([]math2d.Vec2, len(ring))
		for i, p := range ring {
			hr[i] = math2d.Vec2{X: float32(p.x), Y: float32(p.y)}
		}
		holeRings[h] = hr
	}
	verts, tris, err := math2d.TriangulatePolygon(outer, holeRings)
	if err != nil {
		return nil, nil, fmt.Errorf("%w: %v", ErrInvalidInput, err)
	}
	allPts := make([]v2, len(verts))
	for i, p := range verts {
		allPts[i] = v2{float64(p.X), float64(p.Y)}
	}
	return allPts, tris, nil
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

func extrudeDepth(pts []v2, loops [][]v2, tris [][3]int, depth float32) (*Solid, error) {
	if !isFinite32(depth) || depth <= 0 {
		return nil, fmt.Errorf("%w: polygon depth %v must be finite and positive", ErrInvalidInput, depth)
	}
	h := float64(depth) * 0.5
	minX, minY, invW, invH := polygonUVBounds(loops[0])
	totalLoopPts := 0
	for _, loop := range loops {
		totalLoopPts += len(loop)
	}
	polys := make([]*poly, 0, len(tris)*2+totalLoopPts*2)

	capUV := func(p v2) v2 { return v2{(p.x - minX) * invW, (p.y - minY) * invH} }

	// Front (+Z) and back (-Z) caps.
	frontN := v3{0, 0, 1}
	backN := v3{0, 0, -1}
	for _, t := range tris {
		a, b, c := pts[t[0]], pts[t[1]], pts[t[2]]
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

	// Side walls for the outer outline (CCW -> outward normals) and each hole (CW -> inward toward hole).
	for _, loop := range loops {
		perim := perimeterCoords(loop)
		for i := range loop {
			j := (i + 1) % len(loop)
			pi, pj := loop[i], loop[j]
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

func extrudeDepthBeveled(outline []v2, holes [][]v2, depth float32, spec bevelSpec) (*Solid, error) {
	if !isFinite32(depth) || depth <= 0 {
		return nil, fmt.Errorf("%w: polygon depth %v must be finite and positive", ErrInvalidInput, depth)
	}
	rings, err := buildBevelRings(outline, holes, spec, 1e-6, "polygon")
	if err != nil {
		return nil, err
	}
	capOuter := rings[0][0]
	capHoles := rings[0][1:]
	// Triangulate in exact float64 so cap vertices match rings[0] bit-for-bit even far off-origin.
	capPts, capTris, err := triangulateRegion64(capOuter, capHoles)
	if err != nil {
		return nil, err
	}

	minX, minY, invW, invH := polygonUVBounds(rings[spec.segments][0])
	capUV := func(p v2) v2 { return v2{(p.x - minX) * invW, (p.y - minY) * invH} }
	polys, err := appendBeveledExtrusion(nil, capPts, capTris, rings, float64(depth)*0.5, spec, 1.0, capUV, "polygon")
	if err != nil {
		return nil, err
	}
	return &Solid{polys: polys}, nil
}

// triangulateRegion64 bridges holes into outer and ear-clips the combined ring entirely in float64,
// returning capPts = [outer..., holes[0]..., ...] with exact float64 coordinates matching the input loops.
func triangulateRegion64(outer []v2, holes [][]v2) ([]v2, [][3]int, error) {
	pts := slices.Clone(outer)
	ring := make([]int, len(outer))
	for i := range ring {
		ring[i] = i
	}
	if len(holes) > 0 {
		holeRings := make([][]int, len(holes))
		for k, h := range holes {
			base := len(pts)
			pts = append(pts, h...)
			holeRings[k] = make([]int, len(h))
			for i := range h {
				holeRings[k][i] = base + i
			}
		}
		slices.SortStableFunc(holeRings, func(a, b []int) int {
			return compareLeftmost(pts, a, b)
		})
		for _, h := range holeRings {
			var err error
			ring, err = bridgeHole(pts, ring, h)
			if err != nil {
				return nil, nil, err
			}
		}
	}
	tris, err := triangulateRing(pts, ring, 0)
	if err != nil {
		return nil, nil, err
	}
	return pts, tris, nil
}

func extrudeSpin(pts []v2, loops [][]v2, tris [][3]int, spinDegrees float32, spinSides int) (*Solid, error) {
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
	perims := make([][]float64, len(loops))
	totalLoopPts := 0
	for li, loop := range loops {
		perims[li] = perimeterCoords(loop)
		totalLoopPts += len(loop)
	}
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

	estPolys := sides*totalLoopPts*2 + len(tris)*2
	if estPolys > maxPolygonBudget {
		return nil, ErrComplexityLimit
	}
	polys := make([]*poly, 0, estPolys)

	for s := range sides {
		v0t := float64(s) / float64(sides)
		v1t := float64(s+1) / float64(sides)
		for li, loop := range loops {
			perim := perims[li]
			for i := range loop {
				j := (i + 1) % len(loop)
				pi, pj := loop[i], loop[j]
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
			a, b, c := pts[t[0]], pts[t[1]], pts[t[2]]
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

// extrudePath sweeps the cross-section loops (CCW outer outline followed by CW holes, triangulated by tris over pts for the caps) along curve. With radial nil, each side quad gets its edge's outward normal; otherwise radial[i] is point i's normal in the outer loop's XY plane, mapped through each frame, which shades a round outline smoothly.
func extrudePath(pts []v2, loops [][]v2, tris [][3]int, curve math3d.Curve3D, interval float32, rotation PathRotation, joined bool, radial []v2) (*Solid, error) {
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
	perims := make([][]float64, len(loops))
	totalLoopPts := 0
	for li, loop := range loops {
		perims[li] = perimeterCoords(loop)
		totalLoopPts += len(loop)
	}
	capUV := func(p v2) v2 { return v2{(p.x - minX) * invW, (p.y - minY) * invH} }
	mapPoint := func(p v2, f sweepFrame) v3 {
		return f.pos.add(f.right.scale(p.x)).add(f.up.scale(p.y))
	}

	estPolys := steps*totalLoopPts*2 + len(tris)*2
	if estPolys > maxPolygonBudget {
		return nil, ErrComplexityLimit
	}
	polys := make([]*poly, 0, estPolys)

	for k := range steps {
		f0 := frames[k]
		f1 := frames[k+1]
		v0t := f0.dist / length
		v1t := f1.dist / length
		for li, loop := range loops {
			perim := perims[li]
			for i := range loop {
				j := (i + 1) % len(loop)
				pi, pj := loop[i], loop[j]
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
				na0, nb1, nc1, nd0 := n0, n1, n1, n0
				if radial != nil && li == 0 {
					na0, nd0 = radialNormal(radial[i], f0), radialNormal(radial[j], f0)
					nb1, nc1 = radialNormal(radial[i], f1), radialNormal(radial[j], f1)
				}
				va := vertex{pos: mapPoint(pi, f0), nrm: na0, uv: v2{perim[i], v0t}}
				vb := vertex{pos: mapPoint(pi, f1), nrm: nb1, uv: v2{perim[i], v1t}}
				vc := vertex{pos: mapPoint(pj, f1), nrm: nc1, uv: v2{perim[i+1], v1t}}
				vd := vertex{pos: mapPoint(pj, f0), nrm: nd0, uv: v2{perim[i+1], v0t}}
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
			a, b, c := pts[t[0]], pts[t[1]], pts[t[2]]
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

// radialNormal maps the cross-section direction d through frame f's right and up axes.
func radialNormal(d v2, f sweepFrame) v3 {
	if n, ok := f.right.scale(d.x).add(f.up.scale(d.y)).norm(); ok {
		return n
	}
	return f.right
}

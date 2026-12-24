package physics_test

import (
	"math"
	"slices"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/physics"
	"github.com/nsgo-dev/nsgo/core"
)

func signedAreaPoints(pts []core.Point) float64 {
	var sum float64
	n := len(pts)
	for i := range n {
		a := pts[i]
		b := pts[(i+1)%n]
		sum += float64(a.X)*float64(b.Y) - float64(b.X)*float64(a.Y)
	}
	return 0.5 * sum
}

func pointInSimplePolygon(pts []core.Point, x, y float64) bool {
	inside := false
	n := len(pts)
	j := n - 1
	for i := range n {
		xi, yi := float64(pts[i].X), float64(pts[i].Y)
		xj, yj := float64(pts[j].X), float64(pts[j].Y)
		if ((yi > y) != (yj > y)) && (x < (xj-xi)*(y-yi)/(yj-yi)+xi) {
			inside = !inside
		}
		j = i
	}
	return inside
}

func verifyConvexDecomposition(t *testing.T, name string, pts []core.Point, radius float32) []physics.Polygon {
	t.Helper()
	polys, ok := physics.DecomposePolygon(pts, radius)
	if !ok || len(polys) == 0 {
		t.Fatalf("%s: DecomposePolygon failed (ok=%v, len=%d)", name, ok, len(polys))
	}

	wantArea := math.Abs(signedAreaPoints(pts))
	var sumArea float64
	for i, p := range polys {
		if p.Empty() {
			t.Fatalf("%s: piece[%d] is empty", name, i)
		}
		if p.Count < 3 || p.Count > physics.MaxPolygonVertices {
			t.Fatalf("%s: piece[%d] Count=%d out of [3, %d]", name, i, p.Count, physics.MaxPolygonVertices)
		}
		if p.Radius != radius {
			t.Fatalf("%s: piece[%d] Radius=%v, want %v", name, i, p.Radius, radius)
		}
		// Verify positive signed area and strict convexity on every vertex.
		a := signedAreaPoints(p.Vertices[:p.Count])
		if !(a > 0) {
			t.Fatalf("%s: piece[%d] non-positive signed area %v", name, i, a)
		}
		for k := range p.Count {
			v0 := p.Vertices[(k+p.Count-1)%p.Count]
			v1 := p.Vertices[k]
			v2 := p.Vertices[(k+1)%p.Count]
			cr := (float64(v1.X)-float64(v0.X))*(float64(v2.Y)-float64(v0.Y)) -
				(float64(v1.Y)-float64(v0.Y))*(float64(v2.X)-float64(v0.X))
			if !(cr > 0) {
				t.Fatalf("%s: piece[%d] vertex %d not strictly convex (cross=%v)", name, i, k, cr)
			}
		}
		sumArea += a
	}

	if !(math.Abs(sumArea-wantArea) <= max(1e-2, 1e-3*wantArea)) {
		t.Fatalf("%s: area mismatch: sum(pieces)=%v, input=%v", name, sumArea, wantArea)
	}

	// Verify determinism across repeated invocations.
	polys2, ok2 := physics.DecomposePolygon(pts, radius)
	if !ok2 || !slices.Equal(polys, polys2) {
		t.Fatalf("%s: DecomposePolygon is not deterministic", name)
	}
	return polys
}

func TestDecomposePolygonConcaveAndOver8Vertices(t *testing.T) {
	// L-shape
	lShape := []core.Point{
		{X: 0, Y: 0}, {X: 20, Y: 0}, {X: 20, Y: 40},
		{X: 60, Y: 40}, {X: 60, Y: 60}, {X: 0, Y: 60},
	}
	// U-shape
	uShape := []core.Point{
		{X: 0, Y: 0}, {X: 15, Y: 0}, {X: 15, Y: 35}, {X: 45, Y: 35},
		{X: 45, Y: 0}, {X: 60, Y: 0}, {X: 60, Y: 50}, {X: 0, Y: 50},
	}
	// T-shape
	tShape := []core.Point{
		{X: 0, Y: 0}, {X: 60, Y: 0}, {X: 60, Y: 15}, {X: 38, Y: 15},
		{X: 38, Y: 60}, {X: 22, Y: 60}, {X: 22, Y: 15}, {X: 0, Y: 15},
	}
	// 5-pointed star (10 vertices)
	star := make([]core.Point, 10)
	for i := range 10 {
		r := 40.0
		if i%2 == 1 {
			r = 16.0
		}
		ang := float64(i) * math.Pi / 5.0
		star[i] = core.Point{
			X: core.Points(50 + r*math.Cos(ang)),
			Y: core.Points(50 + r*math.Sin(ang)),
		}
	}
	// Comb with 4 teeth (16 vertices)
	comb := []core.Point{
		{X: 0, Y: 40}, {X: 0, Y: 0}, {X: 10, Y: 0}, {X: 10, Y: 25},
		{X: 20, Y: 25}, {X: 20, Y: 0}, {X: 30, Y: 0}, {X: 30, Y: 25},
		{X: 40, Y: 25}, {X: 40, Y: 0}, {X: 50, Y: 0}, {X: 50, Y: 25},
		{X: 60, Y: 25}, {X: 60, Y: 0}, {X: 70, Y: 0}, {X: 70, Y: 40},
	}
	// Regular convex 16-gon (> MaxPolygonVertices)
	gon16 := make([]core.Point, 16)
	for i := range 16 {
		ang := float64(i) * 2 * math.Pi / 16.0
		gon16[i] = core.Point{
			X: core.Points(50 + 30*math.Cos(ang)),
			Y: core.Points(50 + 30*math.Sin(ang)),
		}
	}

	cases := []struct {
		name string
		pts  []core.Point
	}{
		{"L-shape", lShape},
		{"U-shape", uShape},
		{"T-shape", tShape},
		{"star-10", star},
		{"comb-16", comb},
		{"convex-16gon", gon16},
	}

	for _, tc := range cases {
		t.Run(tc.name+"/CW", func(t *testing.T) {
			polys := verifyConvexDecomposition(t, tc.name+"-CW", tc.pts, 0)
			// Verify point-containment parity against original polygon on interior/exterior samples.
			shape, ok := physics.ConcavePolygonShape(tc.pts, 0)
			if !ok {
				t.Fatalf("ConcavePolygonShape(%s) failed", tc.name)
			}
			bounds := shape.Bounds()
			for sy := 0; sy <= 12; sy++ {
				for sx := 0; sx <= 12; sx++ {
					px := float64(bounds.X) + (float64(sx)+0.37)*float64(bounds.W)/13.0
					py := float64(bounds.Y) + (float64(sy)+0.41)*float64(bounds.H)/13.0
					inOrig := pointInSimplePolygon(tc.pts, px, py)
					inDecomp := shape.Contains(float32(px), float32(py))
					if inOrig != inDecomp {
						t.Fatalf("%s sample (%v,%v): inOrig=%v != inDecomp=%v (pieces=%d)", tc.name, px, py, inOrig, inDecomp, len(polys))
					}
				}
			}
		})

		// Reverse winding (CCW) must also succeed with identical area and valid convex pieces.
		rev := slices.Clone(tc.pts)
		slices.Reverse(rev)
		t.Run(tc.name+"/CCW", func(t *testing.T) {
			verifyConvexDecomposition(t, tc.name+"-CCW", rev, 0.5)
		})
	}

	// Hertel-Mehlhorn should merge an L-shape into at most 2 pieces and U-shape into at most 3 pieces.
	if lPolys, ok := physics.DecomposePolygon(lShape, 0); !ok || len(lPolys) > 2 {
		t.Fatalf("L-shape decomposed into %d pieces (ok=%v), expected <= 2 via Hertel-Mehlhorn", len(lPolys), ok)
	}
	if uPolys, ok := physics.DecomposePolygon(uShape, 0); !ok || len(uPolys) > 3 {
		t.Fatalf("U-shape decomposed into %d pieces (ok=%v), expected <= 3 via Hertel-Mehlhorn", len(uPolys), ok)
	}
}

func TestDecomposePolygonClosedRingAndCollinearCleanup(t *testing.T) {
	// Closed ring (first == last) with extra collinear points along edges.
	pts := []core.Point{
		{X: 0, Y: 0}, {X: 10, Y: 0}, {X: 20, Y: 0},
		{X: 20, Y: 20}, {X: 20, Y: 40},
		{X: 0, Y: 40}, {X: 0, Y: 0},
	}
	polys := verifyConvexDecomposition(t, "closed-collinear", pts, 0)
	if len(polys) != 1 || polys[0].Count != 4 {
		t.Fatalf("expected 1 cleaned quad, got %d pieces (first Count=%d)", len(polys), polys[0].Count)
	}

	// ConcavePolygonShape returns single ShapePolygon for already-convex <= 8 vertices.
	s, ok := physics.ConcavePolygonShape(pts, 0)
	if !ok || s.Kind != physics.ShapePolygon {
		t.Fatalf("ConcavePolygonShape(convex quad) = (%v, %v), want ShapePolygon", s.Kind, ok)
	}
}

func TestDecomposePolygonRejectsInvalidInputs(t *testing.T) {
	nan := core.Points(math.NaN())
	inf := core.Points(math.Inf(1))

	invalid := []struct {
		name   string
		pts    []core.Point
		radius float32
	}{
		{"nil", nil, 0},
		{"too few", []core.Point{{X: 0, Y: 0}, {X: 10, Y: 0}}, 0},
		{"negative radius", []core.Point{{X: 0, Y: 0}, {X: 10, Y: 0}, {X: 5, Y: 10}}, -1},
		{"nan radius", []core.Point{{X: 0, Y: 0}, {X: 10, Y: 0}, {X: 5, Y: 10}}, float32(math.NaN())},
		{"inf radius", []core.Point{{X: 0, Y: 0}, {X: 10, Y: 0}, {X: 5, Y: 10}}, float32(math.Inf(1))},
		{"nan vertex", []core.Point{{X: nan, Y: 0}, {X: 10, Y: 0}, {X: 5, Y: 10}}, 0},
		{"inf vertex", []core.Point{{X: inf, Y: 0}, {X: 10, Y: 0}, {X: 5, Y: 10}}, 0},
		{"collinear", []core.Point{{X: 0, Y: 0}, {X: 10, Y: 0}, {X: 20, Y: 0}, {X: 30, Y: 0}}, 0},
		{"all duplicates", []core.Point{{X: 5, Y: 5}, {X: 5, Y: 5}, {X: 5, Y: 5}}, 0},
		{"self-intersecting bowtie", []core.Point{{X: 0, Y: 0}, {X: 20, Y: 20}, {X: 20, Y: 0}, {X: 0, Y: 20}}, 0},
		{"pinched figure-8", []core.Point{{X: 0, Y: 0}, {X: 20, Y: 0}, {X: 10, Y: 10}, {X: 20, Y: 20}, {X: 0, Y: 20}, {X: 10, Y: 10}}, 0},
		{"foldback spike", []core.Point{{X: 0, Y: 0}, {X: 20, Y: 0}, {X: 10, Y: 0}, {X: 20, Y: 20}, {X: 0, Y: 20}}, 0},
	}

	for _, tc := range invalid {
		t.Run(tc.name, func(t *testing.T) {
			if polys, ok := physics.DecomposePolygon(tc.pts, tc.radius); ok || len(polys) != 0 {
				t.Fatalf("%s: expected rejection, got ok=%v len=%d", tc.name, ok, len(polys))
			}
			if s, ok := physics.ConcavePolygonShape(tc.pts, tc.radius); ok || !s.Empty() {
				t.Fatalf("%s: ConcavePolygonShape expected rejection, got ok=%v shape=%+v", tc.name, ok, s)
			}
		})
	}
}

func TestDecomposePolygonAdversarialEdgeCases(t *testing.T) {
	// 1. Extreme aspect-ratio crossing: very long edge (~1e6) crossed near its endpoint
	// by a tiny edge (~0.01) must be detected and rejected as self-intersecting.
	extremeCrossing := []core.Point{
		{X: 0, Y: 0},
		{X: 1e6, Y: 0},
		{X: 1e6, Y: 10},
		{X: 0.5, Y: 0.005},
		{X: 0.5, Y: -0.005},
		{X: 0, Y: -10},
	}
	if polys, ok := physics.DecomposePolygon(extremeCrossing, 0); ok || len(polys) != 0 {
		t.Fatalf("extreme aspect-ratio crossing should be rejected, got ok=%v len=%d", ok, len(polys))
	}

	// 2. T-junction: a non-adjacent vertex touches the interior of another edge.
	tJunction := []core.Point{
		{X: 0, Y: 0},
		{X: 100, Y: 0},
		{X: 100, Y: 100},
		{X: 50, Y: 0}, // touches edge (0,0)-(100,0)
		{X: 0, Y: 100},
	}
	if polys, ok := physics.DecomposePolygon(tJunction, 0); ok || len(polys) != 0 {
		t.Fatalf("T-junction polygon should be rejected, got ok=%v len=%d", ok, len(polys))
	}

	// 3. Collinear overlapping non-adjacent edges.
	collinearOverlap := []core.Point{
		{X: 0, Y: 0},
		{X: 60, Y: 0},
		{X: 60, Y: 40},
		{X: 40, Y: 40},
		{X: 40, Y: 0},
		{X: 20, Y: 0}, // overlaps (0,0)-(60,0)
		{X: 20, Y: 40},
		{X: 0, Y: 40},
	}
	if polys, ok := physics.DecomposePolygon(collinearOverlap, 0); ok || len(polys) != 0 {
		t.Fatalf("collinear overlapping non-adjacent edges should be rejected, got ok=%v len=%d", ok, len(polys))
	}

	// 4. Reflex vertex lying directly on a candidate ear diagonal:
	// Square (0,0)-(100,0)-(100,100)-(0,100) with a notch from (100,50) to (50,50) to (50,100),
	// so the reflex vertex (50,50) lies directly on the diagonal from (0,0) to (100,100)
	// and from (100,0) to (0,100).
	reflexOnDiag := []core.Point{
		{X: 0, Y: 0},
		{X: 100, Y: 0},
		{X: 100, Y: 50},
		{X: 50, Y: 50},
		{X: 50, Y: 100},
		{X: 0, Y: 100},
	}
	polys, ok := physics.DecomposePolygon(reflexOnDiag, 0)
	if !ok || len(polys) == 0 {
		t.Fatalf("reflex-on-diagonal simple L-polygon failed: ok=%v len=%d", ok, len(polys))
	}
	wantArea := math.Abs(signedAreaPoints(reflexOnDiag)) // 7500
	var gotArea float64
	for i, p := range polys {
		if p.Empty() || p.Count > physics.MaxPolygonVertices {
			t.Fatalf("piece %d invalid: count=%d", i, p.Count)
		}
		gotArea += float64(physics.PolygonShape(p).Area())
	}
	if !(math.Abs(gotArea-wantArea) <= 1e-1) {
		t.Fatalf("reflex-on-diagonal area sum = %v, want %v", gotArea, wantArea)
	}
}

package csgpoly_test

import (
	"math"
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo-game/internal/csgpoly"
)

func signedArea2(pts []csgpoly.Point) float64 {
	var area2 float64
	for i := range pts {
		j := (i + 1) % len(pts)
		area2 += pts[i].X*pts[j].Y - pts[j].X*pts[i].Y
	}
	return area2
}

func makeCircle(cx, cy, r float64, n int) []csgpoly.Point {
	pts := make([]csgpoly.Point, n)
	for i := range n {
		a := 2 * math.Pi * float64(i) / float64(n)
		pts[i] = csgpoly.Point{X: cx + r*math.Cos(a), Y: cy + r*math.Sin(a)}
	}
	return pts
}

func TestNormalizeWithHoles(t *testing.T) {
	square := []csgpoly.Point{{-1, -1}, {1, -1}, {1, 1}, {-1, 1}}
	concaveL := []csgpoly.Point{{0, 0}, {4, 0}, {4, 2}, {2, 2}, {2, 4}, {0, 4}}

	t.Run("valid single hole oriented CW regardless of input winding", func(t *testing.T) {
		ccwHole := []csgpoly.Point{{-0.4, -0.4}, {0.4, -0.4}, {0.4, 0.4}, {-0.4, 0.4}}
		cwHole := []csgpoly.Point{{-0.4, -0.4}, {-0.4, 0.4}, {0.4, 0.4}, {0.4, -0.4}}
		for name, hole := range map[string][]csgpoly.Point{"ccw input": ccwHole, "cw input": cwHole} {
			t.Run(name, func(t *testing.T) {
				out, holes, err := csgpoly.NormalizeWithHoles(square, [][]csgpoly.Point{hole})
				if err != nil {
					t.Fatalf("NormalizeWithHoles: %v", err)
				}
				if len(out) != 4 || !(signedArea2(out) > 0) {
					t.Fatalf("outline not CCW: len=%d area2=%v", len(out), signedArea2(out))
				}
				if len(holes) != 1 || len(holes[0]) != 4 || !(signedArea2(holes[0]) < 0) {
					t.Fatalf("hole not CW: len=%d area2=%v", len(holes), signedArea2(holes[0]))
				}
			})
		}
	})

	t.Run("valid multiple holes inside concave outline", func(t *testing.T) {
		h0 := []csgpoly.Point{{0.5, 0.5}, {1.5, 0.5}, {1.5, 1.5}, {0.5, 1.5}}
		h1 := []csgpoly.Point{{2.5, 0.5}, {3.5, 0.5}, {3.5, 1.5}, {2.5, 1.5}}
		h2 := []csgpoly.Point{{0.5, 2.5}, {1.5, 2.5}, {1.5, 3.5}, {0.5, 3.5}}
		out, holes, err := csgpoly.NormalizeWithHoles(concaveL, [][]csgpoly.Point{h0, h1, h2})
		if err != nil {
			t.Fatalf("NormalizeWithHoles: %v", err)
		}
		if len(out) != 6 || len(holes) != 3 {
			t.Fatalf("got outline %d, holes %d, want 6 and 3", len(out), len(holes))
		}
		for i, h := range holes {
			if !(signedArea2(h) < 0) {
				t.Errorf("hole %d area2=%v, want < 0 (CW)", i, signedArea2(h))
			}
		}
	})

	t.Run("total points exactly at MaxPoints succeeds", func(t *testing.T) {
		outer := makeCircle(0, 0, 10, 1024)
		inner := makeCircle(0, 0, 5, csgpoly.MaxPoints-1024)
		if _, _, err := csgpoly.NormalizeWithHoles(outer, [][]csgpoly.Point{inner}); err != nil {
			t.Fatalf("exact MaxPoints rejected: %v", err)
		}
	})

	for _, tc := range []struct {
		name       string
		outline    []csgpoly.Point
		holes      [][]csgpoly.Point
		wantHole   int
		wantIndex  int
		wantComplx bool
		wantSubstr string
	}{
		{
			name:       "empty hole",
			outline:    square,
			holes:      [][]csgpoly.Point{{}},
			wantHole:   0,
			wantIndex:  -1,
			wantSubstr: "at least 3 points",
		},
		{
			name:       "two-point hole",
			outline:    square,
			holes:      [][]csgpoly.Point{{{0, 0}, {0.2, 0.2}}},
			wantHole:   0,
			wantIndex:  -1,
			wantSubstr: "at least 3 points",
		},
		{
			name:       "hole duplicates leave fewer than 3 distinct",
			outline:    square,
			holes:      [][]csgpoly.Point{{{0, 0}, {0.2, 0.2}, {0, 0}}},
			wantHole:   0,
			wantIndex:  -1,
			wantSubstr: "fewer than 3 distinct points",
		},
		{
			name:       "hole NaN point",
			outline:    square,
			holes:      [][]csgpoly.Point{{{-0.2, -0.2}, {math.NaN(), 0}, {0.2, 0.2}}},
			wantHole:   0,
			wantIndex:  1,
			wantSubstr: "not finite",
		},
		{
			name:       "second hole Inf point",
			outline:    square,
			holes:      [][]csgpoly.Point{{{-0.8, -0.8}, {-0.2, -0.8}, {-0.2, -0.2}}, {{0.2, 0.2}, {0.8, 0.2}, {0.8, math.Inf(1)}}},
			wantHole:   1,
			wantIndex:  2,
			wantSubstr: "not finite",
		},
		{
			name:       "collinear zero-area hole",
			outline:    square,
			holes:      [][]csgpoly.Point{{{-0.5, 0}, {0, 0}, {0.5, 0}}},
			wantHole:   0,
			wantIndex:  -1,
			wantSubstr: "zero area",
		},
		{
			name:       "self-intersecting hole",
			outline:    square,
			holes:      [][]csgpoly.Point{{{-0.5, -0.5}, {0.5, 0.5}, {0.5, -0.5}, {-0.5, 0.2}}},
			wantHole:   0,
			wantIndex:  -1,
			wantSubstr: "self-intersecting",
		},
		{
			name:       "hole outside outline",
			outline:    square,
			holes:      [][]csgpoly.Point{{{2, 2}, {3, 2}, {3, 3}, {2, 3}}},
			wantHole:   0,
			wantIndex:  -1,
			wantSubstr: "outside the outline",
		},
		{
			name:       "hole in concave notch outside outline",
			outline:    concaveL,
			holes:      [][]csgpoly.Point{{{2.5, 2.5}, {3.5, 2.5}, {3.5, 3.5}, {2.5, 3.5}}},
			wantHole:   0,
			wantIndex:  -1,
			wantSubstr: "outside the outline",
		},
		{
			name:       "hole encloses outline",
			outline:    square,
			holes:      [][]csgpoly.Point{{{-2, -2}, {2, -2}, {2, 2}, {-2, 2}}},
			wantHole:   0,
			wantIndex:  -1,
			wantSubstr: "outside the outline",
		},
		{
			name:       "hole crosses outline",
			outline:    square,
			holes:      [][]csgpoly.Point{{{0, -0.5}, {1.5, -0.5}, {1.5, 0.5}, {0, 0.5}}},
			wantHole:   0,
			wantIndex:  -1,
			wantSubstr: "crosses or touches the outline",
		},
		{
			name:       "hole touches outline edge",
			outline:    square,
			holes:      [][]csgpoly.Point{{{0, -0.5}, {1, -0.5}, {1, 0.5}, {0, 0.5}}},
			wantHole:   0,
			wantIndex:  -1,
			wantSubstr: "crosses or touches the outline",
		},
		{
			name:       "hole touches outline corner",
			outline:    square,
			holes:      [][]csgpoly.Point{{{0, 0}, {1, 1}, {0, 0.5}}},
			wantHole:   0,
			wantIndex:  -1,
			wantSubstr: "crosses or touches the outline",
		},
		{
			name:    "two holes cross each other",
			outline: square,
			holes: [][]csgpoly.Point{
				{{-0.6, -0.6}, {0.2, -0.6}, {0.2, 0.2}, {-0.6, 0.2}},
				{{-0.2, -0.2}, {0.6, -0.2}, {0.6, 0.6}, {-0.2, 0.6}},
			},
			wantHole:   1,
			wantIndex:  -1,
			wantSubstr: "crosses or touches hole 0",
		},
		{
			name:    "two holes touch at an edge",
			outline: square,
			holes: [][]csgpoly.Point{
				{{-0.6, -0.4}, {0, -0.4}, {0, 0.4}, {-0.6, 0.4}},
				{{0, -0.4}, {0.6, -0.4}, {0.6, 0.4}, {0, 0.4}},
			},
			wantHole:   1,
			wantIndex:  -1,
			wantSubstr: "crosses or touches hole 0",
		},
		{
			name:    "two holes touch at a vertex",
			outline: square,
			holes: [][]csgpoly.Point{
				{{-0.6, -0.6}, {0, 0}, {-0.6, 0}},
				{{0, 0}, {0.6, 0}, {0.6, 0.6}},
			},
			wantHole:   1,
			wantIndex:  -1,
			wantSubstr: "crosses or touches hole 0",
		},
		{
			name:    "hole nested inside earlier hole",
			outline: square,
			holes: [][]csgpoly.Point{
				{{-0.8, -0.8}, {0.8, -0.8}, {0.8, 0.8}, {-0.8, 0.8}},
				{{-0.3, -0.3}, {0.3, -0.3}, {0.3, 0.3}, {-0.3, 0.3}},
			},
			wantHole:   1,
			wantIndex:  -1,
			wantSubstr: "lies inside hole 0",
		},
		{
			name:    "later hole encloses earlier hole",
			outline: square,
			holes: [][]csgpoly.Point{
				{{-0.3, -0.3}, {0.3, -0.3}, {0.3, 0.3}, {-0.3, 0.3}},
				{{-0.8, -0.8}, {0.8, -0.8}, {0.8, 0.8}, {-0.8, 0.8}},
			},
			wantHole:   1,
			wantIndex:  -1,
			wantSubstr: "encloses hole 0",
		},
		{
			name:       "total points across outline and holes exceeds MaxPoints",
			outline:    makeCircle(0, 0, 10, 1500),
			holes:      [][]csgpoly.Point{makeCircle(-3, 0, 1, 300), makeCircle(3, 0, 1, 300)},
			wantHole:   1,
			wantIndex:  -1,
			wantComplx: true,
			wantSubstr: "max 2048",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, _, err := csgpoly.NormalizeWithHoles(tc.outline, tc.holes)
			if err == nil {
				t.Fatalf("NormalizeWithHoles succeeded, want error containing %q", tc.wantSubstr)
			}
			if err.Hole != tc.wantHole {
				t.Errorf("err.Hole = %d, want %d (%v)", err.Hole, tc.wantHole, err)
			}
			if err.Index != tc.wantIndex {
				t.Errorf("err.Index = %d, want %d (%v)", err.Index, tc.wantIndex, err)
			}
			if err.TooComplex != tc.wantComplx {
				t.Errorf("err.TooComplex = %v, want %v (%v)", err.TooComplex, tc.wantComplx, err)
			}
			if !strings.Contains(err.Reason, tc.wantSubstr) {
				t.Errorf("err.Reason = %q, want substring %q", err.Reason, tc.wantSubstr)
			}
		})
	}
}

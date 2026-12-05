package csgpoly

import "testing"

func sq(cx, cy, r float64) []Point {
	return []Point{{cx - r, cy - r}, {cx + r, cy - r}, {cx + r, cy + r}, {cx - r, cy + r}}
}

func TestNormalizeHoles(t *testing.T) {
	outer, err := Normalize(sq(0, 0, 2))
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name      string
		holes     [][]Point
		wantHole  int // -1 with wantOK: valid; -1 otherwise: a rule about the holes as a whole
		wantIndex int
		wantOK    bool
		complex   bool
	}{
		{"none", nil, -1, 0, true, false},
		{"two apart", [][]Point{sq(-1, 0, 0.5), sq(1, 0, 0.5)}, -1, 0, true, false},
		{"too few points", [][]Point{{{0, 0}, {1, 0}}}, 0, -1, false, false},
		{"point outside", [][]Point{{{0, 0}, {1, 0}, {5, 1}}}, 0, 2, false, false},
		{"vertex on the outline", [][]Point{{{0, 0}, {2, 0}, {1, 1}}}, 0, 1, false, false},
		{"hole close to the outline", [][]Point{sq(0, 0, 1), {{0, -1.9}, {1, -1.9}, {0.5, -1.5}}}, -1, 0, true, false},
		{"second hole overlaps the first", [][]Point{sq(0, 0, 1), sq(0.5, 0.5, 1)}, 1, -1, false, false},
		{"second hole inside the first", [][]Point{sq(0, 0, 1), sq(0, 0, 0.5)}, 1, -1, false, false},
		{"first hole inside the second", [][]Point{sq(0, 0, 0.5), sq(0, 0, 1)}, 1, -1, false, false},
		{"point limit counts the outline", [][]Point{make([]Point, MaxPoints-3)}, -1, -1, false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			norm, hole, perr := NormalizeHoles(outer, tc.holes)
			if tc.wantOK {
				if perr != nil {
					t.Fatalf("NormalizeHoles = hole %d, %v; want nil", hole, perr)
				}
				for h, ring := range norm {
					var area2 float64
					for i := range ring {
						j := (i + 1) % len(ring)
						area2 += ring[i].X*ring[j].Y - ring[j].X*ring[i].Y
					}
					if area2 <= 0 {
						t.Errorf("hole %d is not counter-clockwise: %v", h, ring)
					}
				}
				return
			}
			if perr == nil {
				t.Fatal("NormalizeHoles = nil, want an error")
			}
			if hole != tc.wantHole || perr.Index != tc.wantIndex || perr.TooComplex != tc.complex {
				t.Fatalf("NormalizeHoles = hole %d, %+v; want hole %d, Index %d, TooComplex %v", hole, *perr, tc.wantHole, tc.wantIndex, tc.complex)
			}
		})
	}
}

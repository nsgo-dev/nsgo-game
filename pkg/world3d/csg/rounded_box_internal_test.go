package csg

import (
	"reflect"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
)

// A zero bevel builds Box itself, and a positive bevel builds 6 + 12*s + 8*s*s polygons, with bevelSegments 1 giving the 26-face chamfer (#3203).
func TestRoundedBoxPolygonCount(t *testing.T) {
	size := math3d.Vec3{X: 1, Y: 2, Z: 3}
	box, err := Box(size)
	if err != nil {
		t.Fatal(err)
	}
	for _, segments := range []int{0, 3} {
		rounded, err := RoundedBox(size, 0, segments)
		if err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(rounded, box) {
			t.Errorf("RoundedBox(bevel 0, segments %d) differs from Box", segments)
		}
	}
	for _, tc := range []struct{ segments, want int }{
		{1, 26},
		{2, 6 + 24 + 32},
		{0, 6 + 12*defaultBevelSegments + 8*defaultBevelSegments*defaultBevelSegments},
		{maxBevelSegments, 6 + 12*maxBevelSegments + 8*maxBevelSegments*maxBevelSegments},
		{1000, 6 + 12*maxBevelSegments + 8*maxBevelSegments*maxBevelSegments},
	} {
		s, err := RoundedBox(size, 0.2, tc.segments)
		if err != nil {
			t.Fatal(err)
		}
		if len(s.polys) != tc.want {
			t.Errorf("segments %d: %d polygons, want %d", tc.segments, len(s.polys), tc.want)
		}
	}
	chamfer, err := RoundedBox(size, 0.2, 1)
	if err != nil {
		t.Fatal(err)
	}
	var quads, tris int
	for _, p := range chamfer.polys {
		switch len(p.verts) {
		case 4:
			quads++
		case 3:
			tris++
		}
	}
	if quads != 18 || tris != 8 {
		t.Errorf("chamfer has %d quads and %d triangles, want 18 and 8", quads, tris)
	}
}

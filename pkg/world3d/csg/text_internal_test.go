package csg

import (
	"math"
	"testing"

	"golang.org/x/image/font/sfnt"
	"golang.org/x/image/math/fixed"
)

// TestFlattenGlyphCurves flattens a circle drawn the way a CFF font draws it (four cubic Béziers) and the way a TrueType font draws it (eight quadratic ones), and checks the point count each segments value gives and the enclosed area.
func TestFlattenGlyphCurves(t *testing.T) {
	const r = 4096.0
	p := func(x, y float64) fixed.Point26_6 { return fixed.Point26_6{X: fixed.Int26_6(x), Y: fixed.Int26_6(y)} }
	k := 0.5522847498 * r
	cubic := sfnt.Segments{
		{Op: sfnt.SegmentOpMoveTo, Args: [3]fixed.Point26_6{p(r, 0)}},
		{Op: sfnt.SegmentOpCubeTo, Args: [3]fixed.Point26_6{p(r, k), p(k, r), p(0, r)}},
		{Op: sfnt.SegmentOpCubeTo, Args: [3]fixed.Point26_6{p(-k, r), p(-r, k), p(-r, 0)}},
		{Op: sfnt.SegmentOpCubeTo, Args: [3]fixed.Point26_6{p(-r, -k), p(-k, -r), p(0, -r)}},
		{Op: sfnt.SegmentOpCubeTo, Args: [3]fixed.Point26_6{p(k, -r), p(r, -k), p(r, 0)}},
	}
	quad := sfnt.Segments{{Op: sfnt.SegmentOpMoveTo, Args: [3]fixed.Point26_6{p(r, 0)}}}
	for i := range 8 {
		a0, a1 := float64(i)*math.Pi/4, float64(i+1)*math.Pi/4
		mid := (a0 + a1) / 2
		c := r / math.Cos(math.Pi/8)
		quad = append(quad, sfnt.Segment{Op: sfnt.SegmentOpQuadTo, Args: [3]fixed.Point26_6{p(c*math.Cos(mid), c*math.Sin(mid)), p(r*math.Cos(a1), r*math.Sin(a1))}})
	}
	for _, tc := range []struct {
		name   string
		segs   sfnt.Segments
		curves int
	}{{"cubic", cubic, 4}, {"quadratic", quad, 8}} {
		for _, steps := range []int{2, 4, 8} {
			cs := flattenGlyph(tc.segs, 0, 0, steps, 0)
			if len(cs) != 1 {
				t.Fatalf("%s steps %d: %d contours, want 1", tc.name, steps, len(cs))
			}
			if got, want := len(cs[0].pts), tc.curves*steps; got != want {
				t.Errorf("%s steps %d: %d points, want %d", tc.name, steps, got, want)
			}
			// The font's Y axis points down, so a circle drawn counter-clockwise on screen comes back clockwise with Y up.
			if a, want := -cs[0].area, math.Pi*r*r; math.Abs(a-want) > want*0.25 {
				t.Errorf("%s steps %d: area %v, want about %v", tc.name, steps, a, want)
			}
		}
	}
}

func TestFlattenGlyphDegenerateInputs(t *testing.T) {
	p := func(x, y float64) fixed.Point26_6 { return fixed.Point26_6{X: fixed.Int26_6(x), Y: fixed.Int26_6(y)} }
	// Curves before any MoveTo must not panic.
	segs := sfnt.Segments{
		{Op: sfnt.SegmentOpQuadTo, Args: [3]fixed.Point26_6{p(10, 10), p(20, 0)}},
		{Op: sfnt.SegmentOpCubeTo, Args: [3]fixed.Point26_6{p(10, 10), p(20, 10), p(30, 0)}},
	}
	if got := flattenGlyph(segs, 0, 0, 4, 0); len(got) != 0 {
		t.Fatalf("orphan curves produced %d contours, want 0", len(got))
	}

	// Hairpin spikes (prev == next) are stripped cleanly by simplifyContour.
	withSpike := []v2{{0, 0}, {10, 0}, {15, 5}, {10, 0}, {10, 10}, {0, 10}}
	got := simplifyContour(withSpike, 0)
	if len(got) != 4 {
		t.Fatalf("simplifyContour(withSpike) = %v (%d pts), want 4 corners", got, len(got))
	}
}

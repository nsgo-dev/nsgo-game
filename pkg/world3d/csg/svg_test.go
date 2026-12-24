package csg_test

import (
	"bytes"
	"errors"
	"fmt"
	"math"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/mesh3d"
	"github.com/nsgo-dev/nsgo-game/pkg/world3d/csg"
)

func signedArea2D(pts []math3d.Vec2) float64 {
	var a float64
	for i := range pts {
		j := (i + 1) % len(pts)
		a += float64(pts[i].X)*float64(pts[j].Y) - float64(pts[j].X)*float64(pts[i].Y)
	}
	return a * 0.5
}

func contourNetArea(c csg.SVGContour) float64 {
	a := signedArea2D(c.Outer)
	for _, h := range c.Holes {
		a += signedArea2D(h)
	}
	return a
}

func meshArea2D(m mesh3d.Mesh) float64 {
	var area float64
	for i := 0; i+2 < len(m.Indices); i += 3 {
		a := m.Positions[m.Indices[i]]
		b := m.Positions[m.Indices[i+1]]
		c := m.Positions[m.Indices[i+2]]
		area += 0.5 * ((float64(b.X)-float64(a.X))*(float64(c.Y)-float64(a.Y)) -
			(float64(b.Y)-float64(a.Y))*(float64(c.X)-float64(a.X)))
	}
	return area
}

func assertContourWinding(t *testing.T, label string, c csg.SVGContour) {
	t.Helper()
	if a := signedArea2D(c.Outer); !(a > 0) {
		t.Errorf("%s outer contour area = %v, want CCW (> 0)", label, a)
	}
	for hi, h := range c.Holes {
		if a := signedArea2D(h); !(a < 0) {
			t.Errorf("%s hole %d area = %v, want CW (< 0)", label, hi, a)
		}
	}
}

func TestSVGPathAllCommandsAndCompactGrammar(t *testing.T) {
	// 1. M, L, H, V, Z and relative m, l, h, v, z with implicit repetitions and packed numbers.
	t.Run("lines_and_packed_numbers", func(t *testing.T) {
		// 10x4 rectangle using implicit L after M, packed negative & scientific notation, H, V, Z.
		contours, err := csg.ParseSVGPath("M0,0 1e1 0V4H0Z", csg.SVGOptions{})
		if err != nil {
			t.Fatalf("ParseSVGPath: %v", err)
		}
		if len(contours) != 1 {
			t.Fatalf("got %d contours, want 1", len(contours))
		}
		assertContourWinding(t, "abs rect", contours[0])
		assertApprox(t, "abs rect area", contourNetArea(contours[0]), 40, 1e-4)

		// Relative m at start is absolute (1, 2); implicit repeated pairs are relative l.
		// Packed decimals ".5.5" and negative "10-20".
		contours2, err := csg.ParseSVGPath("m1 2 4 0v3h-4z", csg.SVGOptions{})
		if err != nil {
			t.Fatalf("ParseSVGPath relative: %v", err)
		}
		if len(contours2) != 1 {
			t.Fatalf("got %d contours, want 1", len(contours2))
		}
		assertApprox(t, "rel rect area", contourNetArea(contours2[0]), 12, 1e-4)

		// Packed decimals and negative signs without spaces:
		// (0,0) -> (.5, .5) -> (1.5, .5) -> (1.5, -1.5) -> (0, -1.5)
		packed, err := csg.ParseSVGPath("M0 0L.5.5l1-0v-2h-1.5", csg.SVGOptions{})
		if err != nil {
			t.Fatalf("ParseSVGPath packed: %v", err)
		}
		if len(packed) != 1 {
			t.Fatalf("got %d packed contours, want 1", len(packed))
		}
		assertContourWinding(t, "packed", packed[0])
		// Area of polygon (0,0)-(0.5,0.5)-(1.5,0.5)-(1.5,-1.5)-(0,-1.5):
		// Box [0,1.5]x[-1.5,0.5] = 3.0 minus top-left triangle (0,0)-(0.5,0.5)-(0,0.5) = 0.125 -> 2.875.
		assertApprox(t, "packed area", contourNetArea(packed[0]), 2.875, 1e-4)
	})

	// 2. Cubic (C/c) and smooth cubic (S/s) Bézier curves.
	t.Run("cubic_and_smooth_cubic", func(t *testing.T) {
		// Exact unit circle using 4 cubic Bézier segments (C + S + c + s).
		const k = 0.5522847498307936
		d := fmt.Sprintf(
			"M 1 0 C 1 %.12f %.12f 1 0 1 S -1 %.12f -1 0 c 0 %.12f %.12f -1 1 -1 s 1 %.12f 1 1 Z",
			k, k, k, -k, 1-k, 1-k,
		)
		contours, err := csg.ParseSVGPath(d, csg.SVGOptions{CurveTolerance: 0.002})
		if err != nil {
			t.Fatalf("ParseSVGPath cubic: %v", err)
		}
		if len(contours) != 1 {
			t.Fatalf("got %d contours, want 1", len(contours))
		}
		assertContourWinding(t, "cubic circle", contours[0])
		assertApprox(t, "cubic circle area", contourNetArea(contours[0]), math.Pi, 0.02)

		// Smooth cubic S without prior C uses current point as first control point.
		noPrior, err := csg.ParseSVGPath("M 0 0 S 1 2 2 0 L 2 -1 L 0 -1 Z", csg.SVGOptions{CurveTolerance: 0.01})
		if err != nil {
			t.Fatalf("ParseSVGPath S without prior C: %v", err)
		}
		if len(noPrior) != 1 {
			t.Fatalf("got %d contours, want 1", len(noPrior))
		}
	})

	// 3. Quadratic (Q/q) and smooth quadratic (T/t) Bézier curves.
	t.Run("quadratic_and_smooth_quadratic", func(t *testing.T) {
		// Symmetric wavy lens using Q, T, q, t.
		// Upper arch: (0,0) Q(2,4) (4,0) -> parabola area = 2/3 * base * height = 2/3 * 4 * 2 = 16/3.
		// Lower arch: T(8,0) reflected cp = (6,-4) -> returns via straight bottom or second arch.
		// Build a closed parabolic arch: M 0 0 Q 2 4 4 0 Z -> area = 2/3 * 4 * 2 = 5.3333...
		qContours, err := csg.ParseSVGPath("M 0 0 Q 2 4 4 0 Z", csg.SVGOptions{CurveTolerance: 0.002})
		if err != nil {
			t.Fatalf("ParseSVGPath Q: %v", err)
		}
		if len(qContours) != 1 {
			t.Fatalf("got %d contours, want 1", len(qContours))
		}
		assertApprox(t, "quadratic parabola area", contourNetArea(qContours[0]), 16.0/3.0, 0.02)

		// Chain Q -> T -> V -> q -> t forming a closed parallel sinusoidal ribbon of constant height 2 across x in [0, 8] (exact area = 16).
		qtContours, err := csg.ParseSVGPath("M 0 0 Q 2 2 4 0 T 8 0 V -2 q -2 -2 -4 0 t -4 0 Z", csg.SVGOptions{CurveTolerance: 0.005})
		if err != nil {
			t.Fatalf("ParseSVGPath Q/T/q/t: %v", err)
		}
		if len(qtContours) != 1 {
			t.Fatalf("got %d contours from Q/T/q/t, want 1", len(qtContours))
		}
		assertContourWinding(t, "Q/T/q/t wave ribbon", qtContours[0])
		assertApprox(t, "Q/T/q/t wave ribbon area", contourNetArea(qtContours[0]), 16.0, 0.05)
		// T without prior Q falls back to line-like quadratic with cp = cur.
		tNoPrior, err := csg.ParseSVGPath("M 0 0 T 4 0 L 2 3 Z", csg.SVGOptions{})
		if err != nil {
			t.Fatalf("ParseSVGPath T without prior Q: %v", err)
		}
		assertApprox(t, "T without prior Q triangle area", contourNetArea(tNoPrior[0]), 6.0, 1e-3)
	})

	// 4. Elliptical arcs A/a: full circle, compact flags, rotated ellipse, undersized radii, degenerate zero radius.
	t.Run("elliptical_arcs", func(t *testing.T) {
		// Circle of radius 5 built from two 180° arcs with compact flags "01" (no space between flags and next number!).
		// Start (-5, 0) -> a 5 5 0 0110 0 -> a 5 5 0 01-10 0 Z
		circleContours, err := csg.ParseSVGPath("M-5 0a5 5 0 0110 0a5 5 0 01-10 0Z", csg.SVGOptions{CurveTolerance: 0.005})
		if err != nil {
			t.Fatalf("ParseSVGPath compact arc circle: %v", err)
		}
		if len(circleContours) != 1 {
			t.Fatalf("got %d contours, want 1", len(circleContours))
		}
		assertContourWinding(t, "arc circle", circleContours[0])
		assertApprox(t, "arc circle area", contourNetArea(circleContours[0]), math.Pi*25, 0.2)

		// Rotated ellipse (rx=6, ry=3, rot=35 deg) built from two half-ellipse arcs.
		phi := 35.0 * math.Pi / 180.0
		dx := 6.0 * math.Cos(phi)
		dy := 6.0 * math.Sin(phi)
		rotD := fmt.Sprintf("M %.10f %.10f A 6 3 35 1 0 %.10f %.10f A 6 3 35 1 0 %.10f %.10f Z",
			-dx, -dy, dx, dy, -dx, -dy)
		rotContours, err := csg.ParseSVGPath(rotD, csg.SVGOptions{CurveTolerance: 0.005})
		if err != nil {
			t.Fatalf("ParseSVGPath rotated ellipse arc: %v", err)
		}
		if len(rotContours) != 1 {
			t.Fatalf("got %d contours, want 1", len(rotContours))
		}
		assertApprox(t, "rotated ellipse area", contourNetArea(rotContours[0]), math.Pi*6*3, 0.2)

		// Large-arc vs small-arc: chord across a radius-10 circle at y=0 from (-6, 0) to (6, 0) closed along chord.
		// Circle center is at y = ±8; minor segment area < major segment area.
		smallArc, err := csg.ParseSVGPath("M -6 0 A 10 10 0 0 1 6 0 Z", csg.SVGOptions{CurveTolerance: 0.005})
		if err != nil {
			t.Fatalf("small arc: %v", err)
		}
		largeArc, err := csg.ParseSVGPath("M -6 0 A 10 10 0 1 1 6 0 Z", csg.SVGOptions{CurveTolerance: 0.005})
		if err != nil {
			t.Fatalf("large arc: %v", err)
		}
		smallA := contourNetArea(smallArc[0])
		largeA := contourNetArea(largeArc[0])
		assertApprox(t, "small + large circular segments = full circle", smallA+largeA, math.Pi*100, 0.5)
		if !(smallA < largeA) {
			t.Errorf("expected smallArc area (%v) < largeArc area (%v)", smallA, largeA)
		}

		// Undersized radii (rx=1, ry=1) spanning distance 10 must scale up to radius 5 semicircle!
		// Semicircle of radius 5 closed along diameter -> area = 0.5 * pi * 25.
		scaledArc, err := csg.ParseSVGPath("M 0 0 A 1 1 0 0 1 10 0 Z", csg.SVGOptions{CurveTolerance: 0.005})
		if err != nil {
			t.Fatalf("undersized arc: %v", err)
		}
		assertApprox(t, "scaled semicircle area", contourNetArea(scaledArc[0]), 0.5*math.Pi*25, 0.15)

		// Zero radius arc draws a straight line segment per SVG F.6.2.
		degArc, err := csg.ParseSVGPath("M 0 0 A 0 10 0 0 1 4 0 L 4 3 Z", csg.SVGOptions{})
		if err != nil {
			t.Fatalf("zero-radius arc: %v", err)
		}
		assertApprox(t, "zero-radius arc triangle area", contourNetArea(degArc[0]), 6.0, 1e-4)

		// Coincident endpoints in arc are ignored without NaN.
		coincArc, err := csg.ParseSVGPath("M 0 0 A 5 5 0 0 1 0 0 L 4 0 L 4 3 Z", csg.SVGOptions{})
		if err != nil {
			t.Fatalf("coincident arc: %v", err)
		}
		assertApprox(t, "coincident arc triangle area", contourNetArea(coincArc[0]), 6.0, 1e-4)
	})
}

func TestSVGBasicShapesAndUnits(t *testing.T) {
	svg := `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 100 100">
		<rect id="sharp" x="0" y="0" width="4" height="3" fill="#ff0000"/>
		<rect id="rounded" x="10" y="0" width="6" height="4" rx="1" fill="green"/>
		<rect id="clamped" x="20" y="0" width="4" height="4" rx="10" ry="10" fill="blue"/>
		<rect id="zero_rect" x="0" y="0" width="0" height="5" fill="red"/>
		<circle id="disc" cx="0" cy="0" r="2" fill="#0f8"/>
		<circle id="zero_circle" cx="0" cy="0" r="0" fill="red"/>
		<ellipse id="oval" cx="0" cy="0" rx="3" ry="1.5" fill="rgb(10, 20, 30)"/>
		<polygon id="tri" points="0,0 4,0 0,3" fill="crimson"/>
		<polyline id="poly_open" points="0 0 2 0 2 2 0 2" fill="gold"/>
		<line x1="0" y1="0" x2="10" y2="10" stroke="black"/>
		<rect id="units" x="0px" y="0px" width="72pt" height="1in" fill="navy"/>
	</svg>`

	shapes, err := csg.LoadSVGBytes([]byte(svg), csg.SVGOptions{CurveTolerance: 0.005})
	if err != nil {
		t.Fatalf("LoadSVGBytes: %v", err)
	}
	byID := make(map[string]csg.SVGShape, len(shapes))
	for _, s := range shapes {
		byID[s.ID] = s
	}
	if len(shapes) != 8 {
		t.Fatalf("got %d shapes, want 8 (zero-size shapes and <line> skipped)", len(shapes))
	}

	assertApprox(t, "sharp rect area", contourNetArea(byID["sharp"].Contours[0]), 12, 1e-4)
	// Rounded rect 6x4 with r=1: 24 - (4 - pi)*1^2 = 20 + pi.
	assertApprox(t, "rounded rect area", contourNetArea(byID["rounded"].Contours[0]), 20+math.Pi, 0.05)
	// Clamped 4x4 rect with rx=10 -> circle of radius 2 -> area = 4*pi.
	assertApprox(t, "clamped rect->circle area", contourNetArea(byID["clamped"].Contours[0]), 4*math.Pi, 0.05)
	assertApprox(t, "circle area", contourNetArea(byID["disc"].Contours[0]), 4*math.Pi, 0.05)
	assertApprox(t, "ellipse area", contourNetArea(byID["oval"].Contours[0]), math.Pi*3*1.5, 0.05)
	assertApprox(t, "polygon tri area", contourNetArea(byID["tri"].Contours[0]), 6, 1e-4)
	assertApprox(t, "polyline area", contourNetArea(byID["poly_open"].Contours[0]), 4, 1e-4)
	// 72pt = 96px, 1in = 96px -> area = 96*96 = 9216.
	assertApprox(t, "units rect area", contourNetArea(byID["units"].Contours[0]), 96*96, 1e-2)
}

func TestSVGNestedTransformsAndReflection(t *testing.T) {
	svg := `<svg xmlns="http://www.w3.org/2000/svg">
		<g transform="translate(10, 20) scale(2, 3)">
			<g transform="rotate(90, 1, 1)">
				<rect id="composed" x="0" y="0" width="2" height="2"/>
			</g>
		</g>
		<g transform="skewX(45)">
			<circle id="sheared_circle" cx="0" cy="0" r="2"/>
		</g>
		<g transform="skewY(30) matrix(2, 0, 0, 0.5, 5, -5)">
			<rect id="mat_rect" x="0" y="0" width="4" height="4"/>
		</g>
		<g transform="scale(-1, 1)">
			<path id="mirrored_ring" fill-rule="nonzero" d="M 0 0 H 10 V 10 H 0 Z M 2 2 V 8 H 8 V 2 Z"/>
		</g>
	</svg>`

	shapes, err := csg.LoadSVGBytes([]byte(svg), csg.SVGOptions{CurveTolerance: 0.005})
	if err != nil {
		t.Fatalf("LoadSVGBytes: %v", err)
	}
	byID := make(map[string]csg.SVGShape, len(shapes))
	for _, s := range shapes {
		byID[s.ID] = s
	}

	// Rect 2x2 rotated 90 deg around (1,1) stays [0,2]x[0,2], scaled (2,3) -> [0,4]x[0,6],
	// translated (10,20) -> [10,14]x[20,26], Y-flipped -> X in [10,14], Y in [-26,-20].
	comp := byID["composed"].Contours[0]
	assertContourWinding(t, "composed", comp)
	assertApprox(t, "composed area", contourNetArea(comp), 24, 1e-4)
	minX, maxX := math.Inf(1), math.Inf(-1)
	minY, maxY := math.Inf(1), math.Inf(-1)
	for _, p := range comp.Outer {
		minX, maxX = min(minX, float64(p.X)), max(maxX, float64(p.X))
		minY, maxY = min(minY, float64(p.Y)), max(maxY, float64(p.Y))
	}
	assertApprox(t, "composed minX", minX, 10, 1e-4)
	assertApprox(t, "composed maxX", maxX, 14, 1e-4)
	assertApprox(t, "composed minY", minY, -26, 1e-4)
	assertApprox(t, "composed maxY", maxY, -20, 1e-4)

	// Pure shear (det == 1) preserves circle area exactly (4*pi).
	assertApprox(t, "sheared circle area", contourNetArea(byID["sheared_circle"].Contours[0]), 4*math.Pi, 0.06)
	// skewY (det=1) * matrix(2,0,0,0.5) (det=1) preserves 4x4 rect area == 16.
	assertApprox(t, "matrix rect area", contourNetArea(byID["mat_rect"].Contours[0]), 16, 1e-4)

	// Negative-scale reflection preserves hole nesting and outputs CCW outer + CW hole + watertight solid.
	mir := byID["mirrored_ring"]
	if len(mir.Contours) != 1 || len(mir.Contours[0].Holes) != 1 {
		t.Fatalf("mirrored ring contours=%d holes=%d, want 1 and 1", len(mir.Contours), len(mir.Contours[0].Holes))
	}
	assertContourWinding(t, "mirrored_ring", mir.Contours[0])
	solid, err := mir.Extrude(2)
	if err != nil {
		t.Fatalf("mirrored_ring Extrude: %v", err)
	}
	res := solid.ToMesh()
	assertValidMesh(t, res)
	if euler := assertClosedConsistentlyWound(t, "mirrored_ring", res.Mesh); euler != 0 {
		t.Errorf("mirrored_ring Euler = %d, want 0 (genus 1)", euler)
	}
	assertApprox(t, "mirrored_ring volume", res.Volume(), (100-36)*2, 1e-3)

	// Verify Scale and KeepYDown options.
	yDown, err := csg.LoadSVGBytes([]byte(`<svg><rect x="0" y="2" width="4" height="6"/></svg>`), csg.SVGOptions{
		Scale:     0.5,
		KeepYDown: true,
	})
	if err != nil {
		t.Fatalf("KeepYDown: %v", err)
	}
	var yMin, yMax float64 = math.Inf(1), math.Inf(-1)
	for _, p := range yDown[0].Contours[0].Outer {
		yMin, yMax = min(yMin, float64(p.Y)), max(yMax, float64(p.Y))
	}
	assertApprox(t, "KeepYDown minY", yMin, 1.0, 1e-5)
	assertApprox(t, "KeepYDown maxY", yMax, 4.0, 1e-5)
}

func TestSVGFillRulesAndMultiLevelNesting(t *testing.T) {
	// Same-winding concentric squares: outer [0,10]^2 CW (in Y-down), inner [2,8]^2 CW (same winding).
	sameWindD := "M 0 0 H 10 V 10 H 0 Z M 2 2 H 8 V 8 H 2 Z"
	// Opposite-winding concentric squares: outer CW, inner CCW.
	oppWindD := "M 0 0 H 10 V 10 H 0 Z M 2 2 V 8 H 8 V 2 Z"

	// 1. Same winding: evenodd creates a hole, nonzero stays solid!
	eoSame, err := csg.ParseSVGPath(sameWindD, csg.SVGOptions{DefaultFillRule: csg.SVGFillEvenOdd})
	if err != nil {
		t.Fatalf("evenodd same: %v", err)
	}
	if len(eoSame) != 1 || len(eoSame[0].Holes) != 1 {
		t.Fatalf("evenodd same: contours=%d holes=%d, want 1 and 1", len(eoSame), len(eoSame[0].Holes))
	}
	assertApprox(t, "evenodd same area", contourNetArea(eoSame[0]), 100-36, 1e-4)

	nzSame, err := csg.ParseSVGPath(sameWindD, csg.SVGOptions{DefaultFillRule: csg.SVGFillNonZero})
	if err != nil {
		t.Fatalf("nonzero same: %v", err)
	}
	if len(nzSame) != 1 || len(nzSame[0].Holes) != 0 {
		t.Fatalf("nonzero same: contours=%d holes=%d, want 1 and 0 (solid)", len(nzSame), len(nzSame[0].Holes))
	}
	assertApprox(t, "nonzero same area", contourNetArea(nzSame[0]), 100, 1e-4)

	// 2. Opposite winding (letter "O"): hollow under BOTH nonzero and evenodd.
	for _, rule := range []csg.SVGFillRule{csg.SVGFillNonZero, csg.SVGFillEvenOdd} {
		c, err := csg.ParseSVGPath(oppWindD, csg.SVGOptions{DefaultFillRule: rule})
		if err != nil {
			t.Fatalf("%s opp: %v", rule, err)
		}
		if len(c) != 1 || len(c[0].Holes) != 1 {
			t.Fatalf("%s opp: contours=%d holes=%d, want 1 and 1", rule, len(c), len(c[0].Holes))
		}
		assertContourWinding(t, rule.String()+" opp", c[0])
		assertApprox(t, rule.String()+" opp area", contourNetArea(c[0]), 64, 1e-4)
	}

	// 3. 3-ring bullseye (island inside a hole inside an outer loop):
	// Outer [0,20]^2 (+), middle [3,17]^2 (-), inner island [7,13]^2 (+) OR (-).
	for _, tc := range []struct {
		name string
		d    string
		rule csg.SVGFillRule
	}{
		{
			name: "evenodd_3ring",
			d:    "M0 0 H20 V20 H0 Z M3 3 H17 V17 H3 Z M7 7 H13 V13 H7 Z",
			rule: csg.SVGFillEvenOdd,
		},
		{
			name: "nonzero_3ring_pos_neg_pos",
			d:    "M0 0 H20 V20 H0 Z M3 3 V17 H17 V3 Z M7 7 H13 V13 H7 Z",
			rule: csg.SVGFillNonZero,
		},
		{
			name: "nonzero_3ring_pos_neg_neg",
			d:    "M0 0 H20 V20 H0 Z M3 3 V17 H17 V3 Z M7 7 V13 H13 V7 Z",
			rule: csg.SVGFillNonZero,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			svg := fmt.Sprintf(`<svg><path fill-rule="%s" d="%s"/></svg>`, tc.rule.String(), tc.d)
			shapes, err := csg.LoadSVGBytes([]byte(svg), csg.SVGOptions{})
			if err != nil {
				t.Fatalf("LoadSVGBytes: %v", err)
			}
			if len(shapes) != 1 || len(shapes[0].Contours) != 2 {
				t.Fatalf("got %d shapes / %d contours, want 1 shape with 2 contours (outer ring + inner island)", len(shapes), len(shapes[0].Contours))
			}
			if len(shapes[0].Contours[0].Holes) != 1 || len(shapes[0].Contours[1].Holes) != 0 {
				t.Fatalf("hole counts = [%d, %d], want [1, 0]", len(shapes[0].Contours[0].Holes), len(shapes[0].Contours[1].Holes))
			}
			for ci, c := range shapes[0].Contours {
				assertContourWinding(t, fmt.Sprintf("%s[%d]", tc.name, ci), c)
			}
			solid, err := shapes[0].Extrude(1.5)
			if err != nil {
				t.Fatalf("Extrude: %v", err)
			}
			res := solid.ToMesh()
			assertValidMesh(t, res)
			// Outer ring (genus 1, Euler 0) + inner island (genus 0, Euler 2) => total Euler = 2.
			if euler := assertClosedConsistentlyWound(t, tc.name, res.Mesh); euler != 2 {
				t.Errorf("Euler = %d, want 2", euler)
			}
			wantArea := 20*20 - 14*14 + 6*6 // 400 - 196 + 36 = 240
			assertApprox(t, "3-ring volume", res.Volume(), float64(wantArea)*1.5, 1e-2)

			flatMesh, err := shapes[0].ShapeMesh()
			if err != nil {
				t.Fatalf("ShapeMesh: %v", err)
			}
			if err := flatMesh.Validate(); err != nil {
				t.Fatalf("ShapeMesh Validate: %v", err)
			}
			assertApprox(t, "3-ring ShapeMesh area", meshArea2D(flatMesh), float64(wantArea), 1e-2)
		})
	}

	// 4. Nonzero 4-ring nesting (+1, +1, -1, -1): middle two loops are redundant
	// solid-inside-solid (+1 -> +2 -> +1), while innermost (-1 -> 0) carves a hole
	// directly inside the outermost loop!
	d4 := "M0 0 H20 V20 H0 Z M2 2 H18 V18 H2 Z M4 4 V16 H16 V4 Z M6 6 V14 H14 V6 Z"
	c4, err := csg.ParseSVGPath(d4, csg.SVGOptions{DefaultFillRule: csg.SVGFillNonZero})
	if err != nil {
		t.Fatalf("4-ring nonzero: %v", err)
	}
	if len(c4) != 1 || len(c4[0].Holes) != 1 {
		t.Fatalf("4-ring nonzero: contours=%d holes=%d, want 1 and 1", len(c4), len(c4[0].Holes))
	}
	assertApprox(t, "4-ring nonzero net area", contourNetArea(c4[0]), 20*20-8*8, 1e-4)

	// 5. Multiple disjoint holes inside one outer contour (genus 2, Euler = -2).
	twoHolesD := "M 0 0 H 12 V 6 H 0 Z M 1 1 V 5 H 5 V 1 Z M 7 1 V 5 H 11 V 1 Z"
	c2h, err := csg.ParseSVGPath(twoHolesD, csg.SVGOptions{})
	if err != nil {
		t.Fatalf("two holes: %v", err)
	}
	if len(c2h) != 1 || len(c2h[0].Holes) != 2 {
		t.Fatalf("two holes: contours=%d holes=%d, want 1 and 2", len(c2h), len(c2h[0].Holes))
	}
	s2h, err := c2h[0].Extrude(1.0)
	if err != nil {
		t.Fatalf("two holes Extrude: %v", err)
	}
	res2h := s2h.ToMesh()
	if euler := assertClosedConsistentlyWound(t, "two holes", res2h.Mesh); euler != -2 {
		t.Errorf("two holes Euler = %d, want -2", euler)
	}
	assertApprox(t, "two holes volume", res2h.Volume(), 12*6-16-16, 1e-3)
}

func TestSVGStylesInheritanceAndSkippedContainers(t *testing.T) {
	svg := `<?xml version="1.0" encoding="UTF-8"?>
	<!-- comment with <!ENTITY fake "ignored"> -->
	<svg xmlns="http://www.w3.org/2000/svg" xmlns:inkscape="http://www.inkscape.org/namespaces/inkscape">
		<title>Ignored Title</title>
		<desc>Ignored Desc</desc>
		<metadata><rect width="10" height="10"/></metadata>
		<style>.unused { fill: red; }</style>
		<defs>
			<rect id="in_defs" width="10" height="10" fill="red"/>
			<clipPath id="clip"><rect width="5" height="5"/></clipPath>
			<mask id="m"><circle r="5"/></mask>
			<symbol id="sym"><rect width="5" height="5"/></symbol>
		</defs>
		<inkscape:namedview><rect width="10" height="10"/></inkscape:namedview>

		<g opacity="0.5" fill="#ff8000" fill-rule="evenodd">
			<rect id="inherited" x="0" y="0" width="2" height="2" fill-opacity="0.5"/>
			<rect id="style_override" x="3" y="0" width="2" height="2" fill="blue" style="fill: rgb(0, 255, 128) !important; fill-opacity: 0.8; opacity: 0.5"/>
			<rect id="fill_none" x="6" y="0" width="2" height="2" fill="none"/>
			<rect id="fill_transparent" x="9" y="0" width="2" height="2" fill="transparent"/>
		</g>

		<g visibility="hidden">
			<rect id="hidden_child" x="0" y="3" width="2" height="2"/>
			<rect id="visible_override" x="3" y="3" width="2" height="2" visibility="visible" fill="rgba(255, 0, 0, 0.5)"/>
		</g>

		<g display="none">
			<rect id="display_none_child" x="0" y="6" width="2" height="2" display="inline"/>
		</g>

		<g color="rebeccapurple">
			<rect id="current_color" x="0" y="9" width="2" height="2" fill="currentColor"/>
			<rect id="css4_rgb" x="3" y="9" width="2" height="2" fill="rgb(100% 50% 0% / 50%)"/>
			<rect id="hsl_green" x="6" y="9" width="2" height="2" fill="hsl(120, 100%, 50%)"/>
			<rect id="hex8" x="9" y="9" width="2" height="2" fill="#33669980"/>
		</g>
	</svg>`

	shapes, err := csg.LoadSVG(strings.NewReader(svg), csg.SVGOptions{})
	if err != nil {
		t.Fatalf("LoadSVG: %v", err)
	}
	byID := make(map[string]csg.SVGShape, len(shapes))
	for _, s := range shapes {
		byID[s.ID] = s
	}
	if len(shapes) != 7 {
		t.Fatalf("got %d shapes (%v), want 7", len(shapes), shapes)
	}

	// inherited: fill=#ff8000, groupOpacity=0.5, fillOpacity=0.5 => effOpacity=0.25, alpha=0.25, fillRule=evenodd.
	inh := byID["inherited"]
	assertApprox(t, "inherited R", float64(inh.FillColor.X), 1.0, 1e-4)
	assertApprox(t, "inherited G", float64(inh.FillColor.Y), 128.0/255.0, 1e-4)
	assertApprox(t, "inherited B", float64(inh.FillColor.Z), 0.0, 1e-4)
	assertApprox(t, "inherited A", float64(inh.FillColor.W), 0.25, 1e-4)
	assertApprox(t, "inherited FillOpacity", float64(inh.FillOpacity), 0.25, 1e-4)
	if inh.FillRule != csg.SVGFillEvenOdd {
		t.Errorf("inherited FillRule = %v, want evenodd", inh.FillRule)
	}
	lin := inh.LinearFillColor()
	assertApprox(t, "linear G < sRGB G", float64(lin.Y), math.Pow((128.0/255.0+0.055)/1.055, 2.4), 1e-4)
	assertApprox(t, "linear alpha preserved", float64(lin.W), 0.25, 1e-4)

	// style_override: inline style overrides fill="blue"; groupOpacity = 0.5*0.5 = 0.25, fillOpacity = 0.8 => 0.2.
	ov := byID["style_override"]
	assertApprox(t, "override R", float64(ov.FillColor.X), 0.0, 1e-4)
	assertApprox(t, "override G", float64(ov.FillColor.Y), 1.0, 1e-4)
	assertApprox(t, "override B", float64(ov.FillColor.Z), 128.0/255.0, 1e-4)
	assertApprox(t, "override A", float64(ov.FillColor.W), 0.2, 1e-4)

	// visibility="visible" overrides hidden parent; display="none" parent hides all children.
	if _, ok := byID["hidden_child"]; ok {
		t.Errorf("hidden_child should not be emitted")
	}
	if _, ok := byID["display_none_child"]; ok {
		t.Errorf("display_none_child should not be emitted")
	}
	vo, ok := byID["visible_override"]
	if !ok {
		t.Fatalf("visible_override should be emitted")
	}
	assertApprox(t, "visible_override A", float64(vo.FillColor.W), 0.5, 1e-4)

	// currentColor = rebeccapurple (#663399)
	cc := byID["current_color"]
	assertApprox(t, "rebeccapurple R", float64(cc.FillColor.X), 0x66/255.0, 1e-4)
	assertApprox(t, "rebeccapurple G", float64(cc.FillColor.Y), 0x33/255.0, 1e-4)
	assertApprox(t, "rebeccapurple B", float64(cc.FillColor.Z), 0x99/255.0, 1e-4)

	// css4_rgb: rgb(100% 50% 0% / 50%)
	c4 := byID["css4_rgb"]
	assertApprox(t, "css4_rgb R", float64(c4.FillColor.X), 1.0, 1e-4)
	assertApprox(t, "css4_rgb G", float64(c4.FillColor.Y), 0.5, 1e-4)
	assertApprox(t, "css4_rgb B", float64(c4.FillColor.Z), 0.0, 1e-4)
	assertApprox(t, "css4_rgb A", float64(c4.FillColor.W), 0.5, 1e-4)

	// hsl(120, 100%, 50%) = pure green
	hg := byID["hsl_green"]
	assertApprox(t, "hsl_green R", float64(hg.FillColor.X), 0.0, 1e-4)
	assertApprox(t, "hsl_green G", float64(hg.FillColor.Y), 1.0, 1e-4)
	assertApprox(t, "hsl_green B", float64(hg.FillColor.Z), 0.0, 1e-4)

	// #33669980
	h8 := byID["hex8"]
	assertApprox(t, "hex8 R", float64(h8.FillColor.X), 0x33/255.0, 1e-4)
	assertApprox(t, "hex8 A", float64(h8.FillColor.W), 0x80/255.0, 1e-4)
}

func TestSVGLoadFSExtrudeShapesBevelAndGLB(t *testing.T) {
	fsys := fstest.MapFS{
		"icons/badge.svg": &fstest.MapFile{
			Data: []byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 10 10">
				<path id="washer" fill="#cc3300" fill-rule="evenodd" d="M 0 0 H 4 V 4 H 0 Z M 1 1 H 3 V 3 H 1 Z"/>
				<circle id="dot" cx="7" cy="2" r="1.5" fill="#0066cc"/>
			</svg>`),
		},
	}

	shapes, err := csg.LoadSVGFS(fsys, "icons/badge.svg", csg.SVGOptions{CurveTolerance: 0.005})
	if err != nil {
		t.Fatalf("LoadSVGFS: %v", err)
	}
	if len(shapes) != 2 {
		t.Fatalf("got %d shapes, want 2", len(shapes))
	}

	// Extrude all shapes with distinct material IDs and verify SubMeshes + GLB export.
	solid, err := csg.ExtrudeSVGShapes(shapes, 0.5)
	if err != nil {
		t.Fatalf("ExtrudeSVGShapes: %v", err)
	}
	res := solid.ToMesh()
	assertValidMesh(t, res)
	// Washer (Euler 0) + disc (Euler 2) = Euler 2, watertight.
	if euler := assertClosedConsistentlyWound(t, "badge", res.Mesh); euler != 2 {
		t.Errorf("badge Euler = %d, want 2", euler)
	}
	wantVol := (16.0-4.0)*0.5 + (math.Pi*1.5*1.5)*0.5
	assertApprox(t, "badge volume", res.Volume(), wantVol, 0.05)

	subs := res.SubMeshes()
	if len(subs) != 2 || subs[0].MaterialID != 0 || subs[1].MaterialID != 1 {
		t.Fatalf("SubMeshes = %d, want 2 materials (0 and 1)", len(subs))
	}

	mats := make([]csg.GLBMaterial, len(shapes))
	for i, sh := range shapes {
		mats[i] = csg.GLBMaterial{Name: sh.ID, BaseColor: sh.LinearFillColor(), Roughness: 0.8}
	}
	glbBytes, err := csg.EncodeGLB(res, csg.GLBOptions{Name: "badge", Materials: mats})
	if err != nil {
		t.Fatalf("EncodeGLB: %v", err)
	}
	if len(glbBytes) < 20 || string(glbBytes[:4]) != "glTF" {
		t.Fatalf("unexpected GLB header")
	}

	// Verify Polygon bevel interop on extracted SVG washer contour.
	poly := shapes[0].Contours[0].Polygon()
	poly.Depth = 0.6
	poly.BevelThickness = 0.1
	poly.BevelSize = 0.1
	poly.BevelSegments = 2
	beveled, err := poly.Build()
	if err != nil {
		t.Fatalf("beveled SVG polygon Build: %v", err)
	}
	bRes := beveled.ToMesh()
	assertValidMesh(t, bRes)
	if euler := assertClosedConsistentlyWound(t, "beveled washer", bRes.Mesh); euler != 0 {
		t.Errorf("beveled washer Euler = %d, want 0", euler)
	}
}

func TestSVGSecurityAndInvalidInputs(t *testing.T) {
	// Malformed XML & XXE / ENTITY rejection.
	xxe := `<?xml version="1.0"?>
	<!DOCTYPE svg [
		<!ENTITY lol "lololololol">
	]>
	<svg><rect width="10" height="10"/></svg>`
	if _, err := csg.LoadSVGBytes([]byte(xxe), csg.SVGOptions{}); !errors.Is(err, csg.ErrInvalidInput) {
		t.Errorf("XXE/ENTITY err = %v, want ErrInvalidInput", err)
	}

	badInputs := []struct {
		name string
		data string
	}{
		{"empty", ""},
		{"not_svg_root", `<html><body></body></html>`},
		{"unclosed_xml", `<svg><rect width="10" height="10">`},
		{"trailing_root", `<svg></svg><svg></svg>`},
		{"negative_rect", `<svg><rect width="-5" height="5"/></svg>`},
		{"negative_circle", `<svg><circle r="-1"/></svg>`},
		{"negative_ellipse", `<svg><ellipse rx="2" ry="-1"/></svg>`},
		{"odd_polygon_points", `<svg><polygon points="0 0 10 0 5"/></svg>`},
		{"nan_coord", `<svg><rect x="NaN" width="10" height="10"/></svg>`},
		{"inf_coord", `<svg><rect x="Inf" width="10" height="10"/></svg>`},
		{"huge_coord", `<svg><rect x="1e20" width="10" height="10"/></svg>`},
		{"unknown_transform", `<svg><g transform="perspective(10)"><rect width="5" height="5"/></g></svg>`},
		{"singular_skewX", `<svg><g transform="skewX(90)"><rect width="5" height="5"/></g></svg>`},
		{"unclosed_transform", `<svg><g transform="translate(10, 20"><rect width="5" height="5"/></g></svg>`},
		{"bad_fill", `<svg><rect width="5" height="5" fill="#zzzzzz"/></svg>`},
		{"bad_fill_rule", `<svg><rect width="5" height="5" fill-rule="bogus"/></svg>`},
		{"nan_opacity", `<svg><rect width="5" height="5" opacity="NaN"/></svg>`},
		{"path_no_leading_m", `<svg><path d="L 10 10"/></svg>`},
		{"path_unknown_cmd", `<svg><path d="M 0 0 X 10 10"/></svg>`},
		{"path_bad_arc_flag", `<svg><path d="M 0 0 A 5 5 0 2 0 10 0"/></svg>`},
		{"path_z_then_num", `<svg><path d="M 0 0 L 10 0 L 10 10 Z 5 5"/></svg>`},
		{"path_double_comma", `<svg><path d="M 0,,0 L 10 0 L 10 10 Z"/></svg>`},
	}
	for _, tc := range badInputs {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := csg.LoadSVGBytes([]byte(tc.data), csg.SVGOptions{}); !errors.Is(err, csg.ErrInvalidInput) {
				t.Errorf("%s: err = %v, want ErrInvalidInput", tc.name, err)
			}
		})
	}

	// Nil reader / nil FS / invalid SVGOptions.
	if _, err := csg.LoadSVG(nil, csg.SVGOptions{}); !errors.Is(err, csg.ErrInvalidInput) {
		t.Errorf("nil reader err = %v, want ErrInvalidInput", err)
	}
	if _, err := csg.LoadSVGFS(nil, "a.svg", csg.SVGOptions{}); !errors.Is(err, csg.ErrInvalidInput) {
		t.Errorf("nil FS err = %v, want ErrInvalidInput", err)
	}
	if _, err := csg.ParseSVGPath("M0 0 H1 V1 Z", csg.SVGOptions{Scale: -1}); !errors.Is(err, csg.ErrInvalidInput) {
		t.Errorf("negative scale err = %v, want ErrInvalidInput", err)
	}
	if _, err := csg.ParseSVGPath("M0 0 H1 V1 Z", csg.SVGOptions{CurveTolerance: float32(math.NaN())}); !errors.Is(err, csg.ErrInvalidInput) {
		t.Errorf("NaN tolerance err = %v, want ErrInvalidInput", err)
	}
	if _, err := csg.ParseSVGPath("M0 0 H1 V1 Z", csg.SVGOptions{DefaultFillRule: csg.SVGFillRule(99)}); !errors.Is(err, csg.ErrInvalidInput) {
		t.Errorf("bad fill rule err = %v, want ErrInvalidInput", err)
	}

	// Deep nesting DoS (even inside <defs>) must return ErrComplexityLimit.
	var deep strings.Builder
	deep.WriteString(`<svg><defs>`)
	for range 80 {
		deep.WriteString(`<g>`)
	}
	deep.WriteString(`<rect width="1" height="1"/>`)
	for range 80 {
		deep.WriteString(`</g>`)
	}
	deep.WriteString(`</defs></svg>`)
	if _, err := csg.LoadSVGBytes([]byte(deep.String()), csg.SVGOptions{}); !errors.Is(err, csg.ErrComplexityLimit) {
		t.Errorf("deep nesting err = %v, want ErrComplexityLimit", err)
	}

	// Too many elements DoS must return ErrComplexityLimit.
	var many strings.Builder
	many.WriteString(`<svg>`)
	for range 4200 {
		many.WriteString(`<rect width="1" height="1"/>`)
	}
	many.WriteString(`</svg>`)
	if _, err := csg.LoadSVGBytes([]byte(many.String()), csg.SVGOptions{}); !errors.Is(err, csg.ErrComplexityLimit) {
		t.Errorf("too many elements err = %v, want ErrComplexityLimit", err)
	}

	// Oversized input (> 4 MiB) must return ErrComplexityLimit.
	huge := append([]byte("<svg><!--"), bytes.Repeat([]byte("a"), 4<<20+16)...)
	huge = append(huge, []byte("--></svg>")...)
	if _, err := csg.LoadSVG(bytes.NewReader(huge), csg.SVGOptions{}); !errors.Is(err, csg.ErrComplexityLimit) {
		t.Errorf("oversized input err = %v, want ErrComplexityLimit", err)
	}

	// Point budget exceeded on huge curve flattening must return ErrComplexityLimit.
	var manyCircles strings.Builder
	manyCircles.WriteString(`<svg>`)
	for range 400 {
		manyCircles.WriteString(`<circle cx="0" cy="0" r="1000"/>`)
	}
	manyCircles.WriteString(`</svg>`)
	if _, err := csg.LoadSVGBytes([]byte(manyCircles.String()), csg.SVGOptions{CurveTolerance: 0.001}); !errors.Is(err, csg.ErrComplexityLimit) {
		t.Errorf("point budget err = %v, want ErrComplexityLimit", err)
	}
}

func TestSVGDeterminism(t *testing.T) {
	svg := `<svg xmlns="http://www.w3.org/2000/svg">
		<g transform="translate(3, 5) rotate(22.5) scale(1.2, 0.9)">
			<path fill="#114488" fill-rule="evenodd" d="M0 0 C5 0 10 5 10 10 S5 20 0 20 A10 10 0 010 0 Z M2 6 H8 V14 H2 Z"/>
		</g>
	</svg>`
	s1, err := csg.LoadSVGBytes([]byte(svg), csg.SVGOptions{CurveTolerance: 0.01})
	if err != nil {
		t.Fatalf("first LoadSVGBytes: %v", err)
	}
	s2, err := csg.LoadSVGBytes([]byte(svg), csg.SVGOptions{CurveTolerance: 0.01})
	if err != nil {
		t.Fatalf("second LoadSVGBytes: %v", err)
	}
	if len(s1) != len(s2) || len(s1[0].Contours) != len(s2[0].Contours) {
		t.Fatalf("non-deterministic shape/contour count")
	}
	if fmt.Sprintf("%v", s1[0].Contours) != fmt.Sprintf("%v", s2[0].Contours) {
		t.Fatalf("non-deterministic SVG contours")
	}
}

func TestSVGReviewRegressions(t *testing.T) {
	// 1. Chained url()url() fallback DoS must be rejected in O(1) without deep recursion;
	// valid url(#grad) defaults to opaque black and url(#grad) #ff0000 uses the fallback color.
	t.Run("url_fallback_and_dos", func(t *testing.T) {
		chained := `<svg><rect width="4" height="4" fill="` + strings.Repeat("url()", 100000) + `"/></svg>`
		if _, err := csg.LoadSVGBytes([]byte(chained), csg.SVGOptions{}); !errors.Is(err, csg.ErrInvalidInput) {
			t.Fatalf("chained url() err = %v, want ErrInvalidInput", err)
		}

		svg := `<svg>
			<rect id="grad_default" width="2" height="2" fill="url(#g1)"/>
			<rect id="grad_fallback" width="2" height="2" fill="url(#g1) #ff0000"/>
		</svg>`
		shapes, err := csg.LoadSVGBytes([]byte(svg), csg.SVGOptions{})
		if err != nil {
			t.Fatalf("url grad LoadSVGBytes: %v", err)
		}
		if len(shapes) != 2 {
			t.Fatalf("got %d shapes, want 2", len(shapes))
		}
		// Default opaque black.
		assertApprox(t, "grad_default R", float64(shapes[0].FillColor.X), 0, 1e-5)
		assertApprox(t, "grad_default G", float64(shapes[0].FillColor.Y), 0, 1e-5)
		assertApprox(t, "grad_default B", float64(shapes[0].FillColor.Z), 0, 1e-5)
		assertApprox(t, "grad_default A", float64(shapes[0].FillColor.W), 1, 1e-5)
		// Fallback #ff0000.
		assertApprox(t, "grad_fallback R", float64(shapes[1].FillColor.X), 1, 1e-5)
		assertApprox(t, "grad_fallback G", float64(shapes[1].FillColor.Y), 0, 1e-5)
		assertApprox(t, "grad_fallback B", float64(shapes[1].FillColor.Z), 0, 1e-5)
		assertApprox(t, "grad_fallback A", float64(shapes[1].FillColor.W), 1, 1e-5)
	})

	// 2. Arc sweep=0 vs sweep=1 midpoint Y-sign under both KeepYDown=false and KeepYDown=true,
	// plus tiny-scale (1e-8 scaled by 1e8) and huge-radius (1e80) flat arcs.
	t.Run("arc_sweep_and_extreme_scales", func(t *testing.T) {
		extremeY := func(pts []math3d.Vec2) (minY, maxY float64) {
			minY, maxY = math.Inf(1), math.Inf(-1)
			for _, p := range pts {
				minY = min(minY, float64(p.Y))
				maxY = max(maxY, float64(p.Y))
			}
			return
		}
		// Semicircle from (0,0) to (10,0) with r=5:
		// In SVG Y-down: sweep=1 passes through (5, -5), sweep=0 passes through (5, +5).
		// With KeepYDown=false (default Y-up): sweep=1 -> Y=+5 (>0), sweep=0 -> Y=-5 (<0).
		for _, tc := range []struct {
			name      string
			d         string
			keepYDown bool
			wantMinY  float64
			wantMaxY  float64
		}{
			{"sweep1_yup", "M 0 0 A 5 5 0 0 1 10 0 Z", false, 0, 5},
			{"sweep0_yup", "M 0 0 A 5 5 0 0 0 10 0 Z", false, -5, 0},
			{"sweep1_ydown", "M 0 0 A 5 5 0 0 1 10 0 Z", true, -5, 0},
			{"sweep0_ydown", "M 0 0 A 5 5 0 0 0 10 0 Z", true, 0, 5},
		} {
			c, err := csg.ParseSVGPath(tc.d, csg.SVGOptions{CurveTolerance: 0.01, KeepYDown: tc.keepYDown})
			if err != nil {
				t.Fatalf("%s: %v", tc.name, err)
			}
			if len(c) != 1 {
				t.Fatalf("%s: got %d contours, want 1", tc.name, len(c))
			}
			gotMinY, gotMaxY := extremeY(c[0].Outer)
			assertApprox(t, tc.name+" minY", gotMinY, tc.wantMinY, 0.05)
			assertApprox(t, tc.name+" maxY", gotMaxY, tc.wantMaxY, 0.05)
		}

		// Tiny-scale 1e-8 circle scaled up by 1e8 -> unit circle area = pi.
		tinySVG := `<svg><g transform="scale(1e8)"><path d="M -1e-8 0 A 1e-8 1e-8 0 0 1 1e-8 0 A 1e-8 1e-8 0 0 1 -1e-8 0 Z"/></g></svg>`
		tinyShapes, err := csg.LoadSVGBytes([]byte(tinySVG), csg.SVGOptions{CurveTolerance: 0.005})
		if err != nil {
			t.Fatalf("tiny arc: %v", err)
		}
		if len(tinyShapes) != 1 || len(tinyShapes[0].Contours) != 1 {
			t.Fatalf("tiny arc shapes=%d, want 1", len(tinyShapes))
		}
		assertApprox(t, "tiny arc scaled circle area", contourNetArea(tinyShapes[0].Contours[0]), math.Pi, 0.05)

		// Huge-radius (1e80) flat arc collapses cleanly to a straight chord without NaN/Inf overflow.
		hugeArc, err := csg.ParseSVGPath("M 0 0 A 1e80 1e80 0 0 1 4 0 L 4 3 Z", csg.SVGOptions{})
		if err != nil {
			t.Fatalf("huge-radius arc: %v", err)
		}
		if len(hugeArc) != 1 {
			t.Fatalf("huge-radius arc contours=%d, want 1", len(hugeArc))
		}
		assertApprox(t, "huge-radius flat arc triangle area", contourNetArea(hugeArc[0]), 6.0, 1e-3)
	})

	// 3. Path state transitions: m after Z (offset from subStart), Z followed directly
	// by L/H/V/C/A, and S after Q / T after C reflection resets.
	t.Run("path_state_transitions", func(t *testing.T) {
		// m after Z is relative to previous subpath's subStart (10, 10), not (0, 0):
		// second square starts at (16, 10) spanning X in [16, 20].
		c, err := csg.ParseSVGPath("M 10 10 H 14 V 14 H 10 Z m 6 0 h 4 v 4 h -4 z", csg.SVGOptions{})
		if err != nil {
			t.Fatalf("m after Z: %v", err)
		}
		if len(c) != 2 {
			t.Fatalf("m after Z contours=%d, want 2", len(c))
		}
		minX, maxX := math.Inf(1), math.Inf(-1)
		for _, p := range c[1].Outer {
			minX = min(minX, float64(p.X))
			maxX = max(maxX, float64(p.X))
		}
		assertApprox(t, "m after Z second minX", minX, 16, 1e-4)
		assertApprox(t, "m after Z second maxX", maxX, 20, 1e-4)

		// Z followed directly by L, H, V, C, and A without a new M starts each subpath at subStart.
		for _, tc := range []struct {
			name string
			d    string
		}{
			{"Z_then_L", "M 0 0 H 2 V 2 H 0 Z L -2 0 L -2 -2 Z"},
			{"Z_then_H", "M 0 0 H 2 V 2 H 0 Z H -2 V -2 Z"},
			{"Z_then_V", "M 0 0 H 2 V 2 H 0 Z V -2 H -2 Z"},
			{"Z_then_C", "M 0 0 H 2 V 2 H 0 Z C -1 -2 -3 -2 -4 0 Z"},
			{"Z_then_A", "M 0 0 H 2 V 2 H 0 Z A 2 2 0 0 1 -4 0 Z"},
		} {
			res, err := csg.ParseSVGPath(tc.d, csg.SVGOptions{CurveTolerance: 0.02})
			if err != nil {
				t.Fatalf("%s: %v", tc.name, err)
			}
			if len(res) != 2 {
				t.Fatalf("%s: got %d contours, want 2", tc.name, len(res))
			}
		}

		// S after Q must NOT reflect Q's control point (p1 resets to cur).
		sAfterQ, err := csg.ParseSVGPath("M 0 0 Q 2 10 4 0 S 6 0 8 0 L 8 -4 L 0 -4 Z", csg.SVGOptions{CurveTolerance: 0.01})
		if err != nil {
			t.Fatalf("S after Q: %v", err)
		}
		sRef, err := csg.ParseSVGPath("M 0 0 Q 2 10 4 0 C 4 0 6 0 8 0 L 8 -4 L 0 -4 Z", csg.SVGOptions{CurveTolerance: 0.01})
		if err != nil {
			t.Fatalf("S after Q ref: %v", err)
		}
		assertApprox(t, "S after Q matches C(cur,...)", contourNetArea(sAfterQ[0]), contourNetArea(sRef[0]), 1e-3)

		// T after C must NOT reflect C's control point (p1 resets to cur).
		tAfterC, err := csg.ParseSVGPath("M 0 0 C 1 10 3 10 4 0 T 8 0 L 8 -4 L 0 -4 Z", csg.SVGOptions{CurveTolerance: 0.01})
		if err != nil {
			t.Fatalf("T after C: %v", err)
		}
		tRef, err := csg.ParseSVGPath("M 0 0 C 1 10 3 10 4 0 Q 4 0 8 0 L 8 -4 L 0 -4 Z", csg.SVGOptions{CurveTolerance: 0.01})
		if err != nil {
			t.Fatalf("T after C ref: %v", err)
		}
		assertApprox(t, "T after C matches Q(cur,...)", contourNetArea(tAfterC[0]), contourNetArea(tRef[0]), 1e-3)
	})

	// 4. Transform comma strictness, relative determinant threshold (scale(1e-9)*1e9),
	// uppercase CSS length units, negative dimensions with zero/missing sibling attr.
	t.Run("transform_units_and_negative_dims", func(t *testing.T) {
		for _, tf := range []string{
			", translate(1, 2)",
			"translate(1, 2),",
			"translate(1, 2),, scale(2)",
		} {
			svg := fmt.Sprintf(`<svg><g transform="%s"><rect width="2" height="2"/></g></svg>`, tf)
			if _, err := csg.LoadSVGBytes([]byte(svg), csg.SVGOptions{}); !errors.Is(err, csg.ErrInvalidInput) {
				t.Errorf("transform %q err = %v, want ErrInvalidInput", tf, err)
			}
		}

		// Valid single comma and adjacent transforms without comma.
		okTF, err := csg.LoadSVGBytes([]byte(`<svg><g transform="translate(1, 2), scale(2)translate(1, 0)"><rect width="1" height="1"/></g></svg>`), csg.SVGOptions{})
		if err != nil || len(okTF) != 1 {
			t.Fatalf("valid chained transform: len=%d err=%v", len(okTF), err)
		}
		assertApprox(t, "chained transform area", contourNetArea(okTF[0].Contours[0]), 4.0, 1e-4)

		// Uniformly tiny scale (det = 1e-18) must NOT be dropped as singular when scaling 1e9 rect to unit square.
		scaled, err := csg.LoadSVGBytes([]byte(`<svg><g transform="scale(1e-9)"><rect width="1e9" height="1e9"/></g></svg>`), csg.SVGOptions{})
		if err != nil {
			t.Fatalf("scale(1e-9): %v", err)
		}
		if len(scaled) != 1 {
			t.Fatalf("scale(1e-9) shapes=%d, want 1", len(scaled))
		}
		assertApprox(t, "scale(1e-9)*1e9 rect area", contourNetArea(scaled[0].Contours[0]), 1.0, 1e-4)

		// Genuinely singular scale(0, 1) is still skipped cleanly.
		sing, err := csg.LoadSVGBytes([]byte(`<svg><g transform="scale(0, 1)"><rect width="10" height="10"/></g></svg>`), csg.SVGOptions{})
		if err != nil || len(sing) != 0 {
			t.Fatalf("singular scale(0,1): shapes=%d err=%v, want 0 and nil", len(sing), err)
		}

		// Uppercase / mixed-case CSS length units (10PX, 1IN, 72PT, 2.54CM, 25.4MM).
		unitsSVG := `<svg>
			<rect id="px_in" width="10PX" height="1IN"/>
			<rect id="cm_mm" width="2.54Cm" height="25.4MM"/>
		</svg>`
		uShapes, err := csg.LoadSVGBytes([]byte(unitsSVG), csg.SVGOptions{})
		if err != nil || len(uShapes) != 2 {
			t.Fatalf("uppercase units: len=%d err=%v", len(uShapes), err)
		}
		assertApprox(t, "10PX * 1IN area", contourNetArea(uShapes[0].Contours[0]), 10*96, 1e-2)
		assertApprox(t, "2.54Cm * 25.4MM area", contourNetArea(uShapes[1].Contours[0]), 96*96, 1e-1)

		// Negative rect/ellipse/circle dimensions must fail even when sibling attr is 0 or omitted.
		for _, bad := range []string{
			`<svg><rect width="-5" height="0"/></svg>`,
			`<svg><rect width="-5"/></svg>`,
			`<svg><rect width="0" height="-5"/></svg>`,
			`<svg><rect width="0" height="0" rx="-1"/></svg>`,
			`<svg><ellipse rx="-2" ry="0"/></svg>`,
			`<svg><ellipse rx="-2"/></svg>`,
			`<svg><ellipse rx="0" ry="-2"/></svg>`,
		} {
			if _, err := csg.LoadSVGBytes([]byte(bad), csg.SVGOptions{}); !errors.Is(err, csg.ErrInvalidInput) {
				t.Errorf("%s: err = %v, want ErrInvalidInput", bad, err)
			}
		}
	})

	// 5. UTF-8 BOM, nested <svg x y>, and invalid Extrude/ExtrudeSVGShapes inputs.
	t.Run("bom_nested_svg_and_extrude_errors", func(t *testing.T) {
		bomXML := append([]byte{0xEF, 0xBB, 0xBF}, []byte(`<?xml version="1.0"?><svg><svg x="10" y="5"><rect width="2" height="3"/></svg></svg>`)...)
		shapes, err := csg.LoadSVGBytes(bomXML, csg.SVGOptions{})
		if err != nil {
			t.Fatalf("UTF-8 BOM + nested svg: %v", err)
		}
		if len(shapes) != 1 {
			t.Fatalf("got %d shapes, want 1", len(shapes))
		}
		minX, maxX, minY, maxY := math.Inf(1), math.Inf(-1), math.Inf(1), math.Inf(-1)
		for _, p := range shapes[0].Contours[0].Outer {
			minX, maxX = min(minX, float64(p.X)), max(maxX, float64(p.X))
			minY, maxY = min(minY, float64(p.Y)), max(maxY, float64(p.Y))
		}
		// Nested <svg x="10" y="5"> shifts [0,2]x[0,3] to [10,12]x[5,8], Y-flipped -> Y in [-8, -5].
		assertApprox(t, "nested svg minX", minX, 10, 1e-4)
		assertApprox(t, "nested svg maxX", maxX, 12, 1e-4)
		assertApprox(t, "nested svg minY", minY, -8, 1e-4)
		assertApprox(t, "nested svg maxY", maxY, -5, 1e-4)

		for _, d := range []float32{0, -1, float32(math.NaN()), float32(math.Inf(1))} {
			if _, err := shapes[0].Extrude(d); !errors.Is(err, csg.ErrInvalidInput) {
				t.Errorf("SVGShape.Extrude(%v) err = %v, want ErrInvalidInput", d, err)
			}
			if _, err := csg.ExtrudeSVGShapes(shapes, d); !errors.Is(err, csg.ErrInvalidInput) {
				t.Errorf("ExtrudeSVGShapes(%v) err = %v, want ErrInvalidInput", d, err)
			}
		}
		if _, err := (csg.SVGShape{}).Extrude(1); !errors.Is(err, csg.ErrInvalidInput) {
			t.Errorf("empty SVGShape.Extrude err = %v, want ErrInvalidInput", err)
		}
		if _, err := (csg.SVGShape{}).ShapeMesh(); !errors.Is(err, csg.ErrInvalidInput) {
			t.Errorf("empty SVGShape.ShapeMesh err = %v, want ErrInvalidInput", err)
		}
		if _, err := csg.ExtrudeSVGShapes(nil, 1); !errors.Is(err, csg.ErrInvalidInput) {
			t.Errorf("ExtrudeSVGShapes(nil) err = %v, want ErrInvalidInput", err)
		}
		if _, err := csg.ExtrudeSVGShapes([]csg.SVGShape{{}}, 1); !errors.Is(err, csg.ErrInvalidInput) {
			t.Errorf("ExtrudeSVGShapes(empty contours) err = %v, want ErrInvalidInput", err)
		}
	})
}

func FuzzLoadSVG(f *testing.F) {
	f.Add(`<svg><rect x="0" y="0" width="10" height="5" rx="1"/></svg>`, float32(1), float32(0.05), uint8(0))
	f.Add(`<svg><path fill-rule="evenodd" d="M0 0H10V10H0ZM2 2H8V8H2Z"/></svg>`, float32(0.5), float32(0.02), uint8(1))
	f.Add(`<svg><g transform="translate(5,5) rotate(45) scale(-1,2)"><path d="M0 0a5 5 0 0110 0a5 5 0 01-10 0Z"/></g></svg>`, float32(1), float32(0.1), uint8(2))
	f.Add(`<svg><circle cx="1" cy="2" r="3"/><ellipse rx="4" ry="2"/><polygon points="0,0 5,0 2,4"/></svg>`, float32(0), float32(0), uint8(3))
	f.Add(`<!DOCTYPE svg [<!ENTITY x "y">]><svg/>`, float32(1), float32(0.01), uint8(0))

	f.Fuzz(func(t *testing.T, input string, scale, tol float32, flags uint8) {
		if len(input) > 4096 {
			input = input[:4096]
		}
		opts := csg.SVGOptions{
			Scale:           scale,
			CurveTolerance:  tol,
			KeepYDown:       flags&1 != 0,
			DefaultFillRule: csg.SVGFillRule((flags >> 1) & 1),
		}
		shapes, err := csg.LoadSVGBytes([]byte(input), opts)
		if err != nil {
			if !errors.Is(err, csg.ErrInvalidInput) && !errors.Is(err, csg.ErrComplexityLimit) {
				t.Fatalf("LoadSVGBytes error %v wraps neither ErrInvalidInput nor ErrComplexityLimit", err)
			}
			return
		}
		for _, sh := range shapes {
			if solid, err := sh.Extrude(0.5); err == nil {
				res := solid.ToMesh()
				if len(res.Mesh.Positions) > 0 {
					if err := res.Mesh.Validate(); err != nil {
						t.Fatalf("invalid extruded SVG mesh: %v", err)
					}
				}
			} else if !errors.Is(err, csg.ErrInvalidInput) && !errors.Is(err, csg.ErrComplexityLimit) {
				t.Fatalf("SVGShape.Extrude error %v wraps neither ErrInvalidInput nor ErrComplexityLimit", err)
			}
		}

		// Also fuzz ParseSVGPath directly with input as a path "d" string.
		if _, err := csg.ParseSVGPath(input, opts); err != nil {
			if !errors.Is(err, csg.ErrInvalidInput) && !errors.Is(err, csg.ErrComplexityLimit) {
				t.Fatalf("ParseSVGPath error %v wraps neither ErrInvalidInput nor ErrComplexityLimit", err)
			}
		}
	})
}

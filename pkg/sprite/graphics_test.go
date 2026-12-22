package sprite_test

import (
	"image/color"
	"math"
	"sync"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/math2d"
	"github.com/nsgo-dev/nsgo-game/pkg/softraster"
	"github.com/nsgo-dev/nsgo-game/pkg/sprite"
	"github.com/nsgo-dev/nsgo/core"
)

func TestGraphicsPrimitivesAndBoundsContains(t *testing.T) {
	ctx := sprite.NewGraphicsContext()
	ctx.Rect(10, 20, 40, 30).Fill(core.RGB(0x2266ff))
	b := ctx.Bounds()
	if math.Abs(float64(b.X-10)) > 1e-3 || math.Abs(float64(b.Y-20)) > 1e-3 ||
		math.Abs(float64(b.W-40)) > 1e-3 || math.Abs(float64(b.H-30)) > 1e-3 {
		t.Fatalf("Rect Bounds = %+v, want (10, 20, 40, 30)", b)
	}
	if !ctx.Contains(math2d.Vec2{X: 30, Y: 35}) {
		t.Fatal("Rect should contain center point")
	}
	if ctx.Contains(math2d.Vec2{X: 5, Y: 35}) || ctx.Contains(math2d.Vec2{X: 30, Y: 55}) {
		t.Fatal("Rect should not contain outside points")
	}

	// RoundRect clips corners outside the quarter-circle arc.
	rr := sprite.NewGraphicsContext().RoundRect(0, 0, 100, 100, 30).Fill(core.RGB(0x00aa44))
	if !rr.Contains(math2d.Vec2{X: 50, Y: 50}) {
		t.Fatal("RoundRect should contain center")
	}
	if rr.Contains(math2d.Vec2{X: 2, Y: 2}) {
		t.Fatal("RoundRect should exclude rounded corner (2, 2)")
	}
	if !rr.Contains(math2d.Vec2{X: 20, Y: 20}) {
		t.Fatal("RoundRect should contain point inside corner curve (20, 20)")
	}

	// Circle
	circ := sprite.NewGraphicsContext().Circle(50, 50, 20).Fill(core.RGB(0xff4400))
	cb := circ.Bounds()
	if math.Abs(float64(cb.X-30)) > 0.5 || math.Abs(float64(cb.Y-30)) > 0.5 ||
		math.Abs(float64(cb.W-40)) > 0.5 || math.Abs(float64(cb.H-40)) > 0.5 {
		t.Fatalf("Circle Bounds = %+v, want ~(30, 30, 40, 40)", cb)
	}
	if !circ.Contains(math2d.Vec2{X: 50, Y: 50}) || !circ.Contains(math2d.Vec2{X: 65, Y: 50}) {
		t.Fatal("Circle should contain interior points")
	}
	if circ.Contains(math2d.Vec2{X: 66, Y: 66}) {
		t.Fatal("Circle should exclude corner outside radius")
	}

	// Ellipse
	el := sprite.NewGraphicsContext().Ellipse(0, 0, 40, 20).Fill(core.RGB(0x8844ff))
	eb := el.Bounds()
	if math.Abs(float64(eb.X+40)) > 0.5 || math.Abs(float64(eb.Y+20)) > 0.5 ||
		math.Abs(float64(eb.W-80)) > 0.5 || math.Abs(float64(eb.H-40)) > 0.5 {
		t.Fatalf("Ellipse Bounds = %+v, want ~(-40, -20, 80, 40)", eb)
	}
	if !el.Contains(math2d.Vec2{X: 35, Y: 0}) || el.Contains(math2d.Vec2{X: 0, Y: 25}) {
		t.Fatal("Ellipse Contains mismatch")
	}

	// RegularPoly (hexagon) & Star
	hex := sprite.NewGraphicsContext().RegularPoly(0, 0, 20, 6, 0).Fill(core.RGB(0xffffff))
	if !hex.Contains(math2d.Vec2{X: 0, Y: 0}) || !hex.Contains(math2d.Vec2{X: 0, Y: -18}) || hex.Contains(math2d.Vec2{X: 0, Y: -22}) {
		t.Fatal("RegularPoly Contains mismatch")
	}
	star := sprite.NewGraphicsContext().Star(0, 0, 30, 10, 5, 0).Fill(core.RGB(0xffdd00))
	if !star.Contains(math2d.Vec2{X: 0, Y: 0}) || !star.Contains(math2d.Vec2{X: 0, Y: -28}) {
		t.Fatal("Star should contain center and top spike")
	}
	// Point between two spikes at radius 22 should be outside star (inner radius is 10).
	ang := -math.Pi/2 + math.Pi/5
	if star.Contains(math2d.Vec2{X: float32(22 * math.Cos(ang)), Y: float32(22 * math.Sin(ang))}) {
		t.Fatal("Star should exclude valley point outside inner radius")
	}
}

func TestGraphicsHolesCutAndFillRules(t *testing.T) {
	// 1. Hole() before Fill() (NonZero rule, opposite winding automatically enforced).
	ctx1 := sprite.NewGraphicsContext()
	ctx1.Rect(0, 0, 100, 100).Hole().Circle(50, 50, 20).Fill(core.RGB(0x0088ff))
	if ctx1.Contains(math2d.Vec2{X: 50, Y: 50}) {
		t.Fatal("Hole() should carve out center of circle in NonZero fill")
	}
	if !ctx1.Contains(math2d.Vec2{X: 15, Y: 15}) {
		t.Fatal("Outer region outside hole should still be contained")
	}

	// 2. Cut() after Fill() (PixiJS v8 style).
	ctx2 := sprite.NewGraphicsContext()
	ctx2.Rect(0, 0, 100, 100).Fill(core.RGB(0x00cc66)).Circle(50, 50, 20).Cut()
	if ctx2.Contains(math2d.Vec2{X: 50, Y: 50}) {
		t.Fatal("Cut() should carve out center of circle")
	}
	if !ctx2.Contains(math2d.Vec2{X: 85, Y: 85}) {
		t.Fatal("Outer region outside Cut() hole should still be contained")
	}

	// 3. Explicit EvenOdd fill rule with two same-winding subpaths.
	ctx3 := sprite.NewGraphicsContext()
	ctx3.Rect(0, 0, 100, 100).Circle(50, 50, 20).FillWithRule(core.RGB(0xff4488), core.EvenOdd)
	if ctx3.Contains(math2d.Vec2{X: 50, Y: 50}) {
		t.Fatal("EvenOdd fill should exclude overlapping inner circle")
	}
	if !ctx3.Contains(math2d.Vec2{X: 10, Y: 50}) {
		t.Fatal("EvenOdd fill should contain outer ring")
	}

	// Verify headless rasterization actually leaves the hole transparent!
	g := sprite.NewGraphicsWithContext(ctx2)
	var d core.Drawing
	g.Draw(&d)
	img, _ := softraster.Rasterize(&d, 100, 100, core.Transparent)
	if got := img.RGBAAt(50, 50); got.A != 0 {
		t.Fatalf("hole pixel (50,50) = %+v, want transparent", got)
	}
	if got := img.RGBAAt(15, 15); got != (color.RGBA{R: 0x00, G: 0xcc, B: 0x66, A: 0xff}) {
		t.Fatalf("outer pixel (15,15) = %+v, want #00cc66", got)
	}
}

func TestGraphicsSharedContextIndependentInstances(t *testing.T) {
	shared := sprite.NewGraphicsContext()
	shared.Rect(-10, -10, 20, 20).Fill(core.RGB(0xff2222))

	g1 := sprite.NewGraphicsWithContext(shared)
	g1.X, g1.Y = 30, 30
	g1.ScaleX, g1.ScaleY = 1, 1

	g2 := sprite.NewGraphicsWithContext(shared)
	g2.X, g2.Y = 90, 60
	g2.ScaleX, g2.ScaleY = 2, 1.5
	g2.Rotation = math.Pi / 4
	g2.Alpha = 0.5
	g2.Tint = core.RGB(0x00ff00)
	g2.Blend = core.CompositeLighter

	// Independent Contains
	if !g1.Contains(math2d.Vec2{X: 30, Y: 30}) || g1.Contains(math2d.Vec2{X: 90, Y: 60}) {
		t.Fatal("g1 Contains failed")
	}
	if !g2.Contains(math2d.Vec2{X: 90, Y: 60}) || g2.Contains(math2d.Vec2{X: 30, Y: 30}) {
		t.Fatal("g2 Contains failed")
	}
	// Rotated scaled Bounds on g2 should be centered at (90, 60).
	b2 := g2.Bounds()
	cx := b2.X + b2.W*0.5
	cy := b2.Y + b2.H*0.5
	if math.Abs(float64(cx-90)) > 0.5 || math.Abs(float64(cy-60)) > 0.5 {
		t.Fatalf("g2 rotated bounds center = (%v, %v), want (90, 60)", cx, cy)
	}

	// Verify concurrent Draw/Bounds/Contains on shared context is race-free under -race.
	var wg sync.WaitGroup
	for i := 0; i < 4; i++ {
		inst := g1
		if i%2 == 1 {
			inst = g2
		}
		wg.Add(1)
		go func(gr *sprite.Graphics) {
			defer wg.Done()
			var d core.Drawing
			for j := 0; j < 20; j++ {
				d.Reset()
				gr.Draw(&d)
				_ = gr.Bounds()
				_ = gr.Contains(math2d.Vec2{X: gr.X, Y: gr.Y})
			}
		}(inst)
	}
	wg.Wait()
}

func TestGraphicsGradientsAndStrokes(t *testing.T) {
	lin := core.CanvasLinear(0, 0, 100, 0,
		core.GradientStop{Offset: 0, Color: core.RGB(0xff0000)},
		core.GradientStop{Offset: 1, Color: core.RGB(0x0000ff)},
	)
	rad := core.CanvasRadial(50, 50, 5, 50, 50, 40,
		core.GradientStop{Offset: 0, Color: core.RGB(0xffffff)},
		core.GradientStop{Offset: 1, Color: core.RGB(0x00aa00)},
	)

	g := sprite.NewGraphics()
	g.Rect(10, 10, 80, 40).
		FillStyle(sprite.GraphicsFill{Gradient: lin}).
		StrokeStyle(sprite.GraphicsStroke{
			Gradient:   rad,
			Width:      6,
			Cap:        core.CapRound,
			Join:       core.JoinMiter,
			MiterLimit: 4,
			Dash:       []float32{10, 5},
			DashOffset: 2,
		})

	var d core.Drawing
	g.Draw(&d)

	var hasFillGrad, hasStrokeGrad, hasLineWidth, hasCap, hasJoin, hasMiter, hasDash, hasDashOff bool
	for _, op := range d.Ops {
		switch op.Kind {
		case core.DrawFillGradient:
			hasFillGrad = op.Gradient != nil && !op.Gradient.Radial && len(op.Gradient.Stops) == 2
		case core.DrawStrokeGradient:
			hasStrokeGrad = op.Gradient != nil && op.Gradient.Radial && len(op.Gradient.Stops) == 2
		case core.DrawLineWidth:
			hasLineWidth = op.W == 6
		case core.DrawLineCap:
			hasCap = op.Cap == core.CapRound
		case core.DrawLineJoin:
			hasJoin = op.Join == core.JoinMiter
		case core.DrawMiterLimit:
			hasMiter = op.W == 4
		case core.DrawLineDash:
			hasDash = op.Dash != nil && len(*op.Dash) == 2
		case core.DrawLineDashOffset:
			hasDashOff = op.W == 2
		}
	}
	if !hasFillGrad || !hasStrokeGrad || !hasLineWidth || !hasCap || !hasJoin || !hasMiter || !hasDash || !hasDashOff {
		t.Fatalf("missing expected drawing ops: fillGrad=%v strokeGrad=%v width=%v cap=%v join=%v miter=%v dash=%v dashOff=%v",
			hasFillGrad, hasStrokeGrad, hasLineWidth, hasCap, hasJoin, hasMiter, hasDash, hasDashOff)
	}

	// Test stroked polyline Contains: caps, dashes, and stroke width.
	line := sprite.NewGraphics()
	line.MoveTo(0, 0).LineTo(100, 0).StrokeStyle(sprite.GraphicsStroke{
		Color: core.RGB(0xffffff),
		Width: 10,
		Cap:   core.CapSquare,
		Dash:  []float32{20, 20},
	})
	if !line.Contains(math2d.Vec2{X: 10, Y: 4}) {
		t.Fatal("point inside first dash should hit")
	}
	if line.Contains(math2d.Vec2{X: 30, Y: 0}) {
		t.Fatal("point inside dash gap should not hit")
	}
	if !line.Contains(math2d.Vec2{X: -4, Y: 4}) {
		t.Fatal("point inside square start cap should hit")
	}
	if line.Contains(math2d.Vec2{X: -6, Y: 0}) {
		t.Fatal("point past square start cap should not hit")
	}
	lb := line.Bounds()
	if math.Abs(float64(lb.X+5)) > 0.1 || math.Abs(float64(lb.Y+5)) > 0.1 {
		t.Fatalf("square-capped line Bounds = %+v, want X=-5 Y=-5", lb)
	}
}

func TestGraphicsSVGPathCompleteGrammar(t *testing.T) {
	// Test ALL commands: M/m, L/l, H/h, V/v, C/c, S/s, Q/q, T/t, A/a, Z/z,
	// implicit repeats, compact numbers (10-20, .5.5, 1e-1), compact arc flags (a5 5 0 0110 0).
	cases := []struct {
		name string
		d    string
		in   []math2d.Vec2
		out  []math2d.Vec2
	}{
		{
			name: "M_implicit_L_H_V_Z_and_compact_numbers",
			d:    "M10 10 50 10v40H10Z",
			in:   []math2d.Vec2{{X: 30, Y: 30}},
			out:  []math2d.Vec2{{X: 5, Y: 30}, {X: 55, Y: 30}},
		},
		{
			name: "relative_m_l_h_v_z_negative_compact",
			d:    "m20 20 40 0v30h-40z",
			in:   []math2d.Vec2{{X: 40, Y: 35}},
			out:  []math2d.Vec2{{X: 10, Y: 35}, {X: 65, Y: 35}},
		},
		{
			name: "compact_signs_and_decimals_and_sci",
			d:    "M0 0L1e2 0L100 100L0 100Z M25.5 25.5L25.5 74.5L74.5 74.5L74.5 25.5Z",
			in:   []math2d.Vec2{{X: 10, Y: 50}},
			out:  []math2d.Vec2{{X: 50, Y: 50}}, // inner CCW square punches hole!
		},
		{
			name: "cubic_and_smooth_S_s",
			d:    "M0 50 C0 0 50 0 50 50 S100 100 100 50 L100 100 L0 100 Z",
			in:   []math2d.Vec2{{X: 25, Y: 80}, {X: 75, Y: 95}},
			out:  []math2d.Vec2{{X: 25, Y: 5}, {X: 75, Y: 80}},
		},
		{
			name: "quad_and_smooth_T_t",
			d:    "M0 50 Q25 0 50 50 T100 50 L100 100 L0 100 Z",
			in:   []math2d.Vec2{{X: 25, Y: 40}, {X: 75, Y: 90}},
			out:  []math2d.Vec2{{X: 25, Y: 10}, {X: 75, Y: 40}},
		},
		{
			name: "elliptical_arc_compact_flags_and_circle",
			// Circle centered at (50, 50) radius 20 using two compact relative arcs a20 20 0 01...
			d:   "M30 50a20 20 0 0140 0a20 20 0 01-40 0z",
			in:  []math2d.Vec2{{X: 50, Y: 50}, {X: 60, Y: 50}},
			out: []math2d.Vec2{{X: 30, Y: 30}, {X: 75, Y: 50}},
		},
		{
			name: "arc_zero_radius_degrades_to_line_and_out_of_range_scales",
			d:    "M0 0 A0 10 0 0 1 40 0 A5 5 0 1 1 40 40 L0 40 Z",
			in:   []math2d.Vec2{{X: 20, Y: 20}},
			out:  []math2d.Vec2{{X: -10, Y: 20}},
		},
		{
			name: "rotated_ellipse_arc_and_coincident_endpoints",
			d:    "M10 50 A40 20 30 0 1 90 50 A40 20 30 0 1 10 50 A10 10 0 0 0 10 50 Z",
			in:   []math2d.Vec2{{X: 50, Y: 50}},
			out:  []math2d.Vec2{{X: 50, Y: 95}},
		},
		{
			name: "adjacent_decimals",
			d:    "M.5.5L10.5.5L10.5 10.5L.5 10.5Z",
			in:   []math2d.Vec2{{X: 5, Y: 5}},
			out:  []math2d.Vec2{{X: 0, Y: 0}},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ctx := sprite.NewGraphicsContext()
			if err := ctx.SVGPath(tc.d); err != nil {
				t.Fatalf("SVGPath(%q) failed: %v", tc.d, err)
			}
			ctx.Fill(core.RGB(0x33aa77))
			for _, p := range tc.in {
				if !ctx.Contains(p) {
					t.Errorf("expected Contains(%+v) = true", p)
				}
			}
			for _, p := range tc.out {
				if ctx.Contains(p) {
					t.Errorf("expected Contains(%+v) = false", p)
				}
			}
			// Verify Draw emits valid ops and rasterizes without panicking.
			g := sprite.NewGraphicsWithContext(ctx)
			var d core.Drawing
			g.Draw(&d)
			if len(d.Ops) == 0 {
				t.Fatal("expected non-empty draw ops")
			}
			_, _ = softraster.Rasterize(&d, 120, 120, core.Transparent)
		})
	}
}

func TestGraphicsSVGPathErrorsAndAtomicity(t *testing.T) {
	badPaths := []string{
		"L10 10",             // must start with M/m
		"M10",                // missing y
		"M10 10 L20",         // missing y
		"M10 10 Q1 2 3",      // missing y
		"M10 10 C1 2 3 4 5",  // missing y
		"M10 10 A5 5 0 2 1 10 10", // invalid arc flag '2'
		"M10 10 A5 5 0 0 9 10 10", // invalid arc flag '9'
		"M10 10 Z 5 5",       // numbers after Z without command
		"M10,,20",            // duplicate comma
		"M,10 20",            // comma before first arg
		"M10 20,",            // trailing comma
		"M10 20 X 30 40",     // unknown command X
		"M1e 20",             // broken exponent
		"M1e999 20",          // float overflow
		"M. 20",              // bare dot
	}

	ctx := sprite.NewGraphicsContext().Rect(0, 0, 10, 10).Fill(core.RGB(0xffffff))
	origBounds := ctx.Bounds()
	for _, bad := range badPaths {
		if err := sprite.ValidateSVGPath(bad); err == nil {
			t.Errorf("ValidateSVGPath(%q) = nil, want error", bad)
		}
		if err := ctx.SVGPath(bad); err == nil {
			t.Errorf("ctx.SVGPath(%q) = nil, want error", bad)
		}
	}
	if ctx.Bounds() != origBounds {
		t.Fatalf("failed SVGPath calls mutated context: bounds = %+v, want %+v", ctx.Bounds(), origBounds)
	}
}

func TestGraphicsMaskCloneClearAndEdgeCases(t *testing.T) {
	g := sprite.NewGraphics()
	g.Rect(0, 0, 100, 100).Fill(core.RGB(0xff0000))
	mask := sprite.CircleMask(50, 50, 20)
	g.Mask = &mask

	if !g.Contains(math2d.Vec2{X: 50, Y: 50}) {
		t.Fatal("point inside mask should hit")
	}
	if g.Contains(math2d.Vec2{X: 10, Y: 10}) {
		t.Fatal("point outside mask should not hit")
	}

	// Clone is independent.
	clone := g.Clone()
	clone.Clear()
	if !clone.Context.Empty() {
		t.Fatal("cleared clone should be empty")
	}
	if g.Context.Empty() {
		t.Fatal("clearing clone must not mutate original")
	}

	// Singular/zero-scale and NaN guards.
	zero := g.Clone()
	zero.ScaleX = 0
	if zero.Contains(math2d.Vec2{X: 50, Y: 50}) || !zero.Bounds().Empty() {
		t.Fatal("zero-scale Graphics should not contain or have bounds")
	}
	nanG := g.Clone()
	nanG.X = float32(math.NaN())
	if nanG.Contains(math2d.Vec2{X: 50, Y: 50}) || !nanG.Bounds().Empty() {
		t.Fatal("NaN Graphics should not contain or have bounds")
	}
	if g.Contains(math2d.Vec2{X: float32(math.NaN()), Y: 50}) {
		t.Fatal("NaN query point should return false")
	}

	// ArcTo & Bezier direct builder smoke test.
	curved := sprite.NewGraphics()
	curved.MoveTo(10, 10).
		ArcTo(60, 10, 60, 60, 20).
		QuadTo(60, 90, 30, 90).
		CubicTo(10, 90, 10, 60, 10, 10).
		Close().
		Fill(core.RGB(0x22cc88)).
		Stroke(core.RGB(0x004422), 2)
	if curved.Bounds().Empty() || !curved.Contains(math2d.Vec2{X: 35, Y: 50}) {
		t.Fatalf("curved path bounds/contains failed: bounds=%+v", curved.Bounds())
	}

	// Steady-state zero allocations on Graphics.Draw with reusable Drawing.
	plain := sprite.NewGraphics()
	plain.Rect(0, 0, 50, 50).Fill(core.RGB(0x336699)).Stroke(core.RGB(0xffffff), 2)
	plain.X, plain.Y = 20, 30
	d := core.NewDrawing(nil)
	plain.Draw(d) // warm up d.Ops capacity
	allocs := testing.AllocsPerRun(50, func() {
		d.Reset()
		plain.Draw(d)
	})
	if allocs != 0 {
		t.Fatalf("steady-state Graphics.Draw allocated %v times, want 0", allocs)
	}
}

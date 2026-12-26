package sprite_test

import (
	"image/color"
	"math"
	"strings"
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
	if !(math.Abs(float64(b.X-10)) <= 1e-3) || !(math.Abs(float64(b.Y-20)) <= 1e-3) ||
		!(math.Abs(float64(b.W-40)) <= 1e-3) || !(math.Abs(float64(b.H-30)) <= 1e-3) {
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
	if !(math.Abs(float64(cb.X-30)) <= 0.5) || !(math.Abs(float64(cb.Y-30)) <= 0.5) ||
		!(math.Abs(float64(cb.W-40)) <= 0.5) || !(math.Abs(float64(cb.H-40)) <= 0.5) {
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
	if !(math.Abs(float64(eb.X+40)) <= 0.5) || !(math.Abs(float64(eb.Y+20)) <= 0.5) ||
		!(math.Abs(float64(eb.W-80)) <= 0.5) || !(math.Abs(float64(eb.H-40)) <= 0.5) {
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
	if !(math.Abs(float64(cx-90)) <= 0.5) || !(math.Abs(float64(cy-60)) <= 0.5) {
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
			hasFillGrad = d.OpGradient(&op) != nil && !d.OpGradient(&op).Radial && len(d.OpGradient(&op).Stops) == 2
		case core.DrawStrokeGradient:
			hasStrokeGrad = d.OpGradient(&op) != nil && d.OpGradient(&op).Radial && len(d.OpGradient(&op).Stops) == 2
		case core.DrawLineWidth:
			hasLineWidth = op.W == 6
		case core.DrawLineCap:
			hasCap = op.Cap() == core.CapRound
		case core.DrawLineJoin:
			hasJoin = op.Join() == core.JoinMiter
		case core.DrawMiterLimit:
			hasMiter = op.W == 4
		case core.DrawLineDash:
			hasDash = d.OpDash(&op) != nil && len(*d.OpDash(&op)) == 2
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
	if !(math.Abs(float64(lb.X+5)) <= 0.1) || !(math.Abs(float64(lb.Y+5)) <= 0.1) {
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
		"L10 10",                  // must start with M/m
		"M10",                     // missing y
		"M10 10 L20",              // missing y
		"M10 10 Q1 2 3",           // missing y
		"M10 10 C1 2 3 4 5",       // missing y
		"M10 10 A5 5 0 2 1 10 10", // invalid arc flag '2'
		"M10 10 A5 5 0 0 9 10 10", // invalid arc flag '9'
		"M10 10 Z 5 5",            // numbers after Z without command
		"M10,,20",                 // duplicate comma
		"M,10 20",                 // comma before first arg
		"M10 20,",                 // trailing comma
		"M10 20 X 30 40",          // unknown command X
		"M1e 20",                  // broken exponent
		"M1e999 20",               // float overflow
		"M. 20",                   // bare dot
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

	// Steady-state zero allocations on Graphics.Draw with reusable Drawing (solid and dashed).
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

	dashed := sprite.NewGraphics()
	dashed.MoveTo(0, 0).LineTo(100, 0).StrokeStyle(sprite.GraphicsStroke{
		Color:      core.RGB(0xffffff),
		Width:      2,
		Dash:       []float32{8, 4},
		DashOffset: 2,
	})
	dashed.Draw(d)
	dashDrawAllocs := testing.AllocsPerRun(50, func() {
		d.Reset()
		dashed.Draw(d)
	})
	if dashDrawAllocs != 0 {
		t.Fatalf("steady-state dashed Graphics.Draw allocated %v times, want 0", dashDrawAllocs)
	}
}

func TestGraphicsInvisibleFillOrStrokeDoesNotAttachToPreviousShape(t *testing.T) {
	// 1. Invisible FillStyle followed by Stroke must stroke the new shape, not the previous shape.
	g := sprite.NewGraphics()
	g.Rect(0, 0, 20, 20).Fill(core.RGB(0xff0000))
	g.Rect(60, 0, 20, 20).
		FillStyle(sprite.GraphicsFill{Color: core.Transparent, Alpha: 1}).
		Stroke(core.RGB(0x0000ff), 4)

	if g.Contains(math2d.Vec2{X: 10, Y: -1}) {
		t.Fatal("invisible FillStyle leaked subsequent Stroke onto previous shape")
	}
	if !g.Contains(math2d.Vec2{X: 70, Y: -1}) {
		t.Fatal("Stroke after invisible FillStyle did not stroke the new shape")
	}
	if g.Contains(math2d.Vec2{X: 70, Y: 10}) {
		t.Fatal("interior of shape with invisible FillStyle should not be filled")
	}

	// 2. Invisible FillStyle followed by Cut must not carve the earlier shape.
	gCut := sprite.NewGraphics()
	gCut.Rect(0, 0, 40, 40).Fill(core.RGB(0xff0000))
	gCut.Rect(60, 0, 40, 40).FillStyle(sprite.GraphicsFill{Color: core.RGB(0x00ff00), Alpha: -1})
	gCut.Circle(20, 20, 10).Cut()
	if !gCut.Contains(math2d.Vec2{X: 20, Y: 20}) {
		t.Fatal("Cut after invisible FillStyle carved the earlier filled shape")
	}

	// 3. Invisible StrokeStyle followed by Fill must fill the new shape, not the previous shape.
	gFill := sprite.NewGraphics()
	gFill.Rect(0, 0, 20, 20).Stroke(core.RGB(0xff0000), 2)
	gFill.Rect(60, 0, 20, 20).
		StrokeStyle(sprite.GraphicsStroke{Color: core.RGB(0x00ff00), Width: 0}).
		Fill(core.RGB(0x0000ff))
	if gFill.Contains(math2d.Vec2{X: 10, Y: 10}) {
		t.Fatal("invisible StrokeStyle leaked subsequent Fill onto previous shape")
	}
	if !gFill.Contains(math2d.Vec2{X: 70, Y: 10}) {
		t.Fatal("Fill after invisible StrokeStyle did not fill the new shape")
	}
}

func TestGraphicsSVGPathFloat32OverflowRejected(t *testing.T) {
	overflowPaths := []struct {
		name string
		d    string
	}{
		{"relative_line_overflow", "M 3e38 0 l 3e38 0"},
		{"relative_move_overflow", "M 3e38 0 m 3e38 0"},
		{"relative_hline_overflow", "M 3e38 0 h 3e38"},
		{"relative_vline_overflow", "M 0 3e38 v 3e38"},
		{"relative_cubic_overflow", "M 3e38 0 c 3e38 0 0 0 0 0"},
		{"smooth_cubic_reflection_overflow", "M 0 0 C 0 0 -2e38 0 2e38 0 S 0 0 0 0"},
		{"relative_quad_overflow", "M 3e38 0 q 3e38 0 0 0"},
		{"smooth_quad_reflection_overflow", "M 0 0 Q -2e38 0 2e38 0 T 0 0"},
		{"arc_to_cubic_overflow", "M 0 0 A 3e38 3e38 0 1 1 10 0"},
		{"relative_arc_endpoint_overflow", "M 3e38 0 a 10 10 0 0 1 3e38 0"},
	}
	for _, tc := range overflowPaths {
		t.Run(tc.name, func(t *testing.T) {
			if err := sprite.ValidateSVGPath(tc.d); err == nil {
				t.Fatalf("ValidateSVGPath(%q) = nil, want overflow error", tc.d)
			}
			ctx := sprite.NewGraphicsContext()
			ctx.Rect(0, 0, 10, 10)
			if err := ctx.SVGPath(tc.d); err == nil {
				t.Fatalf("SVGPath(%q) = nil, want overflow error", tc.d)
			}
			ctx.Fill(core.RGB(0xff0000))
			if b := ctx.Bounds(); b.W != 10 || b.H != 10 {
				t.Fatalf("overflow SVGPath mutated context: bounds=%+v", b)
			}
		})
	}
}

func TestGraphicsDashBudgetCapAndCachedContainsZeroAllocs(t *testing.T) {
	// Huge shape with tiny dashes must degrade safely to solid envelope without hanging/OOM.
	huge := sprite.NewGraphics()
	huge.Rect(0, 0, 10000, 10000).StrokeStyle(sprite.GraphicsStroke{
		Color: core.RGB(0xff0000),
		Width: 4,
		Dash:  []float32{0.0001, 0.0001},
	})
	b := huge.Bounds()
	if !(b.W >= 10000) || !(b.H >= 10000) {
		t.Fatalf("capped dash stroke bounds = %+v, want >= 10000x10000", b)
	}
	if !huge.Contains(math2d.Vec2{X: 5000, Y: 0}) {
		t.Fatal("capped dash stroke should fall back to solid stroke envelope")
	}

	// Normal dashed stroke caches dashed subpaths so Contains does zero allocations.
	dashed := sprite.NewGraphics()
	dashed.MoveTo(0, 10).LineTo(100, 10).StrokeStyle(sprite.GraphicsStroke{
		Color: core.RGB(0xffffff),
		Width: 4,
		Dash:  []float32{10, 10},
	})
	if !dashed.Contains(math2d.Vec2{X: 5, Y: 10}) || dashed.Contains(math2d.Vec2{X: 15, Y: 10}) {
		t.Fatal("dashed Contains mismatch on initial check")
	}
	allocs := testing.AllocsPerRun(50, func() {
		_ = dashed.Contains(math2d.Vec2{X: 5, Y: 10})
		_ = dashed.Contains(math2d.Vec2{X: 15, Y: 10})
	})
	if allocs != 0 {
		t.Fatalf("cached dashed Contains allocated %v times, want 0", allocs)
	}
}

func TestGraphicsCloseThenLineToGeometry(t *testing.T) {
	g := sprite.NewGraphics()
	g.MoveTo(0, 0).LineTo(10, 0).LineTo(10, 10).Close().LineTo(0, 50).Stroke(core.RGB(0xff0000), 2)
	b := g.Bounds()
	if !(b.Y+b.H >= 49.5) {
		t.Fatalf("Close().LineTo() bounds = %+v, want bottom >= 50", b)
	}
	if !g.Contains(math2d.Vec2{X: 0, Y: 30}) {
		t.Fatal("Close().LineTo() segment at (0, 30) should hit")
	}

	// Also verify Close().QuadTo(...) starts from (subX, subY).
	gq := sprite.NewGraphics()
	gq.MoveTo(0, 0).LineTo(10, 0).LineTo(10, 10).Close().QuadTo(0, 25, 0, 50).Stroke(core.RGB(0xff0000), 2)
	if !gq.Contains(math2d.Vec2{X: 0, Y: 25}) {
		t.Fatal("Close().QuadTo() curve at (0, 25) should hit")
	}
}

func TestGraphicsDrawClearsCallerDashState(t *testing.T) {
	g := sprite.NewGraphics()
	g.MoveTo(0, 0).LineTo(40, 0).Stroke(core.RGB(0xff0000), 2)

	d := core.NewDrawing(nil)
	d.SetLineDash(10, 5)
	d.SetLineDashOffset(3)
	beforeOps := len(d.Ops)
	g.Draw(d)

	clearedBeforeStroke := false
	for _, op := range d.Ops[beforeOps:] {
		if op.Kind == core.DrawLineDash && (d.OpDash(&op) == nil || len(*d.OpDash(&op)) == 0) {
			clearedBeforeStroke = true
		}
		if op.Kind == core.DrawStroke {
			if !clearedBeforeStroke {
				t.Fatal("solid Graphics stroke did not clear caller's DrawLineDash before DrawStroke")
			}
			break
		}
	}
	if !clearedBeforeStroke {
		t.Fatal("expected empty DrawLineDash op before solid stroke")
	}
}

func TestGraphicsSVGPathOpBudgetAtomicity(t *testing.T) {
	ctx := sprite.NewGraphicsContext()
	// Fill ~60000 ops using 12000 rectangles (each 5 ops).
	for i := 0; i < 12000; i++ {
		ctx.Rect(0, 0, 10, 10)
	}
	ctx.Fill(core.RGB(0x112233))
	// Pending shape of 5 ops.
	ctx.Rect(100, 100, 20, 20)

	// Build a valid SVG path of ~6000 ops (individually valid, but pushes total > 65536).
	var sb strings.Builder
	sb.WriteString("M0 0")
	for i := 0; i < 6000; i++ {
		sb.WriteString(" L1 1")
	}
	if err := ctx.SVGPath(sb.String()); err == nil {
		t.Fatal("expected SVGPath exceeding total maxGraphicsOps budget to fail")
	}
	// Prior pending Rect(100, 100, 20, 20) must remain intact.
	ctx.Fill(core.RGB(0xff0000))
	if !ctx.Contains(math2d.Vec2{X: 110, Y: 110}) {
		t.Fatal("failed SVGPath budget check wiped prior pending shape")
	}
}

func TestGraphicsArcOverTwoPiAndZeroRadius(t *testing.T) {
	// 1. Arc with |endAngle - startAngle| > 2*pi ends at a0 + 2*pi, not a1.
	g := sprite.NewGraphics()
	g.Arc(50, 50, 20, 0, 3*math.Pi, false).LineTo(100, 50).Stroke(core.RGB(0xff0000), 2)
	if g.Contains(math2d.Vec2{X: 50, Y: 50}) {
		t.Fatal("Arc > 2*pi followed by LineTo drew an erroneous chord across center")
	}
	if !g.Contains(math2d.Vec2{X: 85, Y: 50}) {
		t.Fatal("LineTo after normalized full-circle Arc should connect from (70, 50) to (100, 50)")
	}

	// Reversing a > 2*pi arc as a hole must carve the center cleanly.
	holed := sprite.NewGraphics()
	holed.Rect(0, 0, 100, 100).Hole().Arc(50, 50, 20, 0, 3*math.Pi, false).Close().Fill(core.RGB(0xff0000))
	if holed.Contains(math2d.Vec2{X: 50, Y: 50}) {
		t.Fatal("Hole with Arc > 2*pi should carve out the center")
	}
	if !holed.Contains(math2d.Vec2{X: 10, Y: 10}) {
		t.Fatal("outer rect outside hole should still hit")
	}

	// 2. r == 0 is ignored consistently without pulling pen or bounds to (cx, cy).
	zr := sprite.NewGraphics()
	zr.MoveTo(10, 10).Arc(50, 50, 0, 0, math.Pi, false).LineTo(20, 10).Stroke(core.RGB(0xff0000), 2)
	b := zr.Bounds()
	if !(b.X+b.W <= 22) {
		t.Fatalf("r == 0 Arc pulled bounds toward (50, 50): %+v", b)
	}
}

func TestGraphicsTransformOverflowAndZeroLengthDashDot(t *testing.T) {
	// 1. OriginX * ScaleX overflow with Skew == 0 must be caught as non-finite transform.
	ov := sprite.NewGraphics()
	ov.Rect(0, 0, 10, 10).Fill(core.RGB(0xff0000))
	ov.OriginX = 1e30
	ov.ScaleX = 1e10
	if !ov.Bounds().Empty() {
		t.Fatalf("overflowing OriginX*ScaleX transform should return empty bounds, got %+v", ov.Bounds())
	}
	if ov.Contains(math2d.Vec2{X: 0, Y: 0}) {
		t.Fatal("overflowing OriginX*ScaleX transform should return Contains=false")
	}
	d := core.NewDrawing(nil)
	ov.Draw(d)
	if len(d.Ops) != 0 {
		t.Fatalf("overflowing OriginX*ScaleX transform drew %d ops, want 0", len(d.Ops))
	}

	// 2. Initial zero-length dash dot [0, 10] with CapRound is preserved at distance 0.
	dots := sprite.NewGraphics()
	dots.MoveTo(0, 10).LineTo(30, 10).StrokeStyle(sprite.GraphicsStroke{
		Color: core.RGB(0xffffff),
		Width: 6,
		Cap:   core.CapRound,
		Dash:  []float32{0, 10},
	})
	if !dots.Contains(math2d.Vec2{X: 0, Y: 10}) {
		t.Fatal("initial zero-length dash dot at distance 0 should hit with CapRound")
	}
	if dots.Contains(math2d.Vec2{X: 5, Y: 10}) {
		t.Fatal("gap at distance 5 between [0, 10] dots should miss")
	}
	if !dots.Contains(math2d.Vec2{X: 10, Y: 10}) {
		t.Fatal("dash dot at distance 10 should hit with CapRound")
	}
	if !dots.Contains(math2d.Vec2{X: 30, Y: 10}) {
		t.Fatal("dash dot at endpoint distance 30 should hit with CapRound")
	}
}

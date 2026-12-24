package lights2d_test

import (
	"image"
	"image/color"
	"math"
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/lights2d"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

func renderDrawing(t *testing.T, d *core.Drawing, w, h int) *image.RGBA {
	t.Helper()
	img, err := nsgotest.Render(d, core.Size{Width: core.Points(w), Height: core.Points(h)}, 1)
	if err != nil {
		if strings.Contains(err.Error(), "no windowless") {
			t.Skip("no windowless renderer")
		}
		t.Fatalf("nsgotest.Render: %v", err)
	}
	return img
}

func intPtr(v int) *int { return &v }

func makeSolidCookie(w, h int, c color.RGBA) core.ImageSource {
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		for x := range w {
			img.SetRGBA(x, y, c)
		}
	}
	return core.ImageSource{
		Pixels:  img,
		Version: 1,
		Frozen:  true,
		Size:    core.Size{Width: core.Points(w), Height: core.Points(h)},
	}
}

func makeFlatNormalSprite(w, h int, x, y float32) *lights2d.NormalSprite {
	diff := image.NewNRGBA(image.Rect(0, 0, w, h))
	norm := image.NewNRGBA(image.Rect(0, 0, w, h))
	for py := range h {
		for px := range w {
			diff.SetNRGBA(px, py, color.NRGBA{R: 255, G: 255, B: 255, A: 255})
			norm.SetNRGBA(px, py, color.NRGBA{R: 128, G: 128, B: 255, A: 255})
		}
	}
	ns := lights2d.NewNormalSprite(diff, norm)
	ns.X = x
	ns.Y = y
	ns.LightZ = 32
	return ns
}

func TestOccluderCullModePointAndDirectional(t *testing.T) {
	if got := lights2d.CullDisabled.String(); got != "disabled" {
		t.Fatalf("CullDisabled.String() = %q", got)
	}
	if got := lights2d.CullClockwise.String(); got != "clockwise" {
		t.Fatalf("CullClockwise.String() = %q", got)
	}
	if got := lights2d.CullCounterClockwise.String(); got != "counterClockwise" {
		t.Fatalf("CullCounterClockwise.String() = %q", got)
	}
	if got := lights2d.CullMode(99).String(); got != "disabled" {
		t.Fatalf("unknown CullMode.String() = %q", got)
	}

	// Clockwise wall rectangle in Y-down coordinates: [100,140] x [80,140].
	cwWall := lights2d.RectOccluder(core.Bounds{
		Origin: core.Point{X: 100, Y: 80},
		Size:   core.Size{Width: 40, Height: 60},
	})
	// Counter-clockwise wall rectangle with the exact same geometry.
	ccwWall := lights2d.PolygonOccluder(
		core.Point{X: 100, Y: 80},
		core.Point{X: 100, Y: 140},
		core.Point{X: 140, Y: 140},
		core.Point{X: 140, Y: 80},
	)

	lightPos := core.Point{X: 50, Y: 110}
	wallInterior := core.Point{X: 120, Y: 110}
	behindWall := core.Point{X: 180, Y: 110}

	// Double-sided (CullDisabled): wall blocks both its own interior and behind.
	if lights2d.Visible(lightPos, wallInterior, []lights2d.Occluder{cwWall}) {
		t.Fatal("CullDisabled: expected wall interior to be occluded")
	}
	if lights2d.Visible(lightPos, behindWall, []lights2d.Occluder{cwWall}) {
		t.Fatal("CullDisabled: expected point behind wall to be occluded")
	}

	// One-sided cases: CW wall with CullCounterClockwise AND CCW wall with CullClockwise
	// both let light illuminate the light-facing side + interior while the back edge casts
	// an exact shadow behind the wall.
	cases := []struct {
		name string
		occ  lights2d.Occluder
	}{
		{
			name: "cw_rect_cull_ccw",
			occ: func() lights2d.Occluder {
				o := cwWall
				o.CullMode = lights2d.CullCounterClockwise
				return o
			}(),
		},
		{
			name: "ccw_poly_cull_cw",
			occ: func() lights2d.Occluder {
				o := ccwWall
				o.CullMode = lights2d.CullClockwise
				return o
			}(),
		},
	}

	bounds := core.Bounds{Size: core.Size{Width: 240, Height: 200}}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			occs := []lights2d.Occluder{tc.occ}

			// 1. Visible & VisibilityPolygon for point light.
			if !lights2d.Visible(lightPos, wallInterior, occs) {
				t.Fatal("expected wall interior to be visible with one-sided cull")
			}
			if lights2d.Visible(lightPos, behindWall, occs) {
				t.Fatal("expected point behind wall to be occluded by back edge")
			}
			poly := lights2d.VisibilityPolygon(lightPos, 200, occs)
			if len(poly) < 3 {
				t.Fatalf("VisibilityPolygon returned %d vertices", len(poly))
			}
			if !lights2d.PointInPolygon(wallInterior, poly) {
				t.Fatal("expected wall interior inside VisibilityPolygon")
			}
			if lights2d.PointInPolygon(behindWall, poly) {
				t.Fatal("expected point behind wall outside VisibilityPolygon")
			}

			// 2. Point light EvaluateAt (both hard and PCF5 shadow map) and rendered pixels.
			for _, filter := range []lights2d.ShadowFilter{lights2d.ShadowFilterNone, lights2d.ShadowFilterPCF5} {
				ptLight := lights2d.NewLight(50, 110, 200, core.RGB(0xffffff))
				ptLight.CastShadows = true
				ptLight.ShadowFilter = filter
				sc := &lights2d.Scene{
					Mode:      lights2d.Multiply,
					Ambient:   core.RGBA(0x000000, 1),
					Lights:    []*lights2d.Light{ptLight},
					Occluders: occs,
				}
				inR, _, _ := sc.EvaluateAt(120, 110)
				outR, _, _ := sc.EvaluateAt(180, 110)
				if !(inR >= 0.25) {
					t.Fatalf("point filter=%s: wall interior r=%v, want >= 0.25", filter, inR)
				}
				if !(outR <= 0.02) {
					t.Fatalf("point filter=%s: behind wall r=%v, want <= 0.02", filter, outR)
				}

				// Verify rendered output via nsgotest.Render.
				d := core.NewDrawing(nil)
				d.SetFillColor(core.RGB(0xffffff))
				d.FillRect(0, 0, 240, 200)
				sc.Draw(d, bounds)
				img := renderDrawing(t, d, 240, 200)
				inPx := img.RGBAAt(120, 110)
				outPx := img.RGBAAt(180, 110)
				if inPx.R < 60 {
					t.Fatalf("rendered point filter=%s: wall interior pixel R=%d, want >= 60", filter, inPx.R)
				}
				if outPx.R > 10 {
					t.Fatalf("rendered point filter=%s: behind wall pixel R=%d, want <= 10", filter, outPx.R)
				}

				// 3. NormalSprite CPU and GPU shading match one-sided cull.
				nsIn := makeFlatNormalSprite(8, 8, 116, 106)
				nsIn.PreferCPU = true
				_ = nsIn.ImageSource(sc)
				pxIn := nsIn.Shaded().NRGBAAt(4, 4)
				if pxIn.R < 35 {
					t.Fatalf("NormalSprite point filter=%s: wall interior R=%d, want >= 35", filter, pxIn.R)
				}
				nsOut := makeFlatNormalSprite(8, 8, 176, 106)
				nsOut.PreferCPU = true
				_ = nsOut.ImageSource(sc)
				pxOut := nsOut.Shaded().NRGBAAt(4, 4)
				if pxOut.R > 10 {
					t.Fatalf("NormalSprite point filter=%s: behind wall R=%d, want <= 10", filter, pxOut.R)
				}
				nsGPUIn := makeFlatNormalSprite(8, 8, 116, 106)
				nsGPUOut := makeFlatNormalSprite(8, 8, 176, 106)
				dNS := core.NewDrawing(nil)
				dNS.SetFillColor(core.RGB(0x000000))
				dNS.FillRect(0, 0, 240, 200)
				nsGPUIn.Draw(dNS, sc)
				nsGPUOut.Draw(dNS, sc)
				imgNS := renderDrawing(t, dNS, 240, 200)
				if gIn := imgNS.RGBAAt(120, 110).R; gIn < 35 {
					t.Fatalf("NormalSprite GPU point filter=%s: wall interior R=%d, want >= 35", filter, gIn)
				}
				if gOut := imgNS.RGBAAt(180, 110).R; gOut > 10 {
					t.Fatalf("NormalSprite GPU point filter=%s: behind wall R=%d, want <= 10", filter, gOut)
				}
			}

			// 4. DirectionalLight (horizontal +X and diagonal +45°) across EvaluateAt, drawShadowQuads, PCF5, and NormalSprite.
			for _, ang := range []float32{0, math.Pi / 4} {
				for _, filter := range []lights2d.ShadowFilter{lights2d.ShadowFilterNone, lights2d.ShadowFilterPCF5} {
					dl := lights2d.NewDirectionalLight(ang, core.RGB(0xffffff), 1.0)
					dl.ShadowFilter = filter
					sc := &lights2d.Scene{
						Mode:              lights2d.Multiply,
						Ambient:           core.RGBA(0x000000, 1),
						DirectionalLights: []*lights2d.DirectionalLight{dl},
						Occluders:         occs,
					}
					bx, by := float32(180), float32(110)
					if ang > 0 {
						bx, by = 160, 150 // behind bottom-right of wall along +45°
					}
					inR, _, _ := sc.EvaluateAt(120, 110)
					outR, _, _ := sc.EvaluateAt(bx, by)
					if !(inR >= 0.9) {
						t.Fatalf("dir ang=%v filter=%s: wall interior r=%v, want >= 0.9", ang, filter, inR)
					}
					if !(outR <= 0.05) {
						t.Fatalf("dir ang=%v filter=%s: behind wall (%v,%v) r=%v, want <= 0.05", ang, filter, bx, by, outR)
					}

					// Rendered shadow quads / filtered directional map check.
					d := core.NewDrawing(nil)
					d.SetFillColor(core.RGB(0xffffff))
					d.FillRect(0, 0, 240, 200)
					sc.Draw(d, bounds)
					img := renderDrawing(t, d, 240, 200)
					inPx := img.RGBAAt(120, 110)
					outPx := img.RGBAAt(int(bx), int(by))
					if inPx.R < 200 {
						t.Fatalf("rendered dir ang=%v filter=%s: wall interior R=%d, want >= 200", ang, filter, inPx.R)
					}
					if outPx.R > 15 {
						t.Fatalf("rendered dir ang=%v filter=%s: behind wall R=%d, want <= 15", ang, filter, outPx.R)
					}

					// NormalSprite CPU shading for directional light.
					nsIn := makeFlatNormalSprite(8, 8, 116, 106)
					nsIn.PreferCPU = true
					_ = nsIn.ImageSource(sc)
					if r := nsIn.Shaded().NRGBAAt(4, 4).R; r < 100 {
						t.Fatalf("NormalSprite dir ang=%v filter=%s: wall interior R=%d, want >= 100", ang, filter, r)
					}
					nsOut := makeFlatNormalSprite(8, 8, bx-4, by-4)
					nsOut.PreferCPU = true
					_ = nsOut.ImageSource(sc)
					if r := nsOut.Shaded().NRGBAAt(4, 4).R; r > 15 {
						t.Fatalf("NormalSprite dir ang=%v filter=%s: behind wall R=%d, want <= 15", ang, filter, r)
					}
				}
			}
		})
	}

	// Cache invalidation: flipping CullMode must invalidate NormalSprite cached version.
	ns := makeFlatNormalSprite(8, 8, 116, 106)
	ns.PreferCPU = true
	pt := lights2d.NewLight(50, 110, 200, core.RGB(0xffffff))
	pt.CastShadows = true
	sc := &lights2d.Scene{
		Ambient:   core.RGBA(0x000000, 1),
		Lights:    []*lights2d.Light{pt},
		Occluders: []lights2d.Occluder{cwWall},
	}
	s1 := ns.ImageSource(sc)
	rDisabled := ns.Shaded().NRGBAAt(4, 4).R
	sc.Occluders[0].CullMode = lights2d.CullCounterClockwise
	s2 := ns.ImageSource(sc)
	rCulled := ns.Shaded().NRGBAAt(4, 4).R
	if s1.Version == s2.Version {
		t.Fatalf("expected NormalSprite version to bump when CullMode changed (%d == %d)", s1.Version, s2.Version)
	}
	if rDisabled > 10 || rCulled < 35 {
		t.Fatalf("expected NormalSprite to brighten after CullMode switch: disabled=%d culled=%d", rDisabled, rCulled)
	}

	// Interior point light inside a closed CW polygon:
	// - CullDisabled: trapped inside (cannot see outside).
	// - CullClockwise: CW edges relative to interior point are culled -> shines out!
	// - CullCounterClockwise: CW edges block interior light -> trapped inside!
	insideOrigin := core.Point{X: 120, Y: 110}
	outsidePt := core.Point{X: 180, Y: 110}
	if lights2d.Visible(insideOrigin, outsidePt, []lights2d.Occluder{cwWall}) {
		t.Fatal("interior light + CullDisabled: expected light trapped inside wall")
	}
	cwCullCW := cwWall
	cwCullCW.CullMode = lights2d.CullClockwise
	if !lights2d.Visible(insideOrigin, outsidePt, []lights2d.Occluder{cwCullCW}) {
		t.Fatal("interior light + CW rect + CullClockwise: expected light to shine out")
	}
	cwCullCCW := cwWall
	cwCullCCW.CullMode = lights2d.CullCounterClockwise
	if lights2d.Visible(insideOrigin, outsidePt, []lights2d.Occluder{cwCullCCW}) {
		t.Fatal("interior light + CW rect + CullCounterClockwise: expected light trapped inside wall")
	}
}

func TestOpenPolylineOccluder(t *testing.T) {
	// L-shaped vertices: (100, 60) -> (100, 140) -> (180, 140).
	// Closing edge (if closed) runs diagonally from (180, 140) back to (100, 60).
	verts := []core.Point{
		{X: 100, Y: 60},
		{X: 100, Y: 140},
		{X: 180, Y: 140},
	}
	closedOcc := lights2d.PolygonOccluder(verts...)
	openOcc := lights2d.PolylineOccluder(verts...)
	if !openOcc.Open {
		t.Fatal("PolylineOccluder must set Open = true")
	}

	// Ray from (160, 80) to (120, 120) crosses the diagonal closing edge (180,140)->(100,60),
	// NOT either of the two open polyline edges.
	origin := core.Point{X: 160, Y: 80}
	acrossClosing := core.Point{X: 120, Y: 120}
	acrossVertical := core.Point{X: 60, Y: 100}

	if lights2d.Visible(origin, acrossClosing, []lights2d.Occluder{closedOcc}) {
		t.Fatal("closed polygon should block ray across closing edge")
	}
	if !lights2d.Visible(origin, acrossClosing, []lights2d.Occluder{openOcc}) {
		t.Fatal("open polyline must NOT block ray across omitted closing edge")
	}
	if lights2d.Visible(origin, acrossVertical, []lights2d.Occluder{openOcc}) {
		t.Fatal("open polyline must still block ray across actual segment (100,60)->(100,140)")
	}

	// VisibilityPolygon agrees.
	poly := lights2d.VisibilityPolygon(origin, 160, []lights2d.Occluder{openOcc})
	if !lights2d.PointInPolygon(acrossClosing, poly) {
		t.Fatal("expected point across omitted closing edge inside VisibilityPolygon")
	}
	if lights2d.PointInPolygon(acrossVertical, poly) {
		t.Fatal("expected point behind open polyline segment outside VisibilityPolygon")
	}

	// Directional light traveling from top-right to bottom-left (angle = 3*pi/4):
	// ray to (120, 120) only crosses closing edge (open -> lit; closed -> shadowed).
	dl := lights2d.NewDirectionalLight(3*math.Pi/4, core.RGB(0xffffff), 1.0)
	scClosed := &lights2d.Scene{
		DirectionalLights: []*lights2d.DirectionalLight{dl},
		Occluders:         []lights2d.Occluder{closedOcc},
	}
	scOpen := &lights2d.Scene{
		DirectionalLights: []*lights2d.DirectionalLight{dl},
		Occluders:         []lights2d.Occluder{openOcc},
	}
	cR, _, _ := scClosed.EvaluateAt(120, 120)
	oR, _, _ := scOpen.EvaluateAt(120, 120)
	if !(cR <= 0.05) || !(oR >= 0.95) {
		t.Fatalf("directional open vs closed mismatch: closed=%v open=%v", cR, oR)
	}

	// BuildOccluderSDF treats open polyline as unsigned (non-negative inside triangle)
	// and never bridges across a non-finite middle vertex [A, NaN, B].
	sdf := scOpen.BuildOccluderSDF(core.Bounds{Size: core.Size{Width: 200, Height: 200}}, 64)
	if sdf == nil {
		t.Fatal("BuildOccluderSDF returned nil")
	}
	if d := sdf.SampleSDF(120, 120); !(d >= 0) {
		t.Fatalf("open polyline SDF inside triangle = %v, want >= 0", d)
	}
	nanOpen := lights2d.PolylineOccluder(
		core.Point{X: 20, Y: 100},
		core.Point{X: core.Points(math.NaN()), Y: 100},
		core.Point{X: 180, Y: 100},
	)
	scNaN := &lights2d.Scene{Occluders: []lights2d.Occluder{nanOpen}}
	sdfNaN := scNaN.BuildOccluderSDF(core.Bounds{Size: core.Size{Width: 200, Height: 200}}, 64)
	if sdfNaN != nil {
		// If A->B were falsely bridged, SampleSDF(100, 100) would be ~0; with no valid segments it is large/positive.
		if d := sdfNaN.SampleSDF(100, 100); !(d >= 50) {
			t.Fatalf("open polyline [A, NaN, B] falsely bridged A->B in SDF: dist=%v", d)
		}
	}

	// One-sided CullMode on an open polyline: vertical edge (100,60)->(100,140)
	// blocks from one side and lets light pass from the opposite side.
	oneWayWall := lights2d.PolylineOccluder(
		core.Point{X: 100, Y: 60},
		core.Point{X: 100, Y: 140},
	)
	leftPt := core.Point{X: 50, Y: 100}
	rightPt := core.Point{X: 150, Y: 100}

	oneWayCW := oneWayWall
	oneWayCW.CullMode = lights2d.CullClockwise
	// From left (50,100), (L, (100,60), (100,140)) has cross = 50*40 - (-40)*50 = +4000 > 0 (CW -> culled!).
	if !lights2d.Visible(leftPt, rightPt, []lights2d.Occluder{oneWayCW}) {
		t.Fatal("open polyline CullClockwise: expected light from left to pass through")
	}
	// From right (150,100), cross = -4000 < 0 (CCW -> blocks!).
	if lights2d.Visible(rightPt, leftPt, []lights2d.Occluder{oneWayCW}) {
		t.Fatal("open polyline CullClockwise: expected light from right to be blocked")
	}

	oneWayCCW := oneWayWall
	oneWayCCW.CullMode = lights2d.CullCounterClockwise
	if lights2d.Visible(leftPt, rightPt, []lights2d.Occluder{oneWayCCW}) {
		t.Fatal("open polyline CullCounterClockwise: expected light from left to be blocked")
	}
	if !lights2d.Visible(rightPt, leftPt, []lights2d.Occluder{oneWayCCW}) {
		t.Fatal("open polyline CullCounterClockwise: expected light from right to pass through")
	}

	// Directional light matches open polyline one-sided CullMode from both directions.
	dlRight := lights2d.NewDirectionalLight(0, core.RGB(0xffffff), 1.0)      // +X (from left)
	dlLeft := lights2d.NewDirectionalLight(math.Pi, core.RGB(0xffffff), 1.0) // -X (from right)
	scFromLeft := &lights2d.Scene{DirectionalLights: []*lights2d.DirectionalLight{dlRight}, Occluders: []lights2d.Occluder{oneWayCW}}
	scFromRight := &lights2d.Scene{DirectionalLights: []*lights2d.DirectionalLight{dlLeft}, Occluders: []lights2d.Occluder{oneWayCW}}
	if r, _, _ := scFromLeft.EvaluateAt(150, 100); !(r >= 0.95) {
		t.Fatalf("open polyline CullClockwise directional +X: got r=%v, want >= 0.95", r)
	}
	if r, _, _ := scFromRight.EvaluateAt(50, 100); !(r <= 0.05) {
		t.Fatalf("open polyline CullClockwise directional -X: got r=%v, want <= 0.05", r)
	}

	// Degenerate vertex counts (0, 1, 2) never panic.
	for _, occ := range []lights2d.Occluder{
		lights2d.PolylineOccluder(),
		lights2d.PolylineOccluder(core.Point{X: 10, Y: 10}),
		lights2d.PolylineOccluder(core.Point{X: 10, Y: 10}, core.Point{X: 50, Y: 10}),
	} {
		_ = lights2d.VisibilityPolygon(core.Point{X: 30, Y: 30}, 100, []lights2d.Occluder{occ})
		_ = lights2d.Visible(core.Point{X: 30, Y: 30}, core.Point{X: 30, Y: 0}, []lights2d.Occluder{occ})
		sc := &lights2d.Scene{
			Lights:    []*lights2d.Light{lights2d.NewLight(30, 30, 100, core.RGB(0xffffff))},
			Occluders: []lights2d.Occluder{occ},
		}
		sc.Lights[0].CastShadows = true
		sc.Draw(core.NewDrawing(nil), core.Bounds{Size: core.Size{Width: 100, Height: 100}})
		_, _, _ = sc.EvaluateAt(30, 0)
		_ = sc.BuildOccluderSDF(core.Bounds{Size: core.Size{Width: 100, Height: 100}}, 32)
	}
}

func TestLightTextureOffsetAndRotation(t *testing.T) {
	cookie := makeSolidCookie(24, 24, color.RGBA{R: 255, G: 255, B: 255, A: 255})
	bounds := core.Bounds{Size: core.Size{Width: 200, Height: 200}}

	// Light at (60, 100) with TextureOffset (+40, 0) shifts cookie center to (100, 100).
	l := lights2d.NewLight(60, 100, 30, core.RGB(0xffffff))
	l.Texture = cookie
	l.TextureOffset = core.Point{X: 40, Y: 0}
	l.CastShadows = true

	render := func(sc *lights2d.Scene) *image.RGBA {
		d := core.NewDrawing(nil)
		d.SetFillColor(core.RGB(0xffffff))
		d.FillRect(0, 0, 200, 200)
		sc.Draw(d, bounds)
		return renderDrawing(t, d, 200, 200)
	}

	// Without occluders: (100, 100) is bright (inside offset cookie), (60, 100) is dark (outside cookie).
	sc := &lights2d.Scene{
		Mode:    lights2d.Multiply,
		Ambient: core.RGBA(0x000000, 1),
		Lights:  []*lights2d.Light{l},
	}
	img := render(sc)
	if px := img.RGBAAt(100, 100); px.R < 200 {
		t.Fatalf("offset cookie center (100,100) R=%d, want >= 200", px.R)
	}
	if px := img.RGBAAt(60, 100); px.R > 15 {
		t.Fatalf("shadow origin (60,100) outside offset cookie R=%d, want <= 15", px.R)
	}

	// Place a wall at x=80 between shadow origin (60,100) and cookie center (100,100):
	// shadows are cast from (60,100), so (100,100) MUST be shadowed!
	wall := lights2d.SegmentOccluder(lights2d.Segment{
		A: core.Point{X: 80, Y: 60},
		B: core.Point{X: 80, Y: 140},
	})
	sc.Occluders = []lights2d.Occluder{wall}
	for _, filter := range []lights2d.ShadowFilter{lights2d.ShadowFilterNone, lights2d.ShadowFilterPCF5} {
		l.ShadowFilter = filter
		imgWall := render(sc)
		if px := imgWall.RGBAAt(100, 100); px.R > 15 {
			t.Fatalf("filter=%s: cookie behind wall from shadow origin R=%d, want <= 15", filter, px.R)
		}
	}

	// Rotated cookie: ConeAngle = pi/2 (+90° in Y-down) rotates local (+40, 0) to (0, +40) -> (60, 140).
	l.ShadowFilter = lights2d.ShadowFilterNone
	l.ConeAngle = math.Pi / 2
	sc.Occluders = nil
	imgRot := render(sc)
	if px := imgRot.RGBAAt(60, 140); px.R < 200 {
		t.Fatalf("rotated offset cookie (60,140) R=%d, want >= 200", px.R)
	}
	if px := imgRot.RGBAAt(100, 100); px.R > 15 {
		t.Fatalf("old unrotated center (100,100) R=%d, want <= 15", px.R)
	}

	// Non-blocking occluder off to the side under ShadowFilterPCF5 exercises the
	// filtered GPU/CPU CookieOffset path and verifies the lit cookie actually shifts
	// both unrotated (+40, 0 -> (100,100)) and rotated by +90° (0, +40 -> (60,140)).
	sideWall := lights2d.SegmentOccluder(lights2d.Segment{
		A: core.Point{X: 10, Y: 10},
		B: core.Point{X: 30, Y: 10},
	})
	sc.Occluders = []lights2d.Occluder{sideWall}
	l.ShadowFilter = lights2d.ShadowFilterPCF5
	l.ConeAngle = 0
	l.TextureOffset = core.Point{X: 40, Y: 0}
	imgPCF := render(sc)
	if px := imgPCF.RGBAAt(100, 100); px.R < 200 {
		t.Fatalf("PCF5 offset cookie center (100,100) R=%d, want >= 200", px.R)
	}
	if px := imgPCF.RGBAAt(60, 100); px.R > 15 {
		t.Fatalf("PCF5 shadow origin (60,100) outside offset cookie R=%d, want <= 15", px.R)
	}
	l.ConeAngle = math.Pi / 2
	imgPCFRot := render(sc)
	if px := imgPCFRot.RGBAAt(60, 140); px.R < 200 {
		t.Fatalf("PCF5 rotated offset cookie (60,140) R=%d, want >= 200", px.R)
	}
	if px := imgPCFRot.RGBAAt(100, 100); px.R > 15 {
		t.Fatalf("PCF5 old unrotated center (100,100) R=%d, want <= 15", px.R)
	}

	// Non-finite TextureOffset safely falls back to (0, 0) centered at (60, 100).
	sc.Occluders = nil
	l.ShadowFilter = lights2d.ShadowFilterNone
	l.ConeAngle = 0
	l.TextureOffset = core.Point{X: core.Points(math.NaN()), Y: core.Points(math.Inf(1))}
	imgNaN := render(sc)
	if px := imgNaN.RGBAAt(60, 100); px.R < 200 {
		t.Fatalf("non-finite TextureOffset fallback center (60,100) R=%d, want >= 200", px.R)
	}
}

func TestLightAndDirectionalLightRangeBounds(t *testing.T) {
	pt := lights2d.NewLight(50, 50, 100, core.RGB(0xff0000))
	pt.RangeLayerMin = intPtr(0)
	pt.RangeLayerMax = intPtr(2)
	pt.RangeZMin = intPtr(-5)
	pt.RangeZMax = intPtr(-1)

	dl := lights2d.NewDirectionalLight(0, core.RGB(0x00ff00), 1.0)
	dl.SetLayerRange(-2, 0).SetZRange(0, 10)

	unbounded := lights2d.NewLight(50, 50, 100, core.RGB(0x0000ff))

	sc := &lights2d.Scene{
		Mode:              lights2d.Multiply,
		Ambient:           core.RGBA(0x000000, 1),
		Lights:            []*lights2d.Light{pt, unbounded},
		DirectionalLights: []*lights2d.DirectionalLight{dl},
	}
	if !sc.HasRangeBounds() || !sc.HasLayerRangeBounds() || !sc.HasZRangeBounds() {
		t.Fatal("expected HasRangeBounds/HasLayerRangeBounds/HasZRangeBounds to be true")
	}

	// Layer -1, Z -3: pt excluded (layer -1 < 0), dl excluded (z -3 < 0), unbounded included.
	r, g, b := sc.EvaluateAtRange(50, 50, 1, lights2d.RangeFilter{HasLayer: true, Layer: -1, HasZ: true, Z: -3})
	if !(r <= 0.01) || !(g <= 0.01) || !(b >= 0.9) {
		t.Fatalf("layer=-1 z=-3 got (%v,%v,%v), want (0,0,1)", r, g, b)
	}

	// Layer 0, Z -3: pt included (layer 0 in [0,2], z -3 in [-5,-1]), dl excluded (z -3 < 0), unbounded included.
	r, g, b = sc.EvaluateAtRange(50, 50, 1, lights2d.RangeFilter{HasLayer: true, Layer: 0, HasZ: true, Z: -3})
	if !(r >= 0.9) || !(g <= 0.01) || !(b >= 0.9) {
		t.Fatalf("layer=0 z=-3 got (%v,%v,%v), want (1,0,1)", r, g, b)
	}

	// Layer 0, Z 0: pt excluded (z 0 > -1), dl included (layer 0 in [-2,0], z 0 in [0,10]), unbounded included.
	r, g, b = sc.EvaluateAtRange(50, 50, 1, lights2d.RangeFilter{HasLayer: true, Layer: 0, HasZ: true, Z: 0})
	if !(r <= 0.01) || !(g >= 0.9) || !(b >= 0.9) {
		t.Fatalf("layer=0 z=0 got (%v,%v,%v), want (0,1,1)", r, g, b)
	}

	// Verify DrawMaskRange and WithRange produce matching rendered pixels.
	bounds := core.Bounds{Size: core.Size{Width: 100, Height: 100}}
	renderRF := func(useWithRange bool, rf lights2d.RangeFilter) color.RGBA {
		d := core.NewDrawing(nil)
		d.SetFillColor(core.RGB(0xffffff))
		d.FillRect(0, 0, 100, 100)
		if useWithRange {
			sc.WithRange(rf, func() {
				sc.DrawMask(d, bounds, 1)
			})
		} else {
			sc.DrawMaskRange(d, bounds, 1, rf)
		}
		img := renderDrawing(t, d, 100, 100)
		return img.RGBAAt(50, 50)
	}

	rf0 := lights2d.RangeFilter{HasLayer: true, Layer: 0, HasZ: true, Z: -3}
	pxDirect := renderRF(false, rf0)
	pxScoped := renderRF(true, rf0)
	if pxDirect.R < 200 || pxDirect.G > 10 || pxDirect.B < 200 {
		t.Fatalf("DrawMaskRange layer=0 z=-3 pixel=%+v, want R>=200 G<=10 B>=200", pxDirect)
	}
	if pxDirect != pxScoped {
		t.Fatalf("WithRange pixel %+v != DrawMaskRange pixel %+v", pxScoped, pxDirect)
	}

	// Verify NormalSprite CPU (ImageSource + cache invalidation) and GPU (Draw) respect WithRange.
	nsCPU := makeFlatNormalSprite(8, 8, 46, 46)
	nsCPU.PreferCPU = true
	rfLayer0ZNeg := lights2d.RangeFilter{HasLayer: true, Layer: 0, HasZ: true, Z: -3} // red pt + blue unbounded
	rfLayer0ZZero := lights2d.RangeFilter{HasLayer: true, Layer: 0, HasZ: true, Z: 0} // green dl + blue unbounded
	var srcA, srcB core.ImageSource
	var pxA, pxB color.NRGBA
	sc.WithRange(rfLayer0ZNeg, func() {
		srcA = nsCPU.ImageSource(sc)
		pxA = nsCPU.Shaded().NRGBAAt(4, 4)
	})
	sc.WithRange(rfLayer0ZZero, func() {
		srcB = nsCPU.ImageSource(sc)
		pxB = nsCPU.Shaded().NRGBAAt(4, 4)
	})
	if srcA.Version == srcB.Version {
		t.Fatalf("NormalSprite CPU cache version did not change across WithRange scopes (%d == %d)", srcA.Version, srcB.Version)
	}
	if pxA.R < 100 || pxA.G > 10 || pxA.B < 100 {
		t.Fatalf("NormalSprite CPU layer=0 z=-3 = %+v, want R>=100 G<=10 B>=100", pxA)
	}
	if pxB.R > 10 || pxB.G < 100 || pxB.B < 100 {
		t.Fatalf("NormalSprite CPU layer=0 z=0 = %+v, want R<=10 G>=100 B>=100", pxB)
	}

	// NormalSprite GPU Draw under WithRange.
	nsGPU := makeFlatNormalSprite(8, 8, 46, 46)
	renderNS := func(rf lights2d.RangeFilter) color.RGBA {
		d := core.NewDrawing(nil)
		d.SetFillColor(core.RGB(0x000000))
		d.FillRect(0, 0, 100, 100)
		sc.WithRange(rf, func() {
			nsGPU.Draw(d, sc)
		})
		return renderDrawing(t, d, 100, 100).RGBAAt(50, 50)
	}
	gA := renderNS(rfLayer0ZNeg)
	gB := renderNS(rfLayer0ZZero)
	if gA.R < 100 || gA.G > 10 || gA.B < 100 {
		t.Fatalf("NormalSprite GPU layer=0 z=-3 = %+v, want R>=100 G<=10 B>=100", gA)
	}
	if gB.R > 10 || gB.G < 100 || gB.B < 100 {
		t.Fatalf("NormalSprite GPU layer=0 z=0 = %+v, want R<=10 G>=100 B>=100", gB)
	}
}

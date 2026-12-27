package sprite_test

import (
	"image"
	"image/color"
	"math"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/gametest"
	"github.com/nsgo-dev/nsgo-game/pkg/math2d"
	"github.com/nsgo-dev/nsgo-game/pkg/sprite"
	"github.com/nsgo-dev/nsgo/core"
)

func countDrawVerticesOps(d *core.Drawing) int {
	n := 0
	for i := range d.Ops {
		if d.Ops[i].Kind == core.DrawVertices {
			n++
		}
	}
	return n
}

func makeStripeTexture(w, h int) core.ImageSource {
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		for x := range w {
			if x < w/2 {
				img.SetRGBA(x, y, color.RGBA{R: 240, G: 60, B: 40, A: 255})
			} else {
				img.SetRGBA(x, y, color.RGBA{R: 40, G: 120, B: 240, A: 255})
			}
		}
	}
	return core.ImageSource{
		Pixels: img,
		Size:   core.Size{Width: core.Points(w), Height: core.Points(h)},
	}
}

func TestMesh2DDrawTexturedVertexColoredTransformAndContains(t *testing.T) {
	tex := makeStripeTexture(16, 16)
	m := sprite.NewMesh2D(
		[]math2d.Vec2{{X: 0, Y: 0}, {X: 40, Y: 0}, {X: 40, Y: 40}, {X: 0, Y: 40}},
		[]math2d.Vec2{{X: 0, Y: 0}, {X: 1, Y: 0}, {X: 1, Y: 1}, {X: 0, Y: 1}},
		[]uint16{0, 1, 2, 0, 2, 3},
	)
	m.Texture = tex
	m.X, m.Y = 10, 12

	d := core.NewDrawing(nil)
	m.Draw(d)
	if got := countDrawVerticesOps(d); got != 1 {
		t.Fatalf("Mesh2D DrawVertices ops = %d, want 1", got)
	}
	img := gametest.RenderOps(80, 80, d)
	// Left half (x=18, y=30) samples red stripe; right half (x=42, y=30) samples blue stripe.
	left := img.RGBAAt(18, 30)
	right := img.RGBAAt(42, 30)
	if left.R < 200 || left.B > 80 || left.A != 255 {
		t.Fatalf("left stripe pixel = %v, want red", left)
	}
	if right.B < 200 || right.R > 80 || right.A != 255 {
		t.Fatalf("right stripe pixel = %v, want blue", right)
	}
	if out := img.RGBAAt(4, 4); out.A != 0 {
		t.Fatalf("outside mesh pixel = %v, want transparent", out)
	}

	// Bounds & Contains with translation and mask.
	b := m.Bounds()
	if !(math.Abs(float64(b.X)-10) <= 1e-3) || !(math.Abs(float64(b.Y)-12) <= 1e-3) ||
		!(math.Abs(float64(b.W)-40) <= 1e-3) || !(math.Abs(float64(b.H)-40) <= 1e-3) {
		t.Fatalf("Mesh2D Bounds = %+v, want {10 12 40 40}", b)
	}
	if !m.Contains(math2d.Vec2{X: 30, Y: 32}) {
		t.Fatal("Mesh2D.Contains interior returned false")
	}
	if m.Contains(math2d.Vec2{X: 5, Y: 5}) {
		t.Fatal("Mesh2D.Contains exterior returned true")
	}
	mask := sprite.RectMask(core.Bounds{Origin: core.Point{X: 10, Y: 12}, Size: core.Size{Width: 15, Height: 40}})
	m.Mask = &mask
	if !m.Contains(math2d.Vec2{X: 20, Y: 30}) || m.Contains(math2d.Vec2{X: 40, Y: 30}) {
		t.Fatal("Mesh2D.Contains did not honor Mask")
	}

	// Untextured vertex-colored mesh with Tint.
	vc := sprite.NewMesh2D(
		[]math2d.Vec2{{X: 0, Y: 0}, {X: 40, Y: 0}, {X: 40, Y: 40}, {X: 0, Y: 40}},
		nil,
		[]uint16{0, 1, 2, 0, 2, 3},
	)
	vc.Colors = []core.Color{
		core.RGB(0x00ff00), core.RGB(0x00ff00),
		core.RGB(0x00ff00), core.RGB(0x00ff00),
	}
	vc.Tint = core.RGB(0xffffff)
	d2 := core.NewDrawing(nil)
	vc.Draw(d2)
	if got := countDrawVerticesOps(d2); got != 1 {
		t.Fatalf("untextured Mesh2D DrawVertices ops = %d, want 1", got)
	}
	img2 := gametest.RenderOps(60, 60, d2)
	if got := img2.RGBAAt(20, 20); got != (color.RGBA{R: 0, G: 255, B: 0, A: 255}) {
		t.Fatalf("vertex-colored Mesh2D pixel = %v, want green", got)
	}
}

func TestMesh2DSafetyGuards(t *testing.T) {
	d := core.NewDrawing(nil)
	var nilMesh *sprite.Mesh2D
	nilMesh.Draw(d)
	if nilMesh.Contains(math2d.Vec2{X: 1, Y: 1}) {
		t.Fatal("nil Mesh2D.Contains returned true")
	}

	// Zero-value Mesh2D (Alpha == 0, Scale == 0) draws nothing.
	(&sprite.Mesh2D{
		Vertices: []math2d.Vec2{{X: 0, Y: 0}, {X: 10, Y: 0}, {X: 0, Y: 10}},
		Indices:  []uint16{0, 1, 2},
	}).Draw(d)

	// Alpha <= 0 and Tint alpha 0 draw nothing.
	m := sprite.NewMesh2D(
		[]math2d.Vec2{{X: 0, Y: 0}, {X: 20, Y: 0}, {X: 0, Y: 20}},
		nil,
		[]uint16{0, 1, 2},
	)
	m.Alpha = 0
	m.Draw(d)
	m.Alpha = -1
	m.Draw(d)
	m.Alpha = 1
	m.Tint = core.RGBA(0xff0000, 0)
	m.Draw(d)
	if len(d.Ops) != 0 {
		t.Fatalf("hidden meshes emitted %d ops, want 0", len(d.Ops))
	}

	// Out-of-range indices, trailing indices, mismatched UV/Color lengths, and NaN vertex handled cleanly.
	m.Tint = 0
	m.Vertices = []math2d.Vec2{
		{X: 0, Y: 0}, {X: 30, Y: 0}, {X: 0, Y: 30},
		{X: float32(math.NaN()), Y: 5},
	}
	m.UVs = []math2d.Vec2{{X: 0, Y: 0}} // shorter than Vertices
	m.Colors = []core.Color{core.RGB(0xff0000)}
	m.Indices = []uint16{
		0, 1, 99, // out of range -> skipped
		0, 1, 3, // NaN vertex -> skipped
		0, 1, 2, // valid triangle
		0, 1, // trailing non-multiple-of-3 -> ignored
	}
	m.Draw(d)
	if got := countDrawVerticesOps(d); got != 1 {
		t.Fatalf("mixed valid/invalid Mesh2D DrawVertices ops = %d, want 1", got)
	}
}

func TestMesh2DZeroAllocsOnInPlaceMutation(t *testing.T) {
	tex := makeStripeTexture(16, 16)
	m := sprite.NewMesh2D(
		[]math2d.Vec2{{X: 0, Y: 0}, {X: 40, Y: 0}, {X: 40, Y: 40}, {X: 0, Y: 40}},
		[]math2d.Vec2{{X: 0, Y: 0}, {X: 1, Y: 0}, {X: 1, Y: 1}, {X: 0, Y: 1}},
		[]uint16{0, 1, 2, 0, 2, 3},
	)
	m.Texture = tex
	d := core.NewDrawing(nil)
	// Warm up both Mesh2D scratch buffer and Drawing internal buffers.
	m.Draw(d)

	var frame float32
	allocs := testing.AllocsPerRun(100, func() {
		frame += 0.1
		m.Vertices[1].Y = float32(math.Sin(float64(frame))) * 4
		m.Vertices[2].X = 40 + float32(math.Cos(float64(frame)))*4
		d.Reset()
		m.Draw(d)
	})
	if allocs != 0 {
		t.Fatalf("Mesh2D steady-state Draw allocs on in-place mutation = %v, want 0", allocs)
	}
}

func TestMeshPlaneGridDeformationResetAndZeroAllocs(t *testing.T) {
	tex := makeStripeTexture(16, 16)
	plane := sprite.NewMeshPlane(80, 60, 4, 3)
	plane.Texture = tex
	if got := len(plane.Vertices); got != (4+1)*(3+1) {
		t.Fatalf("MeshPlane Vertices = %d, want 20", got)
	}
	if got := len(plane.Indices); got != 4*3*2*3 {
		t.Fatalf("MeshPlane Indices = %d, want 72", got)
	}
	if uv := plane.UVs[len(plane.UVs)-1]; !(math.Abs(float64(uv.X)-1) <= 1e-5) || !(math.Abs(float64(uv.Y)-1) <= 1e-5) {
		t.Fatalf("MeshPlane bottom-right UV = %+v, want {1 1}", uv)
	}

	// Deform interior vertex in place via VertexAt.
	v := plane.VertexAt(2, 1)
	if v == nil {
		t.Fatal("VertexAt(2, 1) returned nil")
	}
	orig := *v
	v.Y += 10
	if plane.VertexAt(-1, 0) != nil || plane.VertexAt(5, 0) != nil {
		t.Fatal("out-of-bounds VertexAt did not return nil")
	}

	d := core.NewDrawing(nil)
	plane.Draw(d)
	if got := countDrawVerticesOps(d); got != 1 {
		t.Fatalf("MeshPlane DrawVertices ops = %d, want 1", got)
	}
	img := gametest.RenderOps(100, 80, d)
	if got := img.RGBAAt(20, 30); got.R < 200 || got.A != 255 {
		t.Fatalf("MeshPlane left pixel = %v, want red", got)
	}
	if got := img.RGBAAt(60, 30); got.B < 200 || got.A != 255 {
		t.Fatalf("MeshPlane right pixel = %v, want blue", got)
	}

	// ResetVertices restores original grid with 0 allocs.
	plane.ResetVertices()
	if got := *plane.VertexAt(2, 1); got != orig {
		t.Fatalf("after ResetVertices, VertexAt(2,1) = %+v, want %+v", got, orig)
	}

	// Steady-state deformation + Draw performs 0 heap allocations.
	var phase float64
	allocs := testing.AllocsPerRun(100, func() {
		phase += 0.1
		for r := 0; r <= plane.Rows; r++ {
			for c := 0; c <= plane.Cols; c++ {
				pt := plane.VertexAt(c, r)
				pt.Y = float32(r)*20 + float32(math.Sin(phase+float64(c)))*3
			}
		}
		d.Reset()
		plane.Draw(d)
	})
	if allocs != 0 {
		t.Fatalf("MeshPlane steady-state deform+Draw allocs = %v, want 0", allocs)
	}

	// Invalid constructors safely draw nothing.
	bad := sprite.NewMeshPlane(-10, 20, 0, 2)
	dBad := core.NewDrawing(nil)
	bad.Draw(dBad)
	if len(dBad.Ops) != 0 {
		t.Fatalf("invalid MeshPlane drew %d ops, want 0", len(dBad.Ops))
	}
}

func TestMeshRopeRibbonModesFoldbackAndZeroAllocs(t *testing.T) {
	tex := makeStripeTexture(16, 8)
	pts := []math2d.Vec2{
		{X: 10, Y: 40},
		{X: 50, Y: 40},
		{X: 90, Y: 40},
		{X: 130, Y: 40},
	}
	rope := sprite.NewMeshRope(pts, 12)
	rope.Texture = tex
	rope.TextureMode = sprite.LineTextureStretch

	d := core.NewDrawing(nil)
	rope.Draw(d)
	if got := countDrawVerticesOps(d); got != 1 {
		t.Fatalf("MeshRope DrawVertices ops = %d, want 1", got)
	}
	img := gametest.RenderOps(150, 80, d)
	if got := img.RGBAAt(30, 40); got.R < 200 || got.A != 255 {
		t.Fatalf("stretched MeshRope left pixel = %v, want red", got)
	}
	if got := img.RGBAAt(110, 40); got.B < 200 || got.A != 255 {
		t.Fatalf("stretched MeshRope right pixel = %v, want blue", got)
	}
	if !rope.Contains(math2d.Vec2{X: 70, Y: 40}) || rope.Contains(math2d.Vec2{X: 70, Y: 10}) {
		t.Fatal("MeshRope.Contains mismatch")
	}

	// Tiled mode + TextureOffset scrolls pattern cleanly.
	// Width=12, tex=16x8 => tileLen = 12 * 16/8 = 24pt (0..12 red, 12..24 blue).
	rope.TextureMode = sprite.LineTextureTile
	rope.TextureOffset = 0
	dTile0 := core.NewDrawing(nil)
	rope.Draw(dTile0)
	imgTile0 := gametest.RenderOps(150, 80, dTile0)
	p0 := imgTile0.RGBAAt(16, 40) // dist=6 => first half of tile (red)

	rope.TextureOffset = 12 // shift by half tile => dist=6 maps to u=18 (blue)
	dTile1 := core.NewDrawing(nil)
	rope.Draw(dTile1)
	imgTile1 := gametest.RenderOps(150, 80, dTile1)
	p1 := imgTile1.RGBAAt(16, 40)
	if p0.R < 200 || p1.B < 200 {
		t.Fatalf("MeshRope TextureOffset scroll failed: offset=0 pixel=%v, offset=12 pixel=%v", p0, p1)
	}

	// Coincident points, 180-degree foldback, single point, and NaN do not panic or produce NaN.
	fold := sprite.NewMeshRope([]math2d.Vec2{
		{X: 10, Y: 20}, {X: 10, Y: 20}, {X: 60, Y: 20}, {X: 20, Y: 20},
	}, 10)
	dFold := core.NewDrawing(nil)
	fold.Draw(dFold)
	if got := countDrawVerticesOps(dFold); got != 1 {
		t.Fatalf("foldback MeshRope DrawVertices ops = %d, want 1", got)
	}
	for i, v := range dFold.Vertices {
		if math.IsNaN(float64(v.Position.X)) || math.IsNaN(float64(v.Position.Y)) {
			t.Fatalf("foldback MeshRope produced NaN at vert %d", i)
		}
	}

	nanRope := sprite.NewMeshRope([]math2d.Vec2{{X: 0, Y: 0}, {X: float32(math.NaN()), Y: 10}}, 10)
	dNaN := core.NewDrawing(nil)
	nanRope.Draw(dNaN)
	if len(dNaN.Ops) != 0 {
		t.Fatalf("NaN MeshRope emitted %d ops, want 0", len(dNaN.Ops))
	}

	// Steady-state spine mutation + Draw performs 0 heap allocations.
	rope.TextureMode = sprite.LineTextureStretch
	rope.TextureOffset = 0
	dAlloc := core.NewDrawing(nil)
	rope.Draw(dAlloc) // warm up
	var tAnim float64
	allocs := testing.AllocsPerRun(100, func() {
		tAnim += 0.1
		for i := range rope.Points {
			rope.Points[i].Y = 40 + float32(math.Sin(tAnim+float64(i)))*6
		}
		dAlloc.Reset()
		rope.Draw(dAlloc)
	})
	if allocs != 0 {
		t.Fatalf("MeshRope steady-state spine mutation + Draw allocs = %v, want 0", allocs)
	}
}

func TestPolygonMultiHolesPixelAndTriangulation(t *testing.T) {
	outer := []math2d.Vec2{
		{X: 10, Y: 10}, {X: 210, Y: 10}, {X: 210, Y: 110}, {X: 10, Y: 110},
	}
	hole1 := []math2d.Vec2{
		{X: 25, Y: 30}, {X: 65, Y: 30}, {X: 65, Y: 90}, {X: 25, Y: 90},
	}
	hole2 := []math2d.Vec2{
		{X: 90, Y: 30}, {X: 130, Y: 30}, {X: 130, Y: 90}, {X: 90, Y: 90},
	}
	hole3 := []math2d.Vec2{
		{X: 155, Y: 30}, {X: 195, Y: 30}, {X: 195, Y: 90}, {X: 155, Y: 90},
	}

	t.Run("solid_three_holes", func(t *testing.T) {
		p := &sprite.Polygon{
			Points: outer,
			Holes:  [][]math2d.Vec2{hole1, hole2, hole3},
			Color:  core.RGB(0x33aa66),
		}
		d := core.NewDrawing(nil)
		p.Draw(d)
		if got := countDrawVerticesOps(d); got != 1 {
			t.Fatalf("multi-hole Polygon DrawVertices ops = %d, want 1", got)
		}
		img := gametest.RenderOps(220, 120, d)
		// Every hole center must remain completely transparent.
		for _, pt := range []image.Point{{45, 60}, {110, 60}, {175, 60}} {
			if got := img.RGBAAt(pt.X, pt.Y); got.A != 0 {
				t.Fatalf("hole interior pixel at %v = %v, want transparent", pt, got)
			}
			if p.Contains(math2d.Vec2{X: float32(pt.X), Y: float32(pt.Y)}) {
				t.Fatalf("Polygon.Contains(%v) = true inside hole, want false", pt)
			}
		}
		// Solid pillars and top/bottom bars must be filled.
		for _, pt := range []image.Point{{18, 60}, {78, 60}, {142, 60}, {202, 60}, {110, 18}, {110, 102}} {
			if got := img.RGBAAt(pt.X, pt.Y); got != (color.RGBA{R: 0x33, G: 0xaa, B: 0x66, A: 255}) {
				t.Fatalf("solid pixel at %v = %v, want #33aa66", pt, got)
			}
			if !p.Contains(math2d.Vec2{X: float32(pt.X), Y: float32(pt.Y)}) {
				t.Fatalf("Polygon.Contains(%v) = false on solid region, want true", pt)
			}
		}
	})

	t.Run("vertex_colored_two_holes", func(t *testing.T) {
		p := &sprite.Polygon{
			Points: outer,
			Holes:  [][]math2d.Vec2{hole1, hole3},
			Color:  core.RGB(0xdd8844),
			VertexColors: []core.Color{
				core.RGB(0xff4444), core.RGB(0x44ff44),
				core.RGB(0x4444ff), core.RGB(0xffff44),
			},
		}
		d := core.NewDrawing(nil)
		p.Draw(d)
		img := gametest.RenderOps(220, 120, d)
		if got := img.RGBAAt(45, 60); got.A != 0 {
			t.Fatalf("hole1 center = %v, want transparent", got)
		}
		if got := img.RGBAAt(175, 60); got.A != 0 {
			t.Fatalf("hole3 center = %v, want transparent", got)
		}
		if got := img.RGBAAt(110, 60); got.A != 255 {
			t.Fatalf("solid middle = %v, want opaque", got)
		}
	})

	t.Run("tiled_textured_holes", func(t *testing.T) {
		tex := makeCheckerTexture(16, 16, color.RGBA{220, 180, 120, 255}, color.RGBA{90, 70, 50, 255})
		p := &sprite.Polygon{
			Points:       outer,
			Holes:        [][]math2d.Vec2{hole1, hole2},
			Texture:      tex,
			TextureScale: 1,
		}
		d := core.NewDrawing(nil)
		p.Draw(d)
		img := gametest.RenderOps(220, 120, d)
		if got := img.RGBAAt(45, 60); got.A != 0 {
			t.Fatalf("textured hole1 center = %v, want transparent", got)
		}
		if got := img.RGBAAt(110, 60); got.A != 0 {
			t.Fatalf("textured hole2 center = %v, want transparent", got)
		}
		if got := img.RGBAAt(175, 60); got.A != 255 {
			t.Fatalf("textured solid right = %v, want opaque", got)
		}
	})

	t.Run("concave_outer_and_degenerate_holes", func(t *testing.T) {
		// C-shaped concave outer with a notch protruding toward the hole, plus degenerate/external holes.
		concave := []math2d.Vec2{
			{X: 0, Y: 0}, {X: 120, Y: 0}, {X: 120, Y: 40},
			{X: 90, Y: 50}, {X: 120, Y: 60}, {X: 120, Y: 100}, {X: 0, Y: 100},
		}
		innerHole := []math2d.Vec2{
			{X: 20, Y: 30}, {X: 50, Y: 30}, {X: 50, Y: 70}, {X: 20, Y: 70},
		}
		p := &sprite.Polygon{
			Points: concave,
			Holes: [][]math2d.Vec2{
				{{X: 1, Y: 1}, {X: 2, Y: 2}},                                             // < 3 pts
				{{X: 10, Y: 10}, {X: 20, Y: 10}, {X: 30, Y: 10}},                         // zero area
				{{X: 10, Y: 10}, {X: float32(math.NaN()), Y: 10}, {X: 20, Y: 20}},        // NaN
				{{X: 300, Y: 300}, {X: 320, Y: 300}, {X: 320, Y: 320}, {X: 300, Y: 320}}, // outside outer
				innerHole,
			},
			Color: core.RGB(0x5588dd),
		}
		d := core.NewDrawing(nil)
		p.Draw(d)
		img := gametest.RenderOps(140, 120, d)
		if got := img.RGBAAt(35, 50); got.A != 0 {
			t.Fatalf("hole interior pixel = %v, want transparent", got)
		}
		if got := img.RGBAAt(110, 50); got.A != 0 {
			t.Fatalf("concave exterior notch pixel = %v, want transparent", got)
		}
		if got := img.RGBAAt(70, 50); got.A != 255 {
			t.Fatalf("solid interior pixel = %v, want opaque", got)
		}
	})
}

func TestLineDashTextureOffsetAndAntialiased(t *testing.T) {
	t.Run("dash_and_dash_offset_pixels", func(t *testing.T) {
		l := &sprite.Line{
			Points: []math2d.Vec2{{X: 10, Y: 20}, {X: 110, Y: 20}},
			Width:  10,
			Color:  core.RGB(0xff4422),
			Dash:   []float32{20, 20},
		}
		d := core.NewDrawing(nil)
		l.Draw(d)
		if got := countDrawVerticesOps(d); got != 1 {
			t.Fatalf("dashed Line DrawVertices ops = %d, want 1", got)
		}
		img := gametest.RenderOps(130, 40, d)
		// [10..30] dash, [30..50] gap, [50..70] dash, [70..90] gap, [90..110] dash.
		if got := img.RGBAAt(20, 20); got.A != 255 {
			t.Fatalf("first dash pixel (20,20) = %v, want opaque", got)
		}
		if got := img.RGBAAt(40, 20); got.A != 0 {
			t.Fatalf("first gap pixel (40,20) = %v, want transparent", got)
		}
		if got := img.RGBAAt(60, 20); got.A != 255 {
			t.Fatalf("second dash pixel (60,20) = %v, want opaque", got)
		}
		if !l.Contains(math2d.Vec2{X: 20, Y: 20}) || l.Contains(math2d.Vec2{X: 40, Y: 20}) {
			t.Fatal("Line.Contains did not respect dash gaps")
		}

		// Negative DashOffset=-20 shifts dashes by half period so [10..30] becomes gap and [30..50] becomes dash.
		l.DashOffset = -20
		d2 := core.NewDrawing(nil)
		l.Draw(d2)
		img2 := gametest.RenderOps(130, 40, d2)
		if got := img2.RGBAAt(20, 20); got.A != 0 {
			t.Fatalf("offset=-20 pixel (20,20) = %v, want transparent", got)
		}
		if got := img2.RGBAAt(40, 20); got.A != 255 {
			t.Fatalf("offset=-20 pixel (40,20) = %v, want opaque", got)
		}
	})

	t.Run("dash_closed_loop_width_curve_and_pathological_guard", func(t *testing.T) {
		closed := &sprite.Line{
			Points: []math2d.Vec2{
				{X: 10, Y: 10}, {X: 90, Y: 10}, {X: 90, Y: 90}, {X: 10, Y: 90},
			},
			Width:      8,
			WidthCurve: []sprite.CurveStop{{T: 0, Value: 0.5}, {T: 0.5, Value: 1.5}, {T: 1, Value: 0.5}},
			Color:      core.RGB(0x22cc88),
			Closed:     true,
			Dash:       []float32{25, 15},
			BeginCap:   sprite.LineCapRound,
			EndCap:     sprite.LineCapRound,
		}
		d := core.NewDrawing(nil)
		closed.Draw(d)
		if got := countDrawVerticesOps(d); got != 1 {
			t.Fatalf("closed dashed Line DrawVertices ops = %d, want 1", got)
		}

		// Pathological tiny dashes must terminate safely without OOM or hang.
		huge := &sprite.Line{
			Points: []math2d.Vec2{{X: 0, Y: 0}, {X: 100000, Y: 0}},
			Width:  4,
			Dash:   []float32{0.0001, 0.0001},
		}
		if verts := huge.Vertices(); len(verts) == 0 {
			t.Fatal("pathological tiny dash fallback emitted 0 vertices")
		}
	})

	t.Run("texture_offset_scrolling", func(t *testing.T) {
		tex := makeStripeTexture(16, 8) // left half red, right half blue
		// Width=8, tex=16x8 => tileLen = 16pt (0..8 red, 8..16 blue).
		l := &sprite.Line{
			Points:      []math2d.Vec2{{X: 10, Y: 20}, {X: 74, Y: 20}},
			Width:       8,
			Texture:     tex,
			TextureMode: sprite.LineTextureTile,
		}
		d0 := core.NewDrawing(nil)
		l.Draw(d0)
		img0 := gametest.RenderOps(90, 40, d0)
		p0 := img0.RGBAAt(14, 20) // dist=4 => red

		l.TextureOffset = 8 // shift by half tile => blue
		d1 := core.NewDrawing(nil)
		l.Draw(d1)
		img1 := gametest.RenderOps(90, 40, d1)
		p1 := img1.RGBAAt(14, 20)

		l.TextureOffset = -8 // negative shift by half tile => blue
		d2 := core.NewDrawing(nil)
		l.Draw(d2)
		img2 := gametest.RenderOps(90, 40, d2)
		p2 := img2.RGBAAt(14, 20)

		if p0.R < 200 || p1.B < 200 || p2.B < 200 {
			t.Fatalf("TextureOffset scroll mismatch: off=0 %v, off=+8 %v, off=-8 %v", p0, p1, p2)
		}
		for i, v := range l.Vertices() {
			if !(v.TexCoord.X >= -1e-3) || !(v.TexCoord.X <= 16+1e-3) {
				t.Fatalf("scrolled tile vert %d TexCoord.X = %v outside [0, 16]", i, v.TexCoord.X)
			}
		}

		// Stretched mode with TextureOffset also wraps cleanly without out-of-range UVs.
		l.TextureMode = sprite.LineTextureStretch
		l.TextureOffset = 32
		for i, v := range l.Vertices() {
			if !(v.TexCoord.X >= -1e-3) || !(v.TexCoord.X <= 16+1e-3) {
				t.Fatalf("scrolled stretch vert %d TexCoord.X = %v outside [0, 16]", i, v.TexCoord.X)
			}
		}
	})

	t.Run("antialiased_diagonal_edge_feather", func(t *testing.T) {
		sharp := &sprite.Line{
			Points: []math2d.Vec2{{X: 10, Y: 10}, {X: 90, Y: 50}},
			Width:  6,
			Color:  core.RGB(0xffffff),
		}
		aa := &sprite.Line{
			Points:      []math2d.Vec2{{X: 10, Y: 10}, {X: 90, Y: 50}},
			Width:       6,
			Color:       core.RGB(0xffffff),
			Antialiased: true,
		}
		// Bounds and Contains must not be inflated by the alpha-0 AA fringe.
		if aa.Bounds() != sharp.Bounds() {
			t.Fatalf("Antialiased Bounds = %+v, want core Bounds %+v", aa.Bounds(), sharp.Bounds())
		}
		// Point just outside the 6pt diagonal stroke (perpendicular distance ~3.6pt) is inside AA fringe
		// but must NOT match Contains().
		// Normal to (80, 40) is (40, -80)/sqrt(8000) = (0.4472, -0.8944). Midpoint=(50,30).
		fringePt := math2d.Vec2{X: 50 + 0.4472*3.5, Y: 30 - 0.8944*3.5}
		if aa.Contains(fringePt) {
			t.Fatalf("Antialiased Line.Contains(%+v) = true in alpha-0 fringe, want false", fringePt)
		}

		d := core.NewDrawing(nil)
		aa.Draw(d)
		if got := countDrawVerticesOps(d); got != 1 {
			t.Fatalf("Antialiased Line DrawVertices ops = %d, want 1", got)
		}
		img := gametest.RenderOps(100, 64, d)
		opaqueCount := 0
		semiCount := 0
		for y := range 64 {
			for x := range 100 {
				a := img.RGBAAt(x, y).A
				if a == 255 {
					opaqueCount++
				} else if a > 0 && a < 255 {
					semiCount++
				}
			}
		}
		if opaqueCount == 0 {
			t.Fatal("Antialiased diagonal line produced 0 opaque interior pixels")
		}
		if semiCount < 20 {
			t.Fatalf("Antialiased diagonal line produced only %d semi-transparent edge pixels, want >= 20", semiCount)
		}
	})
}

func TestMesh2DNegativeScaleOriginRotation(t *testing.T) {
	m := sprite.NewMesh2D(
		[]math2d.Vec2{{X: 0, Y: 0}, {X: 40, Y: 0}, {X: 40, Y: 20}, {X: 0, Y: 20}},
		nil,
		[]uint16{0, 1, 2, 0, 2, 3},
	)
	m.Colors = []core.Color{core.RGB(0xee5522), core.RGB(0xee5522), core.RGB(0xee5522), core.RGB(0xee5522)}
	m.X, m.Y = 50, 50
	m.OriginX, m.OriginY = 20, 10
	m.ScaleX, m.ScaleY = -1.5, -2.0
	m.Rotation = math.Pi / 2 // 90 deg CW: local (40x20) scaled to (60x40) rotated becomes (40x60) centered at (50,50)

	b := m.Bounds()
	if !(math.Abs(float64(b.X)-30) <= 1e-2) || !(math.Abs(float64(b.Y)-20) <= 1e-2) ||
		!(math.Abs(float64(b.W)-40) <= 1e-2) || !(math.Abs(float64(b.H)-60) <= 1e-2) {
		t.Fatalf("mirrored+rotated Mesh2D Bounds = %+v, want {30 20 40 60}", b)
	}
	if !m.Contains(math2d.Vec2{X: 50, Y: 50}) || !m.Contains(math2d.Vec2{X: 50, Y: 75}) {
		t.Fatal("mirrored+rotated Mesh2D.Contains missed interior")
	}
	if m.Contains(math2d.Vec2{X: 15, Y: 50}) || m.Contains(math2d.Vec2{X: 85, Y: 50}) {
		t.Fatal("mirrored+rotated Mesh2D.Contains hit exterior")
	}
	d := core.NewDrawing(nil)
	m.Draw(d)
	if got := countDrawVerticesOps(d); got != 1 {
		t.Fatalf("DrawVertices ops = %d, want 1", got)
	}
	img := gametest.RenderOps(100, 100, d)
	if got := img.RGBAAt(50, 75); got.A != 255 {
		t.Fatalf("mirrored+rotated Mesh2D pixel at (50,75) = %v, want opaque", got)
	}
	if got := img.RGBAAt(15, 50); got.A != 0 {
		t.Fatalf("mirrored+rotated Mesh2D exterior pixel = %v, want transparent", got)
	}
}

func TestMeshPlaneLargeDimensionOverflowGuards(t *testing.T) {
	// 300*300*2 = 180,000 > maxMeshTriangles (65,536) and 301*301 = 90,601 > 65,535.
	for _, tc := range []struct {
		name       string
		cols, rows int
	}{
		{name: "300x300", cols: 300, rows: 300},
		{name: "overflow_boundary", cols: 65534, rows: 65534},
		{name: "huge_int", cols: 1 << 20, rows: 1 << 20},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := sprite.NewMeshPlane(100, 100, tc.cols, tc.rows)
			if len(p.Vertices) != 0 || len(p.Indices) != 0 {
				t.Fatalf("oversized MeshPlane allocated %d verts, %d indices, want 0", len(p.Vertices), len(p.Indices))
			}
			p.ResetVertices()
			if len(p.Vertices) != 0 {
				t.Fatalf("ResetVertices on oversized MeshPlane allocated %d verts, want 0", len(p.Vertices))
			}
			if p.VertexAt(tc.cols, tc.rows) != nil {
				t.Fatal("VertexAt on oversized MeshPlane returned non-nil")
			}
			d := core.NewDrawing(nil)
			p.Draw(d)
			if len(d.Ops) != 0 {
				t.Fatalf("oversized MeshPlane drew %d ops, want 0", len(d.Ops))
			}
		})
	}
}

func TestMeshRopeSharpBendMiterClampAndWidthsEdgeCases(t *testing.T) {
	// 179-degree sharp hairpin bend must clamp miter at 2x half-width without spiking.
	rad := 179.0 * math.Pi / 180.0
	bendPts := []math2d.Vec2{
		{X: 20, Y: 50},
		{X: 80, Y: 50},
		{X: float32(80 + 60*math.Cos(rad)), Y: float32(50 + 60*math.Sin(rad))},
	}
	rope := sprite.NewMeshRope(bendPts, 10)
	b := rope.Bounds()
	// Half-width is 5; max miter ratio is 2.0 => max offset from (80,50) is <= 10.
	if !(b.X+b.W <= 95) || !(b.Y >= 35) {
		t.Fatalf("179-deg bend MeshRope bounds spiked: %+v", b)
	}
	d := core.NewDrawing(nil)
	rope.Draw(d)
	if got := countDrawVerticesOps(d); got != 1 {
		t.Fatalf("179-deg bend MeshRope DrawVertices ops = %d, want 1", got)
	}
	for i, v := range d.Vertices {
		if math.IsNaN(float64(v.Position.X)) || math.IsInf(float64(v.Position.X), 0) ||
			math.IsNaN(float64(v.Position.Y)) || math.IsInf(float64(v.Position.Y), 0) {
			t.Fatalf("179-deg bend MeshRope non-finite vertex %d: %+v", i, v)
		}
	}

	// Short Widths slice falls back to base Width for remaining points; negative width clamps to 0.
	shortW := sprite.NewMeshRope([]math2d.Vec2{{X: 0, Y: 20}, {X: 40, Y: 20}, {X: 80, Y: 20}}, 12)
	shortW.Widths = []float32{-4} // first point clamped to 0, points 1 & 2 fall back to base Width 12
	dShort := core.NewDrawing(nil)
	shortW.Draw(dShort)
	if got := countDrawVerticesOps(dShort); got != 1 {
		t.Fatalf("short/negative Widths MeshRope DrawVertices ops = %d, want 1", got)
	}
	if !shortW.Contains(math2d.Vec2{X: 60, Y: 20}) {
		t.Fatal("short/negative Widths MeshRope missed valid tail segment")
	}

	// NaN width draws nothing.
	nanW := sprite.NewMeshRope([]math2d.Vec2{{X: 0, Y: 20}, {X: 40, Y: 20}}, 12)
	nanW.Widths = []float32{float32(math.NaN()), 12}
	dNaN := core.NewDrawing(nil)
	nanW.Draw(dNaN)
	if len(dNaN.Ops) != 0 {
		t.Fatalf("NaN Widths MeshRope drew %d ops, want 0", len(dNaN.Ops))
	}

	// Nil receiver safety.
	var nilRope *sprite.MeshRope
	nilRope.Draw(dNaN)
	if nilRope.Bounds() != (math2d.Rect{}) || nilRope.Contains(math2d.Vec2{X: 1, Y: 1}) {
		t.Fatal("nil MeshRope Bounds/Contains did not return zero/false")
	}
}

func TestPolygonMultiHoleEdgeCases(t *testing.T) {
	t.Run("two_holes_sharing_rightmost_x", func(t *testing.T) {
		outer := []math2d.Vec2{{X: 0, Y: 0}, {X: 120, Y: 0}, {X: 120, Y: 120}, {X: 0, Y: 120}}
		topHole := []math2d.Vec2{{X: 20, Y: 15}, {X: 70, Y: 15}, {X: 70, Y: 45}, {X: 20, Y: 45}}
		botHole := []math2d.Vec2{{X: 20, Y: 75}, {X: 70, Y: 75}, {X: 70, Y: 105}, {X: 20, Y: 105}}
		p := &sprite.Polygon{Points: outer, Holes: [][]math2d.Vec2{topHole, botHole}, Color: core.RGB(0x44aa77)}
		d := core.NewDrawing(nil)
		p.Draw(d)
		img := gametest.RenderOps(120, 120, d)
		if got := img.RGBAAt(45, 30); got.A != 0 {
			t.Fatalf("top hole center = %v, want transparent", got)
		}
		if got := img.RGBAAt(45, 90); got.A != 0 {
			t.Fatalf("bottom hole center = %v, want transparent", got)
		}
		if got := img.RGBAAt(45, 60); got.A != 255 {
			t.Fatalf("middle bridge bar = %v, want opaque", got)
		}
	})

	t.Run("hole_b_between_hole_a_and_outer_edge", func(t *testing.T) {
		outer := []math2d.Vec2{{X: 0, Y: 0}, {X: 160, Y: 0}, {X: 160, Y: 100}, {X: 0, Y: 100}}
		// Hole A on left, Hole B strictly between Hole A and right outer edge (same Y band).
		holeA := []math2d.Vec2{{X: 15, Y: 30}, {X: 45, Y: 30}, {X: 45, Y: 70}, {X: 15, Y: 70}}
		holeB := []math2d.Vec2{{X: 80, Y: 20}, {X: 130, Y: 20}, {X: 130, Y: 80}, {X: 80, Y: 80}}
		p := &sprite.Polygon{Points: outer, Holes: [][]math2d.Vec2{holeA, holeB}, Color: core.RGB(0x3377cc)}
		d := core.NewDrawing(nil)
		p.Draw(d)
		img := gametest.RenderOps(160, 100, d)
		if got := img.RGBAAt(30, 50); got.A != 0 {
			t.Fatalf("hole A center = %v, want transparent", got)
		}
		if got := img.RGBAAt(105, 50); got.A != 0 {
			t.Fatalf("hole B center = %v, want transparent", got)
		}
		if got := img.RGBAAt(62, 50); got.A != 255 {
			t.Fatalf("bar between hole A and B = %v, want opaque", got)
		}
		if got := img.RGBAAt(145, 50); got.A != 255 {
			t.Fatalf("bar right of hole B = %v, want opaque", got)
		}
	})

	t.Run("multiple_reflex_vertices_inside_mip_triangle", func(t *testing.T) {
		// Sloped right outer edge with two reflex teeth poking into triangle (M, I, P).
		outer := []math2d.Vec2{
			{X: 0, Y: 0},
			{X: 150, Y: 0},
			{X: 110, Y: 20}, // reflex tooth 1
			{X: 140, Y: 30},
			{X: 95, Y: 40},  // reflex tooth 2 (closer/smaller angle to M=(50,55))
			{X: 160, Y: 60}, // sloped right edge intersected by y=55
			{X: 160, Y: 110},
			{X: 0, Y: 110},
		}
		hole := []math2d.Vec2{{X: 20, Y: 55}, {X: 50, Y: 55}, {X: 50, Y: 85}, {X: 20, Y: 85}}
		p := &sprite.Polygon{Points: outer, Holes: [][]math2d.Vec2{hole}, Color: core.RGB(0xcc6633)}
		d := core.NewDrawing(nil)
		p.Draw(d)
		img := gametest.RenderOps(170, 120, d)
		if got := img.RGBAAt(35, 70); got.A != 0 {
			t.Fatalf("hole center with reflex teeth = %v, want transparent", got)
		}
		if got := img.RGBAAt(75, 70); got.A != 255 {
			t.Fatalf("solid interior with reflex teeth = %v, want opaque", got)
		}
		if got := img.RGBAAt(135, 20); got.A != 0 {
			t.Fatalf("exterior notch between reflex teeth = %v, want transparent", got)
		}
	})

	t.Run("invert_with_holes_ignores_holes", func(t *testing.T) {
		p := &sprite.Polygon{
			Points:       []math2d.Vec2{{X: 20, Y: 20}, {X: 60, Y: 20}, {X: 60, Y: 60}, {X: 20, Y: 60}},
			Holes:        [][]math2d.Vec2{{{X: 30, Y: 30}, {X: 50, Y: 30}, {X: 50, Y: 50}, {X: 30, Y: 50}}},
			Color:        core.RGB(0x2266aa),
			Invert:       true,
			InvertBorder: 12,
		}
		d := core.NewDrawing(nil)
		p.Draw(d)
		img := gametest.RenderOps(80, 80, d)
		if got := img.RGBAAt(40, 40); got.A != 0 {
			t.Fatalf("inverted polygon interior = %v, want transparent", got)
		}
		if got := img.RGBAAt(12, 12); got.A != 255 {
			t.Fatalf("inverted polygon border = %v, want opaque", got)
		}
		if p.Contains(math2d.Vec2{X: 40, Y: 40}) || !p.Contains(math2d.Vec2{X: 12, Y: 12}) {
			t.Fatal("inverted Polygon.Contains mismatch")
		}
	})

	t.Run("trailing_nan_vertex_rejected_on_earlier_edge", func(t *testing.T) {
		p := &sprite.Polygon{
			Points: []math2d.Vec2{
				{X: 0, Y: 0}, {X: 40, Y: 0}, {X: 40, Y: 40}, {X: float32(math.NaN()), Y: 40},
			},
		}
		// Point (20, 0) lies directly on the first valid edge, yet the polygon contains a trailing NaN.
		if p.Contains(math2d.Vec2{X: 20, Y: 0}) {
			t.Fatal("Polygon.Contains returned true on ring with trailing NaN")
		}
	})
}

func TestLineDashAndBlackAntialiasedRegressions(t *testing.T) {
	t.Run("odd_length_dash_doubles_pattern", func(t *testing.T) {
		l := &sprite.Line{
			Points: []math2d.Vec2{{X: 10, Y: 20}, {X: 70, Y: 20}},
			Width:  8,
			Color:  core.RGB(0x22aaee),
			Dash:   []float32{15}, // doubled to [15, 15]
		}
		d := core.NewDrawing(nil)
		l.Draw(d)
		img := gametest.RenderOps(90, 40, d)
		// [10..25] dash, [25..40] gap, [40..55] dash, [55..70] gap
		if got := img.RGBAAt(17, 20); got.A != 255 {
			t.Fatalf("odd dash first segment = %v, want opaque", got)
		}
		if got := img.RGBAAt(32, 20); got.A != 0 {
			t.Fatalf("odd dash first gap = %v, want transparent", got)
		}
		if got := img.RGBAAt(47, 20); got.A != 255 {
			t.Fatalf("odd dash second segment = %v, want opaque", got)
		}
	})

	t.Run("huge_dash_offset_safe_and_renders", func(t *testing.T) {
		l := &sprite.Line{
			Points:     []math2d.Vec2{{X: 10, Y: 20}, {X: 110, Y: 20}},
			Width:      8,
			Color:      core.RGB(0xffaa22),
			Dash:       []float32{20, 20},
			DashOffset: 1e12,
		}
		if verts := l.Vertices(); len(verts) == 0 {
			t.Fatal("huge DashOffset emitted 0 vertices")
		}
	})

	t.Run("width_curve_and_gradient_global_arc_length_across_dashes", func(t *testing.T) {
		l := &sprite.Line{
			Points: []math2d.Vec2{{X: 0, Y: 30}, {X: 100, Y: 30}},
			Width:  10,
			WidthCurve: []sprite.CurveStop{
				{T: 0, Value: 0.4}, // half-width 2 at x=0
				{T: 1, Value: 2.0}, // half-width 10 at x=100
			},
			Gradient: []sprite.ColorStop{
				{T: 0, Color: core.RGB(0xff0000)},
				{T: 1, Color: core.RGB(0x0000ff)},
			},
			Dash: []float32{20, 60}, // first dash [0..20], gap [20..80], second dash [80..100]
		}
		d := core.NewDrawing(nil)
		l.Draw(d)
		img := gametest.RenderOps(110, 60, d)
		// First dash at x=10 should be predominantly red and narrow (y=22 outside, y=30 inside).
		p1 := img.RGBAAt(10, 30)
		if p1.R < 200 || p1.B > 60 {
			t.Fatalf("first dash color at x=10 = %v, want predominantly red", p1)
		}
		if img.RGBAAt(10, 22).A != 0 {
			t.Fatal("first dash at x=10,y=22 should be outside narrow stroke")
		}
		// Gap at x=50 must be empty.
		if img.RGBAAt(50, 30).A != 0 {
			t.Fatal("gap at x=50 should be transparent")
		}
		// Second dash at x=90 should be predominantly blue and wide (y=22 inside).
		p2 := img.RGBAAt(90, 30)
		if p2.B < 200 || p2.R > 60 {
			t.Fatalf("second dash color at x=90 = %v, want predominantly blue", p2)
		}
		if img.RGBAAt(90, 22).A != 255 {
			t.Fatal("second dash at x=90,y=22 should be inside wider stroke")
		}
	})

	t.Run("gapless_dash_20_0_has_no_interior_seams", func(t *testing.T) {
		solid := &sprite.Line{
			Points:      []math2d.Vec2{{X: 10, Y: 20}, {X: 110, Y: 20}},
			Width:       8,
			Color:       core.RGB(0xffffff),
			BeginCap:    sprite.LineCapRound,
			EndCap:      sprite.LineCapRound,
			Antialiased: true,
		}
		gapless := &sprite.Line{
			Points:      []math2d.Vec2{{X: 10, Y: 20}, {X: 110, Y: 20}},
			Width:       8,
			Color:       core.RGB(0xffffff),
			BeginCap:    sprite.LineCapRound,
			EndCap:      sprite.LineCapRound,
			Dash:        []float32{20, 0},
			Antialiased: true,
		}
		if len(gapless.Vertices()) != len(solid.Vertices()) {
			t.Fatalf("Dash:[20,0] vertex count = %d, want solid vertex count %d (no fragmentation)", len(gapless.Vertices()), len(solid.Vertices()))
		}
	})

	t.Run("zero_dash_dots_with_round_caps", func(t *testing.T) {
		dots := &sprite.Line{
			Points:   []math2d.Vec2{{X: 10, Y: 20}, {X: 50, Y: 20}},
			Width:    8,
			Color:    core.RGB(0xffffff),
			BeginCap: sprite.LineCapRound,
			EndCap:   sprite.LineCapRound,
			Dash:     []float32{0, 20},
		}
		d := core.NewDrawing(nil)
		dots.Draw(d)
		img := gametest.RenderOps(60, 40, d)
		// Dots at x=10, x=30, x=50; gaps at x=20, x=40.
		if img.RGBAAt(10, 20).A != 255 || img.RGBAAt(30, 20).A != 255 || img.RGBAAt(50, 20).A != 255 {
			t.Fatalf("Dash:[0,20] round cap dots missing: (10)=%v (30)=%v (50)=%v", img.RGBAAt(10, 20), img.RGBAAt(30, 20), img.RGBAAt(50, 20))
		}
		if img.RGBAAt(20, 20).A != 0 || img.RGBAAt(40, 20).A != 0 {
			t.Fatalf("Dash:[0,20] gaps not transparent: (20)=%v (40)=%v", img.RGBAAt(20, 20), img.RGBAAt(40, 20))
		}
	})

	t.Run("black_antialiased_no_bright_gray_halo", func(t *testing.T) {
		blackAA := &sprite.Line{
			Points:      []math2d.Vec2{{X: 10, Y: 10}, {X: 90, Y: 50}},
			Width:       6,
			Color:       core.RGB(0x000000),
			Antialiased: true,
		}
		// Outer AA vertices must be core.Transparent (0x00000100), never transparent white (0xffffff00).
		foundTransparent := false
		for i, v := range blackAA.Vertices() {
			if v.Color == core.RGBA(0xffffff, 0) {
				t.Fatalf("black Antialiased vertex %d has transparent white %#08x (causes gray halo)", i, uint32(v.Color))
			}
			if v.Color == core.Transparent {
				foundTransparent = true
			}
		}
		if !foundTransparent {
			t.Fatal("black Antialiased line missing core.Transparent outer feather vertices")
		}
		// Render over transparent background and verify every semi-transparent fringe pixel stays black (RGB == 0).
		d := core.NewDrawing(nil)
		blackAA.Draw(d)
		img := gametest.RenderOps(100, 64, d)
		semiCount := 0
		for y := range 64 {
			for x := range 100 {
				px := img.RGBAAt(x, y)
				if px.A > 0 && px.A < 255 {
					semiCount++
					if px.R > 2 || px.G > 2 || px.B > 2 {
						t.Fatalf("black Antialiased fringe pixel (%d,%d) = %v has bright halo", x, y, px)
					}
				}
			}
		}
		if semiCount < 20 {
			t.Fatalf("black Antialiased semi-transparent edge pixels = %d, want >= 20", semiCount)
		}
	})
}

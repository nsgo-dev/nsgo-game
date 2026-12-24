package sprite_test

import (
	"image"
	"image/color"
	"math"
	"os"
	"path/filepath"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/gametest"
	"github.com/nsgo-dev/nsgo-game/pkg/math2d"
	"github.com/nsgo-dev/nsgo-game/pkg/sprite"
	"github.com/nsgo-dev/nsgo/core"
)

func makeCheckerTexture(w, h int, a, b color.RGBA) core.ImageSource {
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		for x := range w {
			if ((x/4)+(y/4))%2 == 0 {
				img.SetRGBA(x, y, a)
			} else {
				img.SetRGBA(x, y, b)
			}
		}
	}
	return core.ImageSource{
		Pixels: img,
		Size:   core.Size{Width: core.Points(w), Height: core.Points(h)},
	}
}

func makeRopeTexture() core.ImageSource {
	const w, h = 32, 16
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		for x := range w {
			// Diagonal rope twist strands with subtle top/bottom shading.
			edgeShade := 1.0 - 0.38*math.Abs(float64(y)-float64(h-1)/2)/(float64(h)/2)
			strand := (x + y*2) % 16
			bright := 0.82
			if strand < 5 {
				bright = 1.12
			} else if strand >= 13 {
				bright = 0.62
			}
			// Add dark border pixels on top and bottom rows for crisp silhouette.
			if y == 0 || y == h-1 {
				bright *= 0.45
			}
			r := uint8(min(255, max(0, int(196*edgeShade*bright))))
			g := uint8(min(255, max(0, int(154*edgeShade*bright))))
			b := uint8(min(255, max(0, int(92*edgeShade*bright))))
			img.SetRGBA(x, y, color.RGBA{R: r, G: g, B: b, A: 255})
		}
	}
	return core.ImageSource{
		Pixels: img,
		Size:   core.Size{Width: w, Height: h},
	}
}

func makeTerrainTexture() core.ImageSource {
	const w, h = 32, 32
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		for x := range w {
			// Stylized stone brick / dirt texture that tiles cleanly at 32x32.
			row := y / 16
			bx := (x + row*16) % 32
			by := y % 16
			mortar := by == 0 || bx == 0
			// Deterministic subtle speckle.
			hash := uint32(x*73856093^y*19349663) & 15
			if mortar {
				img.SetRGBA(x, y, color.RGBA{R: 58, G: 52, B: 48, A: 255})
				continue
			}
			r := uint8(102 + int(hash) - 6)
			g := uint8(94 + int(hash) - 6)
			b := uint8(84 + int(hash) - 6)
			if by == 1 || bx == 1 {
				r = uint8(min(255, int(r)+24))
				g = uint8(min(255, int(g)+22))
				b = uint8(min(255, int(b)+18))
			} else if by == 15 || bx == 31 {
				r = uint8(max(0, int(r)-20))
				g = uint8(max(0, int(g)-18))
				b = uint8(max(0, int(b)-16))
			}
			img.SetRGBA(x, y, color.RGBA{R: r, G: g, B: b, A: 255})
		}
	}
	return core.ImageSource{
		Pixels: img,
		Size:   core.Size{Width: w, Height: h},
	}
}

func TestLineJointAndCapGeometry(t *testing.T) {
	bend := []math2d.Vec2{{X: 10, Y: 50}, {X: 50, Y: 50}, {X: 50, Y: 90}}

	bevel := &sprite.Line{Points: bend, Width: 10, Joint: sprite.LineJointBevel}
	sharp := &sprite.Line{Points: bend, Width: 10, Joint: sprite.LineJointSharp}
	round := &sprite.Line{Points: bend, Width: 10, Joint: sprite.LineJointRound, RoundPrecision: 8}

	// 2 segments (4 tris) + bevel (1 tri) = 5 tris = 15 verts
	if got := len(bevel.Vertices()); got != 15 {
		t.Fatalf("bevel vertices = %d, want 15", got)
	}
	// 2 segments (4 tris) + sharp miter (2 tris) = 6 tris = 18 verts
	if got := len(sharp.Vertices()); got != 18 {
		t.Fatalf("sharp vertices = %d, want 18", got)
	}
	// 2 segments (4 tris) + round 90deg arc (8 tris) = 12 tris = 36 verts
	if got := len(round.Vertices()); got != 36 {
		t.Fatalf("round vertices = %d, want 36", got)
	}

	// Verify sharp miter vertex sits at (55, 45) for a 90-degree CW bend of width 10.
	foundMiter := false
	for _, v := range sharp.Vertices() {
		if math.Abs(float64(v.Position.X)-55) < 1e-3 && math.Abs(float64(v.Position.Y)-45) < 1e-3 {
			foundMiter = true
			break
		}
	}
	if !foundMiter {
		t.Fatal("expected miter corner at (55, 45) for 90-degree sharp joint")
	}

	// Hairpin bend should exceed MiterLimit=2 and fall back to bevel (15 verts).
	hairpin := &sprite.Line{
		Points:     []math2d.Vec2{{X: 0, Y: 0}, {X: 100, Y: 0}, {X: 0, Y: 10}},
		Width:      10,
		Joint:      sprite.LineJointSharp,
		MiterLimit: 2,
	}
	if got := len(hairpin.Vertices()); got != 15 {
		t.Fatalf("hairpin miter fallback vertices = %d, want 15 (bevel fallback)", got)
	}

	// Caps on a single horizontal segment.
	seg := []math2d.Vec2{{X: 20, Y: 20}, {X: 80, Y: 20}}
	boxCap := &sprite.Line{Points: seg, Width: 10, BeginCap: sprite.LineCapBox, EndCap: sprite.LineCapBox}
	// Segment (2 tris) + 2 box caps (4 tris) = 6 tris = 18 verts.
	if got := len(boxCap.Vertices()); got != 18 {
		t.Fatalf("box cap vertices = %d, want 18", got)
	}
	bb := boxCap.Bounds()
	if !(math.Abs(float64(bb.Origin.X)-15) <= 1e-3) || !(math.Abs(float64(bb.Size.Width)-70) <= 1e-3) {
		t.Fatalf("box cap bounds = %+v, want X=15 Width=70", bb)
	}

	roundCap := &sprite.Line{Points: seg, Width: 10, BeginCap: sprite.LineCapRound, EndCap: sprite.LineCapRound, RoundPrecision: 6}
	// Segment (2 tris) + 2 round caps (2*6 tris) = 14 tris = 42 verts.
	if got := len(roundCap.Vertices()); got != 42 {
		t.Fatalf("round cap vertices = %d, want 42", got)
	}

	// Closed square omits caps and adds 4 corner joints.
	closedSq := &sprite.Line{
		Points:   []math2d.Vec2{{X: 0, Y: 0}, {X: 40, Y: 0}, {X: 40, Y: 40}, {X: 0, Y: 40}},
		Width:    8,
		Joint:    sprite.LineJointBevel,
		BeginCap: sprite.LineCapRound,
		EndCap:   sprite.LineCapRound,
		Closed:   true,
	}
	// 4 segments (8 tris) + 4 bevel joints (4 tris) = 12 tris = 36 verts.
	if got := len(closedSq.Vertices()); got != 36 {
		t.Fatalf("closed bevel square vertices = %d, want 36", got)
	}
}

func TestLineUVAndCurveGradientGeneration(t *testing.T) {
	tex := makeCheckerTexture(16, 8, color.RGBA{255, 0, 0, 255}, color.RGBA{0, 0, 255, 255})

	// Stretch maps [0, 16] once across a 100pt line.
	stretch := &sprite.Line{
		Points:      []math2d.Vec2{{X: 0, Y: 20}, {X: 100, Y: 20}},
		Width:       8,
		Texture:     tex,
		TextureMode: sprite.LineTextureStretch,
	}
	sv := stretch.Vertices()
	if len(sv) != 6 {
		t.Fatalf("stretch 2-pt vertices = %d, want 6", len(sv))
	}
	var minU, maxU float64 = 1e9, -1e9
	for _, v := range sv {
		minU = min(minU, float64(v.TexCoord.X))
		maxU = max(maxU, float64(v.TexCoord.X))
	}
	if !(math.Abs(minU-0) <= 1e-3) || !(math.Abs(maxU-16) <= 1e-3) {
		t.Fatalf("stretch U range = [%v, %v], want [0, 16]", minU, maxU)
	}

	// Tile splits a 64pt line with width=8 and 16x8 texture (tileLen = 8 * 16/8 = 16pt) into 4 tiles,
	// keeping every triangle's TexCoord.X inside [0, 16].
	tile := &sprite.Line{
		Points:      []math2d.Vec2{{X: 0, Y: 20}, {X: 64, Y: 20}},
		Width:       8,
		Texture:     tex,
		TextureMode: sprite.LineTextureTile,
	}
	tv := tile.Vertices()
	if len(tv) != 4*6 {
		t.Fatalf("tile vertices = %d, want 24 (4 tiles)", len(tv))
	}
	for i, v := range tv {
		if !(v.TexCoord.X >= -1e-3) || !(v.TexCoord.X <= 16+1e-3) {
			t.Fatalf("tile vert %d TexCoord.X = %v outside [0, 16]", i, v.TexCoord.X)
		}
	}

	// WidthCurve and Gradient on a 2-point line subdivide at interior stops.
	beam := &sprite.Line{
		Points: []math2d.Vec2{{X: 0, Y: 50}, {X: 100, Y: 50}},
		Width:  20,
		WidthCurve: []sprite.CurveStop{
			{T: 1, Value: 0.2},
			{T: 0, Value: 0.2},
			{T: 0.5, Value: 2.0}, // unsorted input must still work
		},
		Gradient: []sprite.ColorStop{
			{T: 0, Color: core.RGB(0xff0000)},
			{T: 0.5, Color: core.RGB(0x00ff00)},
			{T: 1, Color: core.RGB(0x0000ff)},
		},
	}
	bv := beam.Vertices()
	if len(bv) != 12 {
		t.Fatalf("beam vertices = %d, want 12 (split at t=0.5)", len(bv))
	}
	foundGreenPeak := false
	for _, v := range bv {
		if math.Abs(float64(v.Position.X)-50) < 1e-3 && math.Abs(float64(v.Position.Y)-30) < 1e-3 && v.Color == core.RGB(0x00ff00) {
			foundGreenPeak = true
		}
	}
	if !foundGreenPeak {
		t.Fatal("expected midpoint bulge at (50, 30) with green gradient color")
	}
}

func TestPolygonUVDerivationTilingAndInvert(t *testing.T) {
	tex := makeCheckerTexture(16, 16, color.RGBA{200, 180, 140, 255}, color.RGBA{90, 80, 70, 255})

	// Explicit UV path stays inside [0, 16] without splitting.
	explicit := &sprite.Polygon{
		Points:  []math2d.Vec2{{X: 0, Y: 0}, {X: 32, Y: 0}, {X: 32, Y: 32}, {X: 0, Y: 32}},
		Texture: tex,
		UV:      []math2d.Vec2{{X: 0, Y: 0}, {X: 16, Y: 0}, {X: 16, Y: 16}, {X: 0, Y: 16}},
	}
	if got := len(explicit.Vertices()); got != 6 {
		t.Fatalf("explicit UV quad vertices = %d, want 6", got)
	}

	// Derived UV over 48x32 quad with 16x16 texture splits into 3x2 = 6 tiles, all UVs in [0, 16].
	tiled := &sprite.Polygon{
		Points:        []math2d.Vec2{{X: 0, Y: 0}, {X: 48, Y: 0}, {X: 48, Y: 32}, {X: 0, Y: 32}},
		Texture:       tex,
		TextureOffset: math2d.Vec2{X: 4, Y: 2},
		TextureScale:  1,
	}
	tv := tiled.Vertices()
	if len(tv) <= 6 {
		t.Fatalf("expected tiled terrain quad to split across texture tiles, got %d verts", len(tv))
	}
	for i, v := range tv {
		if !(v.TexCoord.X >= -1e-2) || !(v.TexCoord.X <= 16+1e-2) || !(v.TexCoord.Y >= -1e-2) || !(v.TexCoord.Y <= 16+1e-2) {
			t.Fatalf("tiled polygon vert %d TexCoord = %v outside [0, 16]", i, v.TexCoord)
		}
	}

	// Inverted polygon fills outside the hole and leaves the hole transparent.
	inv := &sprite.Polygon{
		Points:       []math2d.Vec2{{X: 20, Y: 20}, {X: 44, Y: 20}, {X: 44, Y: 44}, {X: 20, Y: 44}},
		Color:        core.RGB(0x2266aa),
		Invert:       true,
		InvertBorder: 12,
	}
	d := core.NewDrawing(nil)
	inv.Draw(d)
	img := gametest.RenderOps(64, 64, d)
	if got := img.RGBAAt(32, 32); got.A != 0 {
		t.Fatalf("inverted polygon hole center pixel = %v, want transparent", got)
	}
	if got := img.RGBAAt(12, 12); got != (color.RGBA{R: 0x22, G: 0x66, B: 0xaa, A: 255}) {
		t.Fatalf("inverted polygon border pixel = %v, want #2266aa", got)
	}
}

func TestLineAndPolygonNoAllocsWhenUnchanged(t *testing.T) {
	tex := makeRopeTexture()
	line := &sprite.Line{
		Points:      []math2d.Vec2{{X: 10, Y: 20}, {X: 80, Y: 30}, {X: 140, Y: 10}, {X: 200, Y: 40}},
		Width:       12,
		WidthCurve:  []sprite.CurveStop{{T: 0, Value: 0.5}, {T: 0.5, Value: 1.2}, {T: 1, Value: 0.5}},
		Gradient:    []sprite.ColorStop{{T: 0, Color: core.RGB(0xffffff)}, {T: 1, Color: core.RGB(0xffaa66)}},
		Texture:     tex,
		TextureMode: sprite.LineTextureTile,
		Joint:       sprite.LineJointRound,
		BeginCap:    sprite.LineCapRound,
		EndCap:      sprite.LineCapRound,
	}
	poly := &sprite.Polygon{
		Points: []math2d.Vec2{
			{X: 10, Y: 10}, {X: 90, Y: 10}, {X: 90, Y: 30},
			{X: 40, Y: 30}, {X: 40, Y: 80}, {X: 10, Y: 80},
		},
		Texture:         tex,
		TextureRotation: 0.25,
		TextureScale:    1,
	}

	// Warm caches.
	_ = line.Vertices()
	_ = poly.Vertices()

	lineAllocs := testing.AllocsPerRun(100, func() {
		v := line.Vertices()
		b := line.Bounds()
		if len(v) == 0 || !(b.Size.Width > 0) {
			t.Fatal("empty line mesh")
		}
	})
	if lineAllocs != 0 {
		t.Fatalf("Line steady-state Vertices/Bounds allocs = %v, want 0", lineAllocs)
	}

	polyAllocs := testing.AllocsPerRun(100, func() {
		v := poly.Vertices()
		b := poly.Bounds()
		if len(v) == 0 || !(b.Size.Width > 0) {
			t.Fatal("empty polygon mesh")
		}
	})
	if polyAllocs != 0 {
		t.Fatalf("Polygon steady-state Vertices/Bounds allocs = %v, want 0", polyAllocs)
	}

	// Verify Draw adds 0 allocations beyond core.Drawing.DrawVertices itself.
	d1 := core.NewDrawing(nil)
	d2 := core.NewDrawing(nil)
	lineVerts := line.Vertices()
	bareAllocs := testing.AllocsPerRun(50, func() {
		d1.Reset()
		d1.DrawVertices(tex, lineVerts)
	})
	drawAllocs := testing.AllocsPerRun(50, func() {
		d2.Reset()
		line.Draw(d2)
	})
	if !(drawAllocs <= bareAllocs) {
		t.Fatalf("Line.Draw allocs = %v > bare DrawVertices allocs = %v", drawAllocs, bareAllocs)
	}

	polyVerts := poly.Vertices()
	barePolyAllocs := testing.AllocsPerRun(50, func() {
		d1.Reset()
		d1.DrawVertices(tex, polyVerts)
	})
	drawPolyAllocs := testing.AllocsPerRun(50, func() {
		d2.Reset()
		poly.Draw(d2)
	})
	if !(drawPolyAllocs <= barePolyAllocs) {
		t.Fatalf("Polygon.Draw allocs = %v > bare DrawVertices allocs = %v", drawPolyAllocs, barePolyAllocs)
	}
}

func TestLineAndPolygonSafetyGuards(t *testing.T) {
	d := core.NewDrawing(nil)
	var nilLine *sprite.Line
	nilLine.Draw(d)
	var nilPoly *sprite.Polygon
	nilPoly.Draw(d)

	badLines := []*sprite.Line{
		{Points: []math2d.Vec2{{X: 0, Y: 0}, {X: 10, Y: 0}}, Width: 0},
		{Points: []math2d.Vec2{{X: 0, Y: 0}, {X: 10, Y: 0}}, Width: -5},
		{Points: []math2d.Vec2{{X: 0, Y: 0}, {X: 10, Y: 0}}, Width: float32(math.NaN())},
		{Points: []math2d.Vec2{{X: 0, Y: 0}, {X: float32(math.Inf(1)), Y: 0}}, Width: 8},
		{Points: []math2d.Vec2{{X: 5, Y: 5}, {X: 5, Y: 5}}, Width: 8},
	}
	for i, l := range badLines {
		l.Draw(d)
		if len(l.Vertices()) != 0 {
			t.Fatalf("bad line %d produced %d vertices, want 0", i, len(l.Vertices()))
		}
	}
	if len(d.Ops) != 0 {
		t.Fatalf("bad lines recorded %d ops, want 0", len(d.Ops))
	}
}

func TestGoldenLineJointsAndCaps(t *testing.T) {
	d := core.NewDrawing(nil)
	bg := color.RGBA{R: 20, G: 24, B: 34, A: 255}

	joints := []struct {
		joint sprite.LineJoint
		cap   sprite.LineCap
		color core.Color
		yOff  float32
	}{
		{sprite.LineJointSharp, sprite.LineCapNone, core.RGB(0xf4a261), 0},
		{sprite.LineJointBevel, sprite.LineCapBox, core.RGB(0x2a9d8f), 64},
		{sprite.LineJointRound, sprite.LineCapRound, core.RGB(0xe76f51), 128},
	}
	for _, row := range joints {
		l := &sprite.Line{
			Points: []math2d.Vec2{
				{X: 20, Y: 44 + row.yOff},
				{X: 72, Y: 14 + row.yOff},
				{X: 124, Y: 48 + row.yOff},
				{X: 176, Y: 18 + row.yOff},
				{X: 220, Y: 44 + row.yOff},
			},
			Width:    14,
			Color:    row.color,
			Joint:    row.joint,
			BeginCap: row.cap,
			EndCap:   row.cap,
		}
		l.Draw(d)
	}
	gametest.AssertOpsGolden(t, "line_joints_and_caps", 240, 196, d, gametest.RenderOptions{Background: bg})
}

func TestGoldenLineTextureModes(t *testing.T) {
	d := core.NewDrawing(nil)
	bg := color.RGBA{R: 22, G: 28, B: 40, A: 255}
	ropeTex := makeRopeTexture()

	// Row 1: None with gradient + width curve
	(&sprite.Line{
		Points: []math2d.Vec2{{X: 20, Y: 32}, {X: 120, Y: 18}, {X: 220, Y: 32}},
		Width:  16,
		WidthCurve: []sprite.CurveStop{
			{T: 0, Value: 0.35},
			{T: 0.5, Value: 1.25},
			{T: 1, Value: 0.35},
		},
		Gradient: []sprite.ColorStop{
			{T: 0, Color: core.RGB(0x38bdf8)},
			{T: 0.5, Color: core.RGB(0xfef08a)},
			{T: 1, Color: core.RGB(0xf43f5e)},
		},
		TextureMode: sprite.LineTextureNone,
		Joint:       sprite.LineJointRound,
		BeginCap:    sprite.LineCapRound,
		EndCap:      sprite.LineCapRound,
	}).Draw(d)

	// Row 2: Tile with rope texture
	(&sprite.Line{
		Points:      []math2d.Vec2{{X: 20, Y: 88}, {X: 85, Y: 108}, {X: 155, Y: 74}, {X: 220, Y: 94}},
		Width:       16,
		Texture:     ropeTex,
		TextureMode: sprite.LineTextureTile,
		Joint:       sprite.LineJointRound,
		BeginCap:    sprite.LineCapRound,
		EndCap:      sprite.LineCapRound,
	}).Draw(d)

	// Row 3: Stretch with rope texture
	(&sprite.Line{
		Points:      []math2d.Vec2{{X: 20, Y: 152}, {X: 120, Y: 138}, {X: 220, Y: 156}},
		Width:       16,
		Texture:     ropeTex,
		TextureMode: sprite.LineTextureStretch,
		Joint:       sprite.LineJointBevel,
		BeginCap:    sprite.LineCapBox,
		EndCap:      sprite.LineCapBox,
	}).Draw(d)

	gametest.AssertOpsGolden(t, "line_texture_modes", 240, 192, d, gametest.RenderOptions{Background: bg})
}

func TestGoldenPolygonTexturedAndInverted(t *testing.T) {
	d := core.NewDrawing(nil)
	bg := color.RGBA{R: 18, G: 22, B: 30, A: 255}
	terrainTex := makeTerrainTexture()

	// Left: concave textured terrain polygon with vertex color shading.
	(&sprite.Polygon{
		Points: []math2d.Vec2{
			{X: 12, Y: 44}, {X: 46, Y: 24}, {X: 76, Y: 42},
			{X: 108, Y: 28}, {X: 112, Y: 112}, {X: 12, Y: 112},
		},
		VertexColors: []core.Color{
			core.RGB(0xdff7d8), core.RGB(0xdff7d8), core.RGB(0xdff7d8),
			core.RGB(0xdff7d8), core.RGB(0x8899aa), core.RGB(0x8899aa),
		},
		Texture:      terrainTex,
		TextureScale: 1,
	}).Draw(d)

	// Right: inverted textured polygon (cave cutout).
	(&sprite.Polygon{
		Points: []math2d.Vec2{
			{X: 156, Y: 42}, {X: 204, Y: 36}, {X: 214, Y: 72},
			{X: 184, Y: 90}, {X: 148, Y: 74},
		},
		Texture:         terrainTex,
		TextureRotation: 0.2,
		TextureScale:    1,
		Invert:          true,
		InvertBorder:    18,
	}).Draw(d)

	gametest.AssertOpsGolden(t, "polygon_textured_and_inverted", 240, 128, d, gametest.RenderOptions{Background: bg})
}

func TestGenerateMeshScreenshots(t *testing.T) {
	outDir := os.Getenv("WRITE_MESH_SCREENSHOTS_DIR")
	if outDir == "" {
		t.Skip("set WRITE_MESH_SCREENSHOTS_DIR to render mesh showcase PNGs")
	}

	// 1. Textured rope screenshot (640x320)
	{
		d := core.NewDrawing(nil)
		// Subtle twilight sky backdrop via full-canvas gradient polygon.
		(&sprite.Polygon{
			Points: []math2d.Vec2{{X: 0, Y: 0}, {X: 640, Y: 0}, {X: 640, Y: 320}, {X: 0, Y: 320}},
			VertexColors: []core.Color{
				core.RGB(0x16213e), core.RGB(0x16213e),
				core.RGB(0x263859), core.RGB(0x263859),
			},
		}).Draw(d)

		// Wooden anchor posts on left, center, and right.
		for _, post := range []struct{ x, y, w, h float32 }{
			{34, 82, 20, 238},
			{310, 62, 20, 258},
			{586, 94, 20, 226},
		} {
			d.SetFillColor(core.RGB(0x5c3d2e)).FillRect(post.x, post.y, post.w, post.h)
			d.SetFillColor(core.RGB(0x7a523e)).FillRect(post.x+2, post.y, 6, post.h)
			d.SetFillColor(core.RGB(0x3a241b)).FillRect(post.x-4, post.y-6, post.w+8, 10)
		}

		ropeTex := makeRopeTexture()

		// Main catenary bridge rope spanning left -> center -> right posts (tiled).
		var catenary []math2d.Vec2
		for i := 0; i <= 12; i++ {
			u := float64(i) / 12.0
			x := 44 + (320-44)*u
			y := 104 + 68*math.Sin(u*math.Pi)
			catenary = append(catenary, math2d.Vec2{X: float32(x), Y: float32(y)})
		}
		for i := 1; i <= 12; i++ {
			u := float64(i) / 12.0
			x := 320 + (596-320)*u
			y := 86 + (116-86)*u + 62*math.Sin(u*math.Pi)
			catenary = append(catenary, math2d.Vec2{X: float32(x), Y: float32(y)})
		}
		(&sprite.Line{
			Points:      catenary,
			Width:       20,
			Texture:     ropeTex,
			TextureMode: sprite.LineTextureTile,
			Joint:       sprite.LineJointRound,
			BeginCap:    sprite.LineCapRound,
			EndCap:      sprite.LineCapRound,
			Gradient: []sprite.ColorStop{
				{T: 0, Color: core.RGB(0xfff1dc)},
				{T: 0.5, Color: core.RGB(0xeed2aa)},
				{T: 1, Color: core.RGB(0xffebd0)},
			},
		}).Draw(d)

		// Secondary hanging lasso loop (closed tiled rope) below left span.
		var loopPts []math2d.Vec2
		for i := range 16 {
			ang := float64(i) * 2 * math.Pi / 16
			loopPts = append(loopPts, math2d.Vec2{
				X: float32(182 + 54*math.Cos(ang)),
				Y: float32(236 + 34*math.Sin(ang)),
			})
		}
		(&sprite.Line{
			Points:      loopPts,
			Width:       14,
			Texture:     ropeTex,
			TextureMode: sprite.LineTextureTile,
			Joint:       sprite.LineJointRound,
			Closed:      true,
		}).Draw(d)

		// Glowing tapered grapple beam on right span (width curve + gradient).
		(&sprite.Line{
			Points: []math2d.Vec2{{X: 332, Y: 252}, {X: 460, Y: 212}, {X: 576, Y: 256}},
			Width:  18,
			WidthCurve: []sprite.CurveStop{
				{T: 0, Value: 0.35},
				{T: 0.5, Value: 1.35},
				{T: 1, Value: 0.35},
			},
			Gradient: []sprite.ColorStop{
				{T: 0, Color: core.RGB(0x38bdf8)},
				{T: 0.5, Color: core.RGB(0xfef08a)},
				{T: 1, Color: core.RGB(0xf97316)},
			},
			Joint:    sprite.LineJointRound,
			BeginCap: sprite.LineCapRound,
			EndCap:   sprite.LineCapRound,
		}).Draw(d)

		img := gametest.RenderOps(640, 320, d)
		if err := gametest.WritePNG(filepath.Join(outDir, "textured-rope.png"), img); err != nil {
			t.Fatalf("write textured-rope.png: %v", err)
		}
	}

	// 2. Textured terrain fill screenshot (640x320)
	{
		d := core.NewDrawing(nil)
		// Sky-to-horizon backdrop.
		(&sprite.Polygon{
			Points: []math2d.Vec2{{X: 0, Y: 0}, {X: 640, Y: 0}, {X: 640, Y: 320}, {X: 0, Y: 320}},
			VertexColors: []core.Color{
				core.RGB(0x1b2a49), core.RGB(0x1b2a49),
				core.RGB(0x465881), core.RGB(0x465881),
			},
		}).Draw(d)

		terrainTex := makeTerrainTexture()

		// Left/center concave hillside terrain polygon with tiled stone texture and vertical shading.
		ridge := []math2d.Vec2{
			{X: 0, Y: 182}, {X: 56, Y: 152}, {X: 112, Y: 168},
			{X: 176, Y: 124}, {X: 238, Y: 154}, {X: 294, Y: 138},
			{X: 356, Y: 184}, {X: 392, Y: 204},
		}
		terrainPts := append(append([]math2d.Vec2(nil), ridge...),
			math2d.Vec2{X: 392, Y: 320},
			math2d.Vec2{X: 0, Y: 320},
		)
		vCols := make([]core.Color, len(terrainPts))
		for i := range ridge {
			vCols[i] = core.RGB(0xdbe7c9)
		}
		vCols[len(vCols)-2] = core.RGB(0x6e7885)
		vCols[len(vCols)-1] = core.RGB(0x6e7885)

		(&sprite.Polygon{
			Points:       terrainPts,
			VertexColors: vCols,
			Texture:      terrainTex,
			TextureScale: 1,
		}).Draw(d)

		// Mossy grass cap polyline running along the terrain ridge.
		(&sprite.Line{
			Points:   ridge,
			Width:    14,
			Joint:    sprite.LineJointRound,
			BeginCap: sprite.LineCapRound,
			EndCap:   sprite.LineCapRound,
			Gradient: []sprite.ColorStop{
				{T: 0, Color: core.RGB(0x4f9d69)},
				{T: 0.5, Color: core.RGB(0x74c67a)},
				{T: 1, Color: core.RGB(0x3f8f5c)},
			},
		}).Draw(d)

		// Right side: inverted textured stone cave cutout with rotated texture.
		(&sprite.Polygon{
			Points: []math2d.Vec2{
				{X: 468, Y: 108}, {X: 548, Y: 96}, {X: 586, Y: 152},
				{X: 560, Y: 222}, {X: 484, Y: 228}, {X: 452, Y: 166},
			},
			Color:           core.RGB(0xc8baa8),
			Texture:         terrainTex,
			TextureRotation: 0.16,
			TextureScale:    1,
			Invert:          true,
			InvertBorder:    44,
		}).Draw(d)

		img := gametest.RenderOps(640, 320, d)
		if err := gametest.WritePNG(filepath.Join(outDir, "textured-terrain.png"), img); err != nil {
			t.Fatalf("write textured-terrain.png: %v", err)
		}
	}
}

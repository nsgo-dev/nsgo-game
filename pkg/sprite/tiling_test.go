package sprite_test

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"math"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/gametest"
	"github.com/nsgo-dev/nsgo-game/pkg/math2d"
	"github.com/nsgo-dev/nsgo-game/pkg/softraster"
	"github.com/nsgo-dev/nsgo-game/pkg/sprite"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

// makeBleedingSentinelAtlas creates a 32x32 atlas whose entire background is bright magenta
// (sentinel color #ff00ff), with an 8x8 tile frame placed cleanly at (12, 12) colored with
// four distinct quadrants (red, green, blue, yellow). Any neighbor-frame bleed shows magenta.
func makeBleedingSentinelAtlas() (core.ImageSource, sprite.Frame, color.RGBA) {
	sentinel := color.RGBA{R: 255, G: 0, B: 255, A: 255}
	img := image.NewRGBA(image.Rect(0, 0, 32, 32))
	for y := range 32 {
		for x := range 32 {
			img.SetRGBA(x, y, sentinel)
		}
	}
	quads := [4]color.RGBA{
		{R: 220, G: 40, B: 40, A: 255},  // TL red
		{R: 40, G: 200, B: 40, A: 255},  // TR green
		{R: 40, G: 80, B: 220, A: 255},  // BL blue
		{R: 240, G: 220, B: 40, A: 255}, // BR yellow
	}
	for y := range 8 {
		for x := range 8 {
			q := 0
			if x >= 4 {
				q |= 1
			}
			if y >= 4 {
				q |= 2
			}
			img.SetRGBA(12+x, 12+y, quads[q])
		}
	}
	src := core.ImageSource{Pixels: img, Size: core.Size{Width: 32, Height: 32}}
	frame := sprite.Frame{Name: "quad8", X: 12, Y: 12, W: 8, H: 8, Width: 8, Height: 8}
	return src, frame, sentinel
}

func assertNoSentinelPixels(t *testing.T, img *image.RGBA, sentinel color.RGBA) {
	t.Helper()
	b := img.Bounds()
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			c := img.RGBAAt(x, y)
			if c.A > 0 && c.R > 200 && c.G < 20 && c.B > 200 {
				t.Fatalf("neighbor-frame bleed detected at (%d, %d): got %v (sentinel %v)", x, y, c, sentinel)
			}
		}
	}
}

func TestTilingSpriteStandaloneImageAndScrolling(t *testing.T) {
	// 8x8 standalone tile: left half red, right half blue.
	tileImg := image.NewRGBA(image.Rect(0, 0, 8, 8))
	red := color.RGBA{R: 220, G: 30, B: 30, A: 255}
	blue := color.RGBA{R: 30, G: 60, B: 220, A: 255}
	for y := range 8 {
		for x := range 8 {
			if x < 4 {
				tileImg.SetRGBA(x, y, red)
			} else {
				tileImg.SetRGBA(x, y, blue)
			}
		}
	}
	src := core.ImageSource{Pixels: tileImg, Size: core.Size{Width: 8, Height: 8}}

	ts := sprite.NewTilingSprite(src, sprite.Frame{}, 20, 12)
	ts.X, ts.Y = 4, 4
	ts.TileOffsetX = 2 // shifts pattern right by 2: [0..2)=blue, [2..6)=red, [6..10)=blue, ...

	var d core.Drawing
	ts.Draw(&d)

	bg := core.RGB(0x0a0a0a)
	bgRGBA := color.RGBA{R: 10, G: 10, B: 10, A: 255}
	out, err := softraster.RenderRGBA(&d, 32, 24, bg)
	if err != nil {
		t.Fatalf("RenderRGBA: %v", err)
	}

	// Outside [4, 24) x [4, 16) must remain pure background.
	if got := out.RGBAAt(3, 8); got != bgRGBA {
		t.Fatalf("outside left (3,8) = %v, want bg %v", got, bgRGBA)
	}
	if got := out.RGBAAt(24, 8); got != bgRGBA {
		t.Fatalf("outside right (24,8) = %v, want bg %v", got, bgRGBA)
	}
	if got := out.RGBAAt(10, 16); got != bgRGBA {
		t.Fatalf("outside bottom (10,16) = %v, want bg %v", got, bgRGBA)
	}

	// Inside box with TileOffsetX=2:
	// local x=1 -> screen (5, 8) is wrapped right half (blue).
	if got := out.RGBAAt(5, 8); got != blue {
		t.Fatalf("local x=1 (5,8) = %v, want blue %v", got, blue)
	}
	// local x=3 -> screen (7, 8) is left half (red).
	if got := out.RGBAAt(7, 8); got != red {
		t.Fatalf("local x=3 (7,8) = %v, want red %v", got, red)
	}
	// local x=7 -> screen (11, 8) is right half (blue).
	if got := out.RGBAAt(11, 8); got != blue {
		t.Fatalf("local x=7 (11,8) = %v, want blue %v", got, blue)
	}
	// local x=11 -> screen (15, 8) is next tile's left half (red).
	if got := out.RGBAAt(15, 8); got != red {
		t.Fatalf("local x=11 (15,8) = %v, want red %v", got, red)
	}

	// Negative and huge offsets wrap identically modulo period (8).
	tsHuge := ts
	tsHuge.TileOffsetX = 2 + 8*100000
	var dHuge core.Drawing
	tsHuge.Draw(&dHuge)
	outHuge, err := softraster.RenderRGBA(&dHuge, 32, 24, bg)
	if err != nil {
		t.Fatalf("RenderRGBA huge: %v", err)
	}
	if outHuge.RGBAAt(5, 8) != blue || outHuge.RGBAAt(7, 8) != red {
		t.Fatalf("huge offset did not wrap cleanly: (5,8)=%v (7,8)=%v", outHuge.RGBAAt(5, 8), outHuge.RGBAAt(7, 8))
	}
}

func TestTilingSpritePackedAtlasZeroNeighborBleed(t *testing.T) {
	atlasImg, frame, sentinel := makeBleedingSentinelAtlas()
	bg := core.RGB(0x000000)
	bgRGBA := color.RGBA{R: 0, G: 0, B: 0, A: 255}

	cases := []struct {
		name  string
		setup func(*sprite.TilingSprite)
	}{
		{
			name: "axis_aligned_scrolled_scaled",
			setup: func(ts *sprite.TilingSprite) {
				ts.TileOffsetX = 3
				ts.TileOffsetY = -5
				ts.TileScaleX = 1.5
				ts.TileScaleY = 2.0
			},
		},
		{
			name: "rotated_tiles",
			setup: func(ts *sprite.TilingSprite) {
				ts.TileOffsetX = 5
				ts.TileOffsetY = 7
				ts.TileScaleX = 1.25
				ts.TileScaleY = 0.75
				ts.TileRotation = 0.6
			},
		},
		{
			name: "trimmed_frame_axis_aligned",
			setup: func(ts *sprite.TilingSprite) {
				// 8x8 pixels sit at offset (4, 4) inside a 16x16 untrimmed tile cell.
				ts.Frame = sprite.Frame{
					Name: "trimmed", X: 12, Y: 12, W: 8, H: 8,
					OffsetX: 4, OffsetY: 4, Width: 16, Height: 16,
				}
				ts.TileOffsetX = 6
				ts.TileOffsetY = 5
			},
		},
		{
			name: "trimmed_frame_rotated",
			setup: func(ts *sprite.TilingSprite) {
				ts.Frame = sprite.Frame{
					Name: "trimmed_rot", X: 12, Y: 12, W: 8, H: 8,
					OffsetX: 4, OffsetY: 4, Width: 16, Height: 16,
				}
				ts.TileRotation = math.Pi / 6
			},
		},
		{
			name: "flipped_atlas_frame",
			setup: func(ts *sprite.TilingSprite) {
				f := frame
				f.FlipX = true
				f.FlipY = true
				ts.Frame = f
				ts.TileOffsetX = 2
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ts := sprite.NewTilingSprite(atlasImg, frame, 40, 32)
			ts.X, ts.Y = 8, 8
			tc.setup(&ts)

			var d core.Drawing
			ts.Draw(&d)

			// Verify every emitted DrawImageFrom source rect stays strictly inside [12, 20] x [12, 20].
			draws := gametest.ImageDraws(&d)
			if len(draws) == 0 {
				t.Fatalf("expected non-empty image draws")
			}
			for i, dr := range draws {
				if !(dr.SX >= 12-1e-4) || !(dr.SY >= 12-1e-4) || !(dr.SX+dr.SW <= 20+1e-4) || !(dr.SY+dr.SH <= 20+1e-4) {
					t.Fatalf("draw %d source rect (%v,%v,%v,%v) escapes frame [12,20]x[12,20]", i, dr.SX, dr.SY, dr.SW, dr.SH)
				}
			}

			out, err := softraster.RenderRGBA(&d, 64, 56, bg)
			if err != nil {
				t.Fatalf("RenderRGBA: %v", err)
			}
			assertNoSentinelPixels(t, out, sentinel)

			// Confirm pixels outside the bounded box [8, 48) x [8, 40) stay untouched background.
			for _, pt := range [][2]int{{4, 20}, {52, 20}, {24, 4}, {24, 44}} {
				if got := out.RGBAAt(pt[0], pt[1]); got != bgRGBA {
					t.Fatalf("pixel outside bounded box at (%d,%d) = %v, want bg %v", pt[0], pt[1], got, bgRGBA)
				}
			}
		})
	}
}

func TestTilingSpriteTrimmedCellLeavesTransparentGaps(t *testing.T) {
	atlasImg, _, _ := makeBleedingSentinelAtlas()
	// 8x8 pixels placed at (4, 4) inside a 16x16 untrimmed tile cell -> [0..4) is transparent margin.
	trimmed := sprite.Frame{Name: "trim", X: 12, Y: 12, W: 8, H: 8, OffsetX: 4, OffsetY: 4, Width: 16, Height: 16}
	ts := sprite.NewTilingSprite(atlasImg, trimmed, 32, 16)

	var d core.Drawing
	ts.Draw(&d)
	bg := core.RGB(0x050505)
	bgRGBA := color.RGBA{R: 5, G: 5, B: 5, A: 255}
	out, err := softraster.RenderRGBA(&d, 32, 16, bg)
	if err != nil {
		t.Fatalf("RenderRGBA: %v", err)
	}
	// (1, 1) and (13, 1) are in the transparent margin of tile 0; (17, 1) is in margin of tile 1.
	for _, pt := range [][2]int{{1, 1}, {13, 1}, {17, 1}} {
		if got := out.RGBAAt(pt[0], pt[1]); got != bgRGBA {
			t.Fatalf("trimmed margin (%d,%d) = %v, want bg %v", pt[0], pt[1], got, bgRGBA)
		}
	}
	// (6, 6) is inside tile 0's red TL quadrant; (22, 6) is inside tile 1's red TL quadrant.
	wantRed := color.RGBA{R: 220, G: 40, B: 40, A: 255}
	if got := out.RGBAAt(6, 6); got != wantRed {
		t.Fatalf("tile 0 pixel (6,6) = %v, want %v", got, wantRed)
	}
	if got := out.RGBAAt(22, 6); got != wantRed {
		t.Fatalf("tile 1 pixel (22,6) = %v, want %v", got, wantRed)
	}
}

func TestTilingSpriteTRSAlphaTintBlendMaskAndBounds(t *testing.T) {
	img := sheet.Image
	frame := sheet.Frames["hero"]
	ts := sprite.NewTilingSprite(img, frame, 32, 16)
	ts.X, ts.Y = 50, 40
	ts.OriginX, ts.OriginY = 16, 8
	ts.ScaleX, ts.ScaleY = 2, 2
	ts.Alpha = 0.5
	ts.Tint = core.RGB(0xff4040)
	ts.Blend = core.CompositeLighter
	mask := sprite.RectMask(core.Bounds{Origin: core.Point{X: 10, Y: 10}, Size: core.Size{Width: 80, Height: 60}})
	ts.Mask = &mask

	if ts.Pos() != (math2d.Vec2{X: 50, Y: 40}) || ts.Origin() != (math2d.Vec2{X: 16, Y: 8}) || ts.Scale() != (math2d.Vec2{X: 2, Y: 2}) {
		t.Fatalf("accessors mismatch: pos=%v origin=%v scale=%v", ts.Pos(), ts.Origin(), ts.Scale())
	}
	wantBounds := math2d.Rect{X: 18, Y: 24, W: 64, H: 32}
	if got := ts.Bounds(); got != wantBounds {
		t.Fatalf("Bounds = %+v, want %+v", got, wantBounds)
	}

	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		return core.Canvas{TestID: "tiling", Style: core.Style{Width: core.Pt(120), Height: core.Pt(100)}, Draw: func(d *core.Drawing, _ core.Size) {
			ts.Draw(d)
		}}
	})
	draws := gametest.ImageDraws(app.Find("tiling").Drawing)
	if len(draws) != 2 {
		t.Fatalf("expected 2 tiled draws (32/16 x 16/16), got %d", len(draws))
	}
	for i, dr := range draws {
		if dr.Tint != ts.Tint || dr.Composite != core.CompositeLighter || !(math.Abs(float64(dr.Alpha-0.5)) <= 1e-4) {
			t.Fatalf("draw %d state = (alpha=%v, tint=%#x, blend=%v), want (0.5, %#x, lighter)", i, dr.Alpha, dr.Tint, dr.Composite, ts.Tint)
		}
	}
}

func TestTilingSpriteEdgeCasesAndHugeTileGuard(t *testing.T) {
	img, frame, _ := makeBleedingSentinelAtlas()
	nan := float32(math.NaN())
	inf := float32(math.Inf(1))

	emptyCases := []struct {
		name string
		ts   sprite.TilingSprite
	}{
		{"zero_value", sprite.TilingSprite{}},
		{"empty_image", sprite.NewTilingSprite(core.ImageSource{}, frame, 32, 32)},
		{"zero_width", sprite.NewTilingSprite(img, frame, 0, 32)},
		{"neg_height", sprite.NewTilingSprite(img, frame, 32, -10)},
		{"zero_tile_scale_x", func() sprite.TilingSprite {
			s := sprite.NewTilingSprite(img, frame, 32, 32)
			s.TileScaleX = 0
			return s
		}()},
		{"neg_tile_scale_y", func() sprite.TilingSprite {
			s := sprite.NewTilingSprite(img, frame, 32, 32)
			s.TileScaleY = -1
			return s
		}()},
		{"zero_scale_x", func() sprite.TilingSprite { s := sprite.NewTilingSprite(img, frame, 32, 32); s.ScaleX = 0; return s }()},
		{"zero_alpha", func() sprite.TilingSprite { s := sprite.NewTilingSprite(img, frame, 32, 32); s.Alpha = 0; return s }()},
		{"zero_alpha_tint", func() sprite.TilingSprite {
			s := sprite.NewTilingSprite(img, frame, 32, 32)
			s.Tint = core.RGBA(0xff0000, 0)
			return s
		}()},
		{"empty_mask", func() sprite.TilingSprite {
			s := sprite.NewTilingSprite(img, frame, 32, 32)
			m := sprite.RectMask(core.Bounds{})
			s.Mask = &m
			return s
		}()},
		{"nan_offset", func() sprite.TilingSprite {
			s := sprite.NewTilingSprite(img, frame, 32, 32)
			s.TileOffsetX = nan
			return s
		}()},
		{"inf_scale", func() sprite.TilingSprite {
			s := sprite.NewTilingSprite(img, frame, 32, 32)
			s.TileScaleX = inf
			return s
		}()},
		{"nan_rotation", func() sprite.TilingSprite {
			s := sprite.NewTilingSprite(img, frame, 32, 32)
			s.TileRotation = nan
			return s
		}()},
		{"nan_alpha", func() sprite.TilingSprite { s := sprite.NewTilingSprite(img, frame, 32, 32); s.Alpha = nan; return s }()},
		{"empty_trimmed_subrect", sprite.NewTilingSprite(img, sprite.Frame{Width: 16, Height: 16}, 32, 32)},
		{"unsized_uri_image", sprite.NewTilingSprite(core.ImageSource{URI: "asset:unknown.png"}, sprite.Frame{}, 32, 32)},
	}
	for _, tc := range emptyCases {
		var d core.Drawing
		tc.ts.Draw(&d)
		if len(d.Ops) != 0 {
			t.Errorf("%s: emitted %d ops, want 0", tc.name, len(d.Ops))
		}
	}

	// Nil receiver / nil drawing must not panic.
	var nilTS *sprite.TilingSprite
	var d core.Drawing
	nilTS.Draw(&d)
	valid := sprite.NewTilingSprite(img, frame, 32, 32)
	valid.Draw(nil)

	// Pathological tiny TileScale (1e-9) must terminate cleanly and stay bounded without hanging or OOM.
	for _, rot := range []float32{0, 0.5} {
		huge := sprite.NewTilingSprite(img, frame, 1000, 1000)
		huge.TileScaleX = 1e-9
		huge.TileScaleY = 1e-9
		huge.TileRotation = rot
		var dh core.Drawing
		huge.Draw(&dh)
		if n := len(gametest.ImageDraws(&dh)); n > 1<<16 {
			t.Fatalf("tiny TileScale (rot=%v) emitted %d draws, want <= %d", rot, n, 1<<16)
		}
	}
}

// drawCoverage returns the axis-aligned extent of the given image draws' corners and the sum of their areas.
func drawCoverage(draws []gametest.ImageDraw) (minX, minY, maxX, maxY, area float64) {
	minX, minY = math.Inf(1), math.Inf(1)
	maxX, maxY = math.Inf(-1), math.Inf(-1)
	for _, dr := range draws {
		x0, y0 := float64(dr.Corners[0].X), float64(dr.Corners[0].Y)
		x1, y1 := float64(dr.Corners[2].X), float64(dr.Corners[2].Y)
		minX, minY = math.Min(minX, x0), math.Min(minY, y0)
		maxX, maxY = math.Max(maxX, x1), math.Max(maxY, y1)
		area += (x1 - x0) * (y1 - y0)
	}
	return minX, minY, maxX, maxY, area
}

func TestTilingSpriteSmallTileFillsFullScreenBox(t *testing.T) {
	src := core.ImageSource{Pixels: image.NewRGBA(image.Rect(0, 0, 16, 16)), Size: core.Size{Width: 16, Height: 16}}
	for _, tc := range []struct {
		name string
		w, h float32
	}{
		{"1080p", 1920, 1080},
		{"4k", 3840, 2160},
	} {
		ts := sprite.NewTilingSprite(src, sprite.Frame{}, tc.w, tc.h)
		var d core.Drawing
		ts.Draw(&d)
		draws := gametest.ImageDraws(&d)
		wantCount := int(math.Ceil(float64(tc.w)/16) * math.Ceil(float64(tc.h)/16))
		if len(draws) != wantCount {
			t.Errorf("%s: %d draws, want %d", tc.name, len(draws), wantCount)
		}
		minX, minY, maxX, maxY, area := drawCoverage(draws)
		if minX != 0 || minY != 0 || maxX != float64(tc.w) || maxY != float64(tc.h) {
			t.Errorf("%s: tiles cover [%v,%v]x[%v,%v], want [0,%v]x[0,%v]", tc.name, minX, maxX, minY, maxY, tc.w, tc.h)
		}
		if want := float64(tc.w) * float64(tc.h); !(math.Abs(area-want) <= 1e-3*want) {
			t.Errorf("%s: tiles cover area %v, want %v", tc.name, area, want)
		}
	}
}

func encodeTilingTestPNG(t *testing.T, img image.Image) []byte {
	t.Helper()
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatalf("png.Encode: %v", err)
	}
	return buf.Bytes()
}

func TestTilingSpritePNGDataAndOffscreenSources(t *testing.T) {
	// 8x8 PNG encoded into ImageSource.Data (zero Size, nil Pixels).
	raw := image.NewRGBA(image.Rect(0, 0, 8, 8))
	green := color.RGBA{R: 40, G: 210, B: 70, A: 255}
	for y := range 8 {
		for x := range 8 {
			raw.SetRGBA(x, y, green)
		}
	}
	pngData := encodeTilingTestPNG(t, raw)

	// 1x density PNG data source.
	src1x := core.ImageSource{Data: pngData}
	ts1x := sprite.NewTilingSprite(src1x, sprite.Frame{}, 24, 16)
	var d1x core.Drawing
	ts1x.Draw(&d1x)
	if got := len(gametest.ImageDraws(&d1x)); got != 6 { // 3x2 tiles of 8x8
		t.Fatalf("PNG Data 1x draws = %d, want 6", got)
	}
	out, err := softraster.RenderRGBA(&d1x, 24, 16, 0)
	if err != nil {
		t.Fatalf("RenderRGBA PNG Data: %v", err)
	}
	if c := out.RGBAAt(20, 12); c != green {
		t.Fatalf("PNG Data pixel (20,12) = %v, want %v", c, green)
	}

	// 2x density (asset:...@2x.png) PNG data source: 8x8 pixels represent a 4x4 point tile -> 6x4 = 24 tiles across 24x16.
	src2x := core.ImageSource{URI: "asset:tile@2x.png", Data: pngData}
	ts2x := sprite.NewTilingSprite(src2x, sprite.Frame{}, 24, 16)
	var d2x core.Drawing
	ts2x.Draw(&d2x)
	if got := len(gametest.ImageDraws(&d2x)); got != 24 {
		t.Fatalf("PNG Data 2x draws = %d, want 24", got)
	}

	// OffscreenCanvas source (zero Size, nil Pixels, non-nil Offscreen).
	offDraw := core.NewDrawing(nil)
	offDraw.SetFillColor(core.RGB(0x2288ff)).FillRect(0, 0, 10, 10)
	offSrc := core.ImageSource{
		Offscreen: &core.OffscreenCanvas{
			ID:      9001,
			Version: 1,
			Size:    core.Size{Width: 10, Height: 10},
			Scale:   1,
			Drawing: offDraw,
		},
	}
	tsOff := sprite.NewTilingSprite(offSrc, sprite.Frame{}, 25, 20)
	var dOff core.Drawing
	tsOff.Draw(&dOff)
	if got := len(gametest.ImageDraws(&dOff)); got != 6 { // 3x2 tiles covering 25x20
		t.Fatalf("OffscreenCanvas draws = %d, want 6", got)
	}
}

func TestTilingSpriteNegativeScaleRotationBoundsExtremeOffsetsAndStateRestore(t *testing.T) {
	img, frame, _ := makeBleedingSentinelAtlas()

	// Negative ScaleX/ScaleY + Rotation + Bounds.
	ts := sprite.NewTilingSprite(img, frame, 20, 10)
	ts.X, ts.Y = 50, 50
	ts.OriginX, ts.OriginY = 10, 5
	ts.ScaleX, ts.ScaleY = -2, -3
	ts.Rotation = math.Pi / 2
	b := ts.Bounds()
	// Local box [-10,10]x[-5,5] scaled by (-2,-3) -> [-20,20]x[-15,15], rotated 90deg -> [-15,15]x[-20,20] around (50,50).
	if !(math.Abs(float64(b.X-35)) <= 1e-3) || !(math.Abs(float64(b.Y-30)) <= 1e-3) ||
		!(math.Abs(float64(b.W-30)) <= 1e-3) || !(math.Abs(float64(b.H-40)) <= 1e-3) {
		t.Fatalf("mirrored rotated Bounds = %+v, want {35 30 30 40}", b)
	}

	// Extreme ±1e20 offsets in both unrotated and rotated modes never panic or overflow.
	for _, off := range []float32{1e20, -1e20} {
		for _, rot := range []float32{0, 0.7} {
			ext := sprite.NewTilingSprite(img, frame, 24, 24)
			ext.TileOffsetX = off
			ext.TileOffsetY = -off
			ext.TileRotation = rot
			var d core.Drawing
			ext.Draw(&d)
			if len(gametest.ImageDraws(&d)) == 0 {
				t.Fatalf("extreme offset %v rot %v drew nothing", off, rot)
			}
		}
	}

	// Mask + TileRotation != 0 + Blend + Alpha must restore drawing state cleanly for subsequent draws.
	masked := sprite.NewTilingSprite(img, frame, 24, 24)
	masked.TileRotation = 0.4
	masked.Alpha = 0.5
	masked.Blend = core.CompositeLighter
	m := sprite.RectMask(core.Bounds{Origin: core.Point{X: 2, Y: 2}, Size: core.Size{Width: 20, Height: 20}})
	masked.Mask = &m

	var d core.Drawing
	masked.Draw(&d)
	// Subsequent plain draw must have default Alpha=1, CompositeSourceOver, empty Clip, identity transform.
	d.DrawImageFrom(img, 12, 12, 8, 8, 40, 40, 8, 8)
	draws := gametest.ImageDraws(&d)
	last := draws[len(draws)-1]
	if last.Alpha != 1 || last.Composite != core.CompositeSourceOver || len(last.Clip) != 0 ||
		last.Corners[0] != (core.Point{X: 40, Y: 40}) || last.Corners[2] != (core.Point{X: 48, Y: 48}) {
		t.Fatalf("canvas state leaked after masked rotated TilingSprite: last=%+v", last)
	}
}

func TestTilingSpriteSymmetricWideAndTallGridClamping(t *testing.T) {
	img, frame, _ := makeBleedingSentinelAtlas() // 8x8 frame

	// Wide strip: 2000 cols x 40 rows = 80000 > 65536 -> clamped to floor(65536/40)=1638 cols x 40 rows = 65520.
	wide := sprite.NewTilingSprite(img, frame, 2000*8, 40*8)
	var dWide core.Drawing
	wide.Draw(&dWide)
	wideCount := len(gametest.ImageDraws(&dWide))

	// Tall strip: 40 cols x 2000 rows = 80000 > 65536 -> clamped to 40 cols x floor(65536/40)=1638 rows = 65520.
	tall := sprite.NewTilingSprite(img, frame, 40*8, 2000*8)
	var dTall core.Drawing
	tall.Draw(&dTall)
	tallCount := len(gametest.ImageDraws(&dTall))

	if wideCount != 65520 || tallCount != 65520 {
		t.Fatalf("asymmetric grid clamping: wide=%d tall=%d, want both 65520", wideCount, tallCount)
	}
}

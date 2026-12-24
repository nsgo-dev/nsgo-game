package sprite_test

import (
	"image"
	"image/color"
	"math"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/gametest"
	"github.com/nsgo-dev/nsgo-game/pkg/softraster"
	"github.com/nsgo-dev/nsgo-game/pkg/sprite"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

var panelFrame = sprite.Frame{Name: "panel", X: 10, Y: 20, W: 32, H: 24, Width: 32, Height: 24}

func TestNineSliceDrawsNineSubRectanglesStretched(t *testing.T) {
	img := sheet.Image
	ns := sprite.NineSlice{
		Image:  img,
		Frame:  panelFrame,
		Insets: sprite.Insets{Left: 6, Top: 4, Right: 8, Bottom: 5},
	}
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		return core.View{Children: []core.Node{
			core.Canvas{TestID: "slice", Style: core.Style{Width: core.Pt(200), Height: core.Pt(120)}, Draw: func(d *core.Drawing, _ core.Size) {
				ns.Draw(d, 10, 15, 100, 60)
			}},
			core.Canvas{TestID: "hand", Style: core.Style{Width: core.Pt(200), Height: core.Pt(120)}, Draw: func(d *core.Drawing, _ core.Size) {
				// Source x: [10, 16, 34] widths [6, 18, 8]; dest x: [10, 16, 102] widths [6, 86, 8].
				// Source y: [20, 24, 39] heights [4, 15, 5]; dest y: [15, 19, 70] heights [4, 51, 5].
				d.DrawImageFrom(img, 10, 20, 6, 4, 10, 15, 6, 4)
				d.DrawImageFrom(img, 16, 20, 18, 4, 16, 15, 86, 4)
				d.DrawImageFrom(img, 34, 20, 8, 4, 102, 15, 8, 4)

				d.DrawImageFrom(img, 10, 24, 6, 15, 10, 19, 6, 51)
				d.DrawImageFrom(img, 16, 24, 18, 15, 16, 19, 86, 51)
				d.DrawImageFrom(img, 34, 24, 8, 15, 102, 19, 8, 51)

				d.DrawImageFrom(img, 10, 39, 6, 5, 10, 70, 6, 5)
				d.DrawImageFrom(img, 16, 39, 18, 5, 16, 70, 86, 5)
				d.DrawImageFrom(img, 34, 39, 8, 5, 102, 70, 8, 5)
			}},
		}}
	})
	sameOps(t, app.Find("slice").Drawing, app.Find("hand").Drawing)
}

func TestNineSliceHandlesZeroInsetsAndThreeSlice(t *testing.T) {
	img := sheet.Image
	zero := sprite.NineSlice{Image: img, Frame: panelFrame}
	horiz := sprite.NineSlice{Image: img, Frame: panelFrame, Insets: sprite.Insets{Left: 6, Right: 8}}

	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		return core.View{Children: []core.Node{
			core.Canvas{TestID: "slice", Style: core.Style{Width: core.Pt(200), Height: core.Pt(120)}, Draw: func(d *core.Drawing, _ core.Size) {
				zero.Draw(d, 0, 0, 80, 40)
				horiz.Draw(d, 5, 50, 60, 24)
			}},
			core.Canvas{TestID: "hand", Style: core.Style{Width: core.Pt(200), Height: core.Pt(120)}, Draw: func(d *core.Drawing, _ core.Size) {
				// Zero insets emit a single DrawImageFrom for the whole frame.
				d.DrawImageFrom(img, 10, 20, 32, 24, 0, 0, 80, 40)
				// Top/bottom zero insets emit only the three middle-row slices.
				d.DrawImageFrom(img, 10, 20, 6, 24, 5, 50, 6, 24)
				d.DrawImageFrom(img, 16, 20, 18, 24, 11, 50, 46, 24)
				d.DrawImageFrom(img, 34, 20, 8, 24, 57, 50, 8, 24)
			}},
		}}
	})
	sameOps(t, app.Find("slice").Drawing, app.Find("hand").Drawing)
}

func TestNineSliceShrinksCornersProportionallyWhenSmallerThanMargins(t *testing.T) {
	img := sheet.Image
	ns := sprite.NineSlice{
		Image:  img,
		Frame:  panelFrame,
		Insets: sprite.Insets{Left: 12, Top: 6, Right: 4, Bottom: 6},
	}
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		return core.View{Children: []core.Node{
			core.Canvas{TestID: "slice", Style: core.Style{Width: core.Pt(100), Height: core.Pt(100)}, Draw: func(d *core.Drawing, _ core.Size) {
				// Both axes smaller than margins (16 -> 8, 12 -> 6): only the 4 corners draw at half size.
				ns.Draw(d, 2, 3, 8, 6)
				// Width smaller than margins (16 -> 8), height larger (20): 4 corners + left and right edges.
				ns.Draw(d, 20, 10, 8, 20)
				// Degenerate sizes draw nothing.
				ns.Draw(d, 0, 0, 0, 20)
				ns.Draw(d, 0, 0, 20, -1)
				(&sprite.NineSlice{Image: img}).Draw(d, 0, 0, 20, 20)
			}},
			core.Canvas{TestID: "hand", Style: core.Style{Width: core.Pt(100), Height: core.Pt(100)}, Draw: func(d *core.Drawing, _ core.Size) {
				// Half-size corners: left 6, right 2, top 3, bottom 3.
				d.DrawImageFrom(img, 10, 20, 12, 6, 2, 3, 6, 3)
				d.DrawImageFrom(img, 38, 20, 4, 6, 8, 3, 2, 3)
				d.DrawImageFrom(img, 10, 38, 12, 6, 2, 6, 6, 3)
				d.DrawImageFrom(img, 38, 38, 4, 6, 8, 6, 2, 3)

				// Shrunk width (6 + 2), full height (6 + 8 + 6).
				d.DrawImageFrom(img, 10, 20, 12, 6, 20, 10, 6, 6)
				d.DrawImageFrom(img, 38, 20, 4, 6, 26, 10, 2, 6)
				d.DrawImageFrom(img, 10, 26, 12, 12, 20, 16, 6, 8)
				d.DrawImageFrom(img, 38, 26, 4, 12, 26, 16, 2, 8)
				d.DrawImageFrom(img, 10, 38, 12, 6, 20, 24, 6, 6)
				d.DrawImageFrom(img, 38, 38, 4, 6, 26, 24, 2, 6)
			}},
		}}
	})
	sameOps(t, app.Find("slice").Drawing, app.Find("hand").Drawing)
}

func TestNineSliceTilesCenterWithCroppedTrailingTiles(t *testing.T) {
	img := sheet.Image
	// 20x20 frame with 5pt margins -> 10x10 center tile.
	frame := sprite.Frame{Name: "box", X: 0, Y: 0, W: 20, H: 20, Width: 20, Height: 20}
	ns := sprite.NineSlice{
		Image:      img,
		Frame:      frame,
		Insets:     sprite.Insets{Left: 5, Top: 5, Right: 5, Bottom: 5},
		TileCenter: true,
	}
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		return core.View{Children: []core.Node{
			core.Canvas{TestID: "slice", Style: core.Style{Width: core.Pt(100), Height: core.Pt(100)}, Draw: func(d *core.Drawing, _ core.Size) {
				// Center dest is 15 wide x 12 high: 2 cols (10, 5) x 2 rows (10, 2).
				ns.Draw(d, 0, 0, 25, 22)
			}},
			core.Canvas{TestID: "hand", Style: core.Style{Width: core.Pt(100), Height: core.Pt(100)}, Draw: func(d *core.Drawing, _ core.Size) {
				d.DrawImageFrom(img, 0, 0, 5, 5, 0, 0, 5, 5)
				d.DrawImageFrom(img, 5, 0, 10, 5, 5, 0, 15, 5)
				d.DrawImageFrom(img, 15, 0, 5, 5, 20, 0, 5, 5)

				d.DrawImageFrom(img, 0, 5, 5, 10, 0, 5, 5, 12)
				// Tiled 10x10 center across 15x12.
				d.DrawImageFrom(img, 5, 5, 10, 10, 5, 5, 10, 10)
				d.DrawImageFrom(img, 5, 5, 5, 10, 15, 5, 5, 10)
				d.DrawImageFrom(img, 5, 5, 10, 2, 5, 15, 10, 2)
				d.DrawImageFrom(img, 5, 5, 5, 2, 15, 15, 5, 2)
				d.DrawImageFrom(img, 15, 5, 5, 10, 20, 5, 5, 12)

				d.DrawImageFrom(img, 0, 15, 5, 5, 0, 17, 5, 5)
				d.DrawImageFrom(img, 5, 15, 10, 5, 5, 17, 15, 5)
				d.DrawImageFrom(img, 15, 15, 5, 5, 20, 17, 5, 5)
			}},
		}}
	})
	sameOps(t, app.Find("slice").Drawing, app.Find("hand").Drawing)
}

func TestNineSliceIndependentAxisStretchModesAndTileFit(t *testing.T) {
	img := sheet.Image
	// 20x20 frame with 5pt margins -> 10x10 middle spans.
	frame := sprite.Frame{Name: "box", X: 0, Y: 0, W: 20, H: 20, Width: 20, Height: 20}
	// Destination: 34x26 -> inner span is 24 wide x 16 high.
	// Horizontal TileFit: round(24 / 10) = 2 tiles of 12pt each (full 10pt source width, no mid-tile clipping).
	// Vertical Tile: ceil(16 / 10) = 2 tiles (10pt full + 6pt cropped).
	ns := sprite.NineSlice{
		Image:             img,
		Frame:             frame,
		Insets:            sprite.Insets{Left: 5, Top: 5, Right: 5, Bottom: 5},
		HorizontalStretch: sprite.StretchModeTileFit,
		VerticalStretch:   sprite.StretchModeTile,
	}

	if sprite.StretchModeStretch.String() != "stretch" || sprite.StretchModeTile.String() != "tile" || sprite.StretchModeTileFit.String() != "tile_fit" {
		t.Fatalf("unexpected StretchMode.String() values")
	}

	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		return core.View{Children: []core.Node{
			core.Canvas{TestID: "slice", Style: core.Style{Width: core.Pt(100), Height: core.Pt(100)}, Draw: func(d *core.Drawing, _ core.Size) {
				ns.Draw(d, 0, 0, 34, 26)
			}},
			core.Canvas{TestID: "hand", Style: core.Style{Width: core.Pt(100), Height: core.Pt(100)}, Draw: func(d *core.Drawing, _ core.Size) {
				// Top row: TL corner, 2 TileFit top edge tiles (12pt each), TR corner.
				d.DrawImageFrom(img, 0, 0, 5, 5, 0, 0, 5, 5)
				d.DrawImageFrom(img, 5, 0, 10, 5, 5, 0, 12, 5)
				d.DrawImageFrom(img, 5, 0, 10, 5, 17, 0, 12, 5)
				d.DrawImageFrom(img, 15, 0, 5, 5, 29, 0, 5, 5)

				// Middle row: Left edge (Tile: 10 + 6), Center (TileFit H x Tile V: 2x2), Right edge (Tile: 10 + 6).
				d.DrawImageFrom(img, 0, 5, 5, 10, 0, 5, 5, 10)
				d.DrawImageFrom(img, 0, 5, 5, 6, 0, 15, 5, 6)

				d.DrawImageFrom(img, 5, 5, 10, 10, 5, 5, 12, 10)
				d.DrawImageFrom(img, 5, 5, 10, 10, 17, 5, 12, 10)
				d.DrawImageFrom(img, 5, 5, 10, 6, 5, 15, 12, 6)
				d.DrawImageFrom(img, 5, 5, 10, 6, 17, 15, 12, 6)

				d.DrawImageFrom(img, 15, 5, 5, 10, 29, 5, 5, 10)
				d.DrawImageFrom(img, 15, 5, 5, 6, 29, 15, 5, 6)

				// Bottom row: BL corner, 2 TileFit bottom edge tiles (12pt each), BR corner.
				d.DrawImageFrom(img, 0, 15, 5, 5, 0, 21, 5, 5)
				d.DrawImageFrom(img, 5, 15, 10, 5, 5, 21, 12, 5)
				d.DrawImageFrom(img, 5, 15, 10, 5, 17, 21, 12, 5)
				d.DrawImageFrom(img, 15, 15, 5, 5, 29, 21, 5, 5)
			}},
		}}
	})
	sameOps(t, app.Find("slice").Drawing, app.Find("hand").Drawing)
}

func TestNineSliceHideCenterAlphaTintBlendAndGuards(t *testing.T) {
	// 12x12 image: red border (3px) and green center (6x6).
	raw := image.NewRGBA(image.Rect(0, 0, 12, 12))
	border := color.RGBA{R: 220, G: 40, B: 40, A: 255}
	center := color.RGBA{R: 40, G: 220, B: 40, A: 255}
	for y := range 12 {
		for x := range 12 {
			if x >= 3 && x < 9 && y >= 3 && y < 9 {
				raw.SetRGBA(x, y, center)
			} else {
				raw.SetRGBA(x, y, border)
			}
		}
	}
	img := core.ImageSource{Pixels: raw, Size: core.Size{Width: 12, Height: 12}}
	frame := sprite.Frame{Name: "frame", X: 0, Y: 0, W: 12, H: 12, Width: 12, Height: 12}

	// HideCenter leaves the interior untouched background.
	nsHide := sprite.NineSlice{
		Image:      img,
		Frame:      frame,
		Insets:     sprite.Insets{Left: 3, Top: 3, Right: 3, Bottom: 3},
		HideCenter: true,
	}
	var dHide core.Drawing
	nsHide.Draw(&dHide, 0, 0, 24, 24)
	if len(gametest.ImageDraws(&dHide)) != 8 {
		t.Fatalf("HideCenter emitted %d draws, want 8", len(gametest.ImageDraws(&dHide)))
	}
	bg := core.RGB(0x0f1419)
	bgRGBA := color.RGBA{R: 0x0f, G: 0x14, B: 0x19, A: 255}
	out, err := softraster.RenderRGBA(&dHide, 24, 24, bg)
	if err != nil {
		t.Fatalf("RenderRGBA: %v", err)
	}
	if got := out.RGBAAt(12, 12); got != bgRGBA {
		t.Fatalf("hidden center pixel (12,12) = %v, want bg %v", got, bgRGBA)
	}
	if got := out.RGBAAt(1, 1); got != border {
		t.Fatalf("corner pixel (1,1) = %v, want border %v", got, border)
	}

	// Alpha, Tint, and Blend propagate to every drawn cell.
	nsStyled := sprite.NineSlice{
		Image:  img,
		Frame:  frame,
		Insets: sprite.Insets{Left: 3, Top: 3, Right: 3, Bottom: 3},
		Alpha:  0.5,
		Tint:   core.RGB(0x80ff80),
		Blend:  core.CompositeMultiply,
	}
	var dStyled core.Drawing
	nsStyled.Draw(&dStyled, 0, 0, 20, 20)
	draws := gametest.ImageDraws(&dStyled)
	if len(draws) != 9 {
		t.Fatalf("styled nine-slice emitted %d draws, want 9", len(draws))
	}
	for i, dr := range draws {
		if dr.Tint != nsStyled.Tint || dr.Composite != core.CompositeMultiply || !(math.Abs(float64(dr.Alpha-0.5)) <= 1e-4) {
			t.Fatalf("cell %d state = (alpha=%v, tint=%#x, blend=%v), want (0.5, %#x, multiply)", i, dr.Alpha, dr.Tint, dr.Composite, nsStyled.Tint)
		}
	}

	// Explicit SetAlpha(0) hides the nine-slice, whereas unset zero Alpha draws at 1.0.
	nsZero := sprite.NineSlice{Image: img, Frame: frame}
	if nsZero.EffectiveAlpha() != 1 {
		t.Fatalf("zero-value EffectiveAlpha = %v, want 1", nsZero.EffectiveAlpha())
	}
	nsZero.SetAlpha(0)
	if nsZero.EffectiveAlpha() != 0 {
		t.Fatalf("SetAlpha(0) EffectiveAlpha = %v, want 0", nsZero.EffectiveAlpha())
	}
	var dZero core.Drawing
	nsZero.Draw(&dZero, 0, 0, 20, 20)
	if len(dZero.Ops) != 0 {
		t.Fatalf("SetAlpha(0) emitted %d ops, want 0", len(dZero.Ops))
	}

	// NaN/Inf/transparent tint/nil/huge tile count guards never hang or draw garbage.
	nan := float32(math.NaN())
	for _, tc := range []struct {
		name string
		fn   func(*core.Drawing)
	}{
		{"nan_x", func(d *core.Drawing) { nsHide.Draw(d, nan, 0, 20, 20) }},
		{"nan_insets", func(d *core.Drawing) {
			bad := nsHide
			bad.Insets.Left = nan
			bad.Draw(d, 0, 0, 20, 20)
		}},
		{"nan_alpha", func(d *core.Drawing) {
			bad := nsHide
			bad.Alpha = nan
			bad.Draw(d, 0, 0, 20, 20)
		}},
		{"transparent_tint", func(d *core.Drawing) {
			bad := nsHide
			bad.Tint = core.RGBA(0xff0000, 0)
			bad.Draw(d, 0, 0, 20, 20)
		}},
		{"nil_receiver", func(d *core.Drawing) {
			var nilNS *sprite.NineSlice
			nilNS.Draw(d, 0, 0, 20, 20)
		}},
	} {
		var dg core.Drawing
		tc.fn(&dg)
		if len(dg.Ops) != 0 {
			t.Errorf("%s emitted %d ops, want 0", tc.name, len(dg.Ops))
		}
	}

	// Huge tile count stays capped cleanly.
	nsHuge := sprite.NineSlice{
		Image:             img,
		Frame:             sprite.Frame{X: 0, Y: 0, W: 3, H: 3, Width: 3, Height: 3},
		Insets:            sprite.Insets{Left: 1, Top: 1, Right: 1, Bottom: 1},
		HorizontalStretch: sprite.StretchModeTile,
		VerticalStretch:   sprite.StretchModeTile,
	}
	var dHuge core.Drawing
	nsHuge.Draw(&dHuge, 0, 0, 1e6, 1e6)
	if n := len(gametest.ImageDraws(&dHuge)); n > 4+4*4096+1<<16 {
		t.Fatalf("huge nine-slice emitted %d draws, expected <= %d", n, 4+4*4096+1<<16)
	}
}

func TestNineSliceTiledCenterFillsFullScreenPanel(t *testing.T) {
	src := core.ImageSource{Pixels: image.NewRGBA(image.Rect(0, 0, 24, 24)), Size: core.Size{Width: 24, Height: 24}}
	ns := sprite.NineSlice{
		Image:      src,
		Frame:      sprite.Frame{W: 24, H: 24, Width: 24, Height: 24},
		Insets:     sprite.Insets{Left: 4, Top: 4, Right: 4, Bottom: 4},
		TileCenter: true,
	}
	var d core.Drawing
	ns.Draw(&d, 0, 0, 1920, 1080)
	var center []gametest.ImageDraw
	for _, dr := range gametest.ImageDraws(&d) {
		if dr.SX == 4 && dr.SY == 4 {
			center = append(center, dr)
		}
	}
	// The 16x16 center tile repeats across 1912x1072: 120 columns by 67 rows.
	if len(center) != 120*67 {
		t.Fatalf("center drew %d tiles, want %d", len(center), 120*67)
	}
	minX, minY, maxX, maxY, area := drawCoverage(center)
	if minX != 4 || minY != 4 || maxX != 1916 || maxY != 1076 {
		t.Fatalf("center tiles cover [%v,%v]x[%v,%v], want [4,1916]x[4,1076]", minX, maxX, minY, maxY)
	}
	if want := 1912.0 * 1072.0; !(math.Abs(area-want) <= 1e-3*want) {
		t.Fatalf("center tiles cover area %v, want %v", area, want)
	}
}

func TestNineSliceTileFitSmallAndFractionalAndTileCenterInteraction(t *testing.T) {
	img := sheet.Image
	// 20x20 frame with 5pt insets -> 10x10 middle span.
	frame := sprite.Frame{Name: "box", X: 0, Y: 0, W: 20, H: 20, Width: 20, Height: 20}

	// StretchModeTileFit with dst < src (count == 1) and fractional ratios (round(dst/src)).
	for _, tc := range []struct {
		innerW   float32
		wantCols int
	}{
		{4, 1},  // dst < src -> max(1, round(0.4)) = 1
		{14, 1}, // round(1.4) = 1
		{15, 2}, // round(1.5) = 2
		{24, 2}, // round(2.4) = 2
		{26, 3}, // round(2.6) = 3
	} {
		ns := sprite.NineSlice{
			Image:             img,
			Frame:             frame,
			Insets:            sprite.Insets{Left: 5, Top: 5, Right: 5, Bottom: 5},
			HorizontalStretch: sprite.StretchModeTileFit,
		}
		var d core.Drawing
		ns.Draw(&d, 0, 0, 10+tc.innerW, 20)
		// 4 corners + 2 vertical edges (1 each) + 3 middle-col cells (top, center, bottom) * wantCols.
		wantDraws := 6 + 3*tc.wantCols
		if got := len(gametest.ImageDraws(&d)); got != wantDraws {
			t.Errorf("innerW=%v: got %d draws, want %d (cols=%d)", tc.innerW, got, wantDraws, tc.wantCols)
		}
	}

	// TileCenter: true combined with HorizontalStretch: StretchModeTileFit:
	// - Top & bottom edges use TileFit horizontally (2 cols across 24pt).
	// - Left & right edges stay Stretch vertically (1 row across 16pt).
	// - Center upgrades VerticalStretch to Tile (2 rows: 10 + 6) while keeping HorizontalStretch TileFit (2 cols: 12 + 12).
	nsMix := sprite.NineSlice{
		Image:             img,
		Frame:             frame,
		Insets:            sprite.Insets{Left: 5, Top: 5, Right: 5, Bottom: 5},
		HorizontalStretch: sprite.StretchModeTileFit,
		TileCenter:        true,
	}
	var dMix core.Drawing
	nsMix.Draw(&dMix, 0, 0, 34, 26) // inner 24x16
	// 4 corners + 2 top + 2 bottom + 1 left + 1 right + 4 center (2x2) = 14 draws.
	if got := len(gametest.ImageDraws(&dMix)); got != 14 {
		t.Fatalf("TileCenter + HorizontalStretch=TileFit draws = %d, want 14", got)
	}
}

func TestNineSliceRestoresCanvasStateAndHandlesExtremeInsetOverflow(t *testing.T) {
	img := sheet.Image
	frame := sprite.Frame{Name: "box", X: 0, Y: 0, W: 20, H: 20, Width: 20, Height: 20}

	// Blend + Alpha must restore canvas state for subsequent draw ops.
	ns := sprite.NineSlice{
		Image:  img,
		Frame:  frame,
		Insets: sprite.Insets{Left: 4, Top: 4, Right: 4, Bottom: 4},
		Alpha:  0.4,
		Blend:  core.CompositeMultiply,
	}
	var d core.Drawing
	ns.Draw(&d, 0, 0, 20, 20)
	d.DrawImageFrom(img, 0, 0, 10, 10, 30, 30, 10, 10)
	draws := gametest.ImageDraws(&d)
	last := draws[len(draws)-1]
	if last.Alpha != 1 || last.Composite != core.CompositeSourceOver {
		t.Fatalf("canvas state leaked after NineSlice.Draw: alpha=%v blend=%v", last.Alpha, last.Composite)
	}

	// Extreme Insets where float32 Left+Right would overflow to +Inf must still downscale proportionally in float64.
	huge := float32(math.MaxFloat32 * 0.75)
	nsHuge := sprite.NineSlice{
		Image:  img,
		Frame:  frame,
		Insets: sprite.Insets{Left: huge, Top: huge, Right: huge, Bottom: huge},
	}
	var dOver core.Drawing
	nsHuge.Draw(&dOver, 0, 0, 10, 10)
	overDraws := gametest.ImageDraws(&dOver)
	if len(overDraws) != 4 {
		t.Fatalf("extreme inset overflow emitted %d corner draws, want 4", len(overDraws))
	}
	for i, dr := range overDraws {
		if math.IsNaN(float64(dr.SW)) || math.IsInf(float64(dr.SW), 0) || !(math.Abs(float64(dr.SW-10)) <= 1e-3) {
			t.Fatalf("corner %d SW=%v, want 10", i, dr.SW)
		}
	}
}

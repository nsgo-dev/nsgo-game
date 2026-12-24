package gametest_test

import (
	"image"
	"image/color"
	"math"
	"reflect"
	"runtime"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/gametest"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

func TestImageDrawsReadsDrawImageAndDrawAtlasAlike(t *testing.T) {
	img := core.ImageSource{URI: "asset:sheet.png"}
	tile := core.Bounds{Origin: core.Point{X: 16}, Size: core.Size{Width: 8, Height: 10}}

	var each core.Drawing
	each.Translate(5, 5)
	each.DrawImageFrom(img, 16, 0, 8, 10, 20, 30, 16, 20)
	each.Save().SetAlpha(0.5).SetComposite(core.CompositeLighter).Transform(0, 1, -1, 0, 100, 0).DrawImageFrom(img, 16, 0, 8, 10, 0, 0, 8, 10).Restore()

	var atlas core.Drawing
	atlas.Translate(5, 5)
	atlas.DrawAtlas(img, []core.AtlasSprite{{Rect: tile, Transform: core.AtlasTransform{A: 2, D: 2, TX: 20, TY: 30}}})
	atlas.Save().SetAlpha(1).SetComposite(core.CompositeLighter).DrawAtlas(img, []core.AtlasSprite{{Rect: tile, Transform: core.AtlasTransform{B: 1, C: -1, TX: 100}, Color: core.RGBA(0xffffff, 0.5)}}).Restore()

	gametest.AssertSameImages(t, &atlas, &each)

	got := gametest.ImageDraws(&atlas)
	want := []gametest.ImageDraw{
		{Image: img, SX: 16, SW: 8, SH: 10, Corners: [4]core.Point{{X: 25, Y: 35}, {X: 41, Y: 35}, {X: 41, Y: 55}, {X: 25, Y: 55}}, Alpha: 1},
		{Image: img, SX: 16, SW: 8, SH: 10, Corners: [4]core.Point{{X: 105, Y: 5}, {X: 105, Y: 13}, {X: 95, Y: 13}, {X: 95, Y: 5}}, Alpha: 128.0 / 255, Composite: core.CompositeLighter},
	}
	if len(got) != len(want) {
		t.Fatalf("%d image draws, want %d: %+v", len(got), len(want), got)
	}
	for i := range want {
		g, w := got[i], want[i]
		for j := range w.Corners {
			if !(math.Abs(float64(g.Corners[j].X-w.Corners[j].X)) <= 1e-4) || !(math.Abs(float64(g.Corners[j].Y-w.Corners[j].Y)) <= 1e-4) {
				t.Fatalf("image draw %d is %+v, want %+v", i, g, w)
			}
		}
		g.Corners = w.Corners
		if !reflect.DeepEqual(g, w) {
			t.Fatalf("image draw %d is %+v, want %+v", i, g, w)
		}
	}
}

func TestRenderOpsDrawsAnAtlasAsItsSeparateImages(t *testing.T) {
	sheet := image.NewRGBA(image.Rect(0, 0, 16, 8))
	for y := range 8 {
		for x := range 16 {
			sheet.SetRGBA(x, y, color.RGBA{R: uint8(x * 16), G: uint8(y * 32), B: 200, A: 255})
		}
	}
	src := core.ImageSource{Pixels: sheet, Version: 1}
	left := core.Bounds{Size: core.Size{Width: 8, Height: 8}}
	right := core.Bounds{Origin: core.Point{X: 8}, Size: core.Size{Width: 8, Height: 8}}

	var each core.Drawing
	each.DrawImageFrom(src, 0, 0, 8, 8, 2, 2, 8, 8)
	each.DrawImageFrom(src, 8, 0, 8, 8, 12, 2, 16, 16)
	each.Save().SetAlpha(0.5).Transform(0, 1, -1, 0, 40, 4).DrawImageFrom(src, 0, 0, 8, 8, 0, 0, 8, 8).Restore()

	var atlas core.Drawing
	atlas.DrawAtlas(src, []core.AtlasSprite{
		{Rect: left, Transform: core.AtlasTransform{A: 1, D: 1, TX: 2, TY: 2}},
		{Rect: right, Transform: core.AtlasTransform{A: 2, D: 2, TX: 12, TY: 2}},
		{Rect: left, Transform: core.AtlasTransform{B: 1, C: -1, TX: 40, TY: 4}, Color: core.RGBA(0xffffff, 0.5)},
	})

	got, want := gametest.RenderOps(48, 24, &atlas), gametest.RenderOps(48, 24, &each)
	if _, n := gametest.DiffImage(got, want); n != 0 {
		t.Fatalf("%d pixels differ between DrawAtlas and separate DrawImageFrom calls", n)
	}
	if got.RGBAAt(3, 3).A == 0 {
		t.Fatal("DrawAtlas drew nothing at its first tile")
	}
}

func TestImageDrawsSizesANaturalSizeImageAndReadsTintSamplingAndClip(t *testing.T) {
	pixels := core.ImageSource{Pixels: image.NewRGBA(image.Rect(0, 0, 16, 8)), Version: 1}
	sized := core.ImageSource{URI: "asset:icon.png", Size: core.Size{Width: 10, Height: 4}}
	red := core.Color(0xff0000ff)

	var d core.Drawing
	d.DrawImage(pixels, 5, 6)
	d.DrawImage(sized, 1, 2)
	d.Save().BeginPath().Rect(0, 0, 10, 10).Clip().SetImageSmoothing(false).DrawTintedImage(sized, red, 0, 0).Restore()
	d.DrawImageFrom(pixels, 0, 0, 4, 4, 0, 0, 4, 4)

	got := gametest.ImageDraws(&d)
	if len(got) != 4 {
		t.Fatalf("%d image draws, want 4: %+v", len(got), got)
	}
	if want := [4]core.Point{{X: 5, Y: 6}, {X: 21, Y: 6}, {X: 21, Y: 14}, {X: 5, Y: 14}}; got[0].Corners != want {
		t.Fatalf("an image of pixels at its natural size lands at %v, want %v", got[0].Corners, want)
	}
	if want := [4]core.Point{{X: 1, Y: 2}, {X: 11, Y: 2}, {X: 11, Y: 6}, {X: 1, Y: 6}}; got[1].Corners != want {
		t.Fatalf("an image with a Size at its natural size lands at %v, want %v", got[1].Corners, want)
	}
	tinted := got[2]
	if !tinted.Tinted || tinted.Tint != red || tinted.Sampling == got[1].Sampling {
		t.Fatalf("tinted, unsmoothed image is %+v, want tinted %v and a sampling other than %v", tinted, red, got[1].Sampling)
	}
	if len(tinted.Clip) != 2 || tinted.Clip[0].Op.Kind != core.DrawRect || tinted.Clip[1].Op.Kind != core.DrawClip {
		t.Fatalf("clip is %+v, want the rectangle and the Clip", tinted.Clip)
	}
	if len(got[3].Clip) != 0 {
		t.Fatalf("the image after Restore is still clipped: %+v", got[3].Clip)
	}
}

// fatalRecorder is a testing.TB whose Fatalf notes the failure and stops the goroutine, as testing.T's does.
type fatalRecorder struct {
	testing.TB
	failed bool
}

func (r *fatalRecorder) Helper() {}

func (r *fatalRecorder) Fatalf(string, ...any) {
	r.failed = true
	runtime.Goexit()
}

// assertFails reports whether AssertSameImages fails got against want.
func assertFails(got, want *core.Drawing) bool {
	r := &fatalRecorder{}
	done := make(chan struct{})
	go func() {
		defer close(done)
		gametest.AssertSameImages(r, got, want)
	}()
	<-done
	return r.failed
}

func TestAssertSameImagesTellsDrawsApart(t *testing.T) {
	img := core.ImageSource{URI: "asset:icon.png", Size: core.Size{Width: 10, Height: 4}}
	draw := func(f func(d *core.Drawing)) *core.Drawing {
		var d core.Drawing
		f(&d)
		return &d
	}
	plain := draw(func(d *core.Drawing) { d.DrawImage(img, 1, 2) })
	if assertFails(draw(func(d *core.Drawing) { d.DrawImageIn(img, 1, 2, 10, 4) }), plain) {
		t.Fatal("a natural-size DrawImage differs from a DrawImageIn of the same size")
	}
	for name, d := range map[string]*core.Drawing{
		"another size": draw(func(d *core.Drawing) { d.DrawImageIn(img, 1, 2, 20, 4) }),
		"a tint":       draw(func(d *core.Drawing) { d.DrawTintedImage(img, core.Color(0xff0000ff), 1, 2) }),
		"sampling":     draw(func(d *core.Drawing) { d.SetImageSmoothing(false).DrawImage(img, 1, 2) }),
		"a clip":       draw(func(d *core.Drawing) { d.BeginPath().Rect(0, 0, 4, 4).Clip().DrawImage(img, 1, 2) }),
	} {
		if !assertFails(d, plain) {
			t.Errorf("AssertSameImages missed %s", name)
		}
	}
}

func TestRenderOpsOffscreenImage(t *testing.T) {
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		off1x := cx.NewOffscreenImage(core.Size{Width: 16, Height: 8}, 1, func(d *core.Drawing) {
			d.SetFillColor(core.RGB(0xff0000)).FillRect(0, 0, 8, 8)
			d.SetFillColor(core.RGB(0x00ff00)).FillRect(8, 0, 8, 8)
		})
		off2x := cx.NewOffscreenImage(core.Size{Width: 16, Height: 8}, 2, func(d *core.Drawing) {
			d.SetFillColor(core.RGB(0x0000ff)).FillRect(0, 0, 8, 8)
			d.SetFillColor(core.RGB(0xffff00)).FillRect(8, 0, 8, 8)
		})
		return core.Canvas{
			TestID: "offscreen",
			Style:  core.Style{Width: core.Pt(32), Height: core.Pt(16)},
			Draw: func(d *core.Drawing, _ core.Size) {
				d.DrawImage(off1x.Source(), 0, 0)
				d.DrawAtlas(off2x.Source(),
					[]core.AtlasSprite{
						{Rect: core.Bounds{Origin: core.Point{X: 0, Y: 0}, Size: core.Size{Width: 8, Height: 8}}, Transform: core.AtlasTransform{A: 1, D: 1, TX: 0, TY: 8}},
						{Rect: core.Bounds{Origin: core.Point{X: 8, Y: 0}, Size: core.Size{Width: 8, Height: 8}}, Transform: core.AtlasTransform{A: 1, D: 1, TX: 8, TY: 8}},
					},
				)
			},
		}
	})

	img := gametest.RenderOps(32, 16, app.Find("offscreen").Drawing)
	if got := img.RGBAAt(2, 2); got != (color.RGBA{R: 255, G: 0, B: 0, A: 255}) {
		t.Fatalf("off1x left pixel = %v, want red", got)
	}
	if got := img.RGBAAt(10, 2); got != (color.RGBA{R: 0, G: 255, B: 0, A: 255}) {
		t.Fatalf("off1x right pixel = %v, want green", got)
	}
	if got := img.RGBAAt(2, 10); got != (color.RGBA{R: 0, G: 0, B: 255, A: 255}) {
		t.Fatalf("off2x DrawAtlas left pixel = %v, want blue", got)
	}
	if got := img.RGBAAt(10, 10); got != (color.RGBA{R: 255, G: 255, B: 0, A: 255}) {
		t.Fatalf("off2x DrawAtlas right pixel = %v, want yellow", got)
	}
}

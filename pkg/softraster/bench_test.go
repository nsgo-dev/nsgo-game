package softraster_test

import (
	"image"
	"image/color"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/softraster"
	"github.com/nsgo-dev/nsgo/core"
)

func buildBenchImageRGBA(w, h int) *image.RGBA {
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		for x := range w {
			a := uint8(255)
			if (x+y)%5 == 0 {
				a = 180
			}
			img.SetRGBA(x, y, color.RGBA{
				R: uint8((x * 7) & 0xff),
				G: uint8((y * 11) & 0xff),
				B: uint8(((x + y) * 5) & 0xff),
				A: a,
			})
		}
	}
	return img
}

func BenchmarkRenderOpsRectsAndSprites(b *testing.B) {
	tex := buildBenchImageRGBA(64, 64)
	src := core.ImageSource{Pixels: tex, Size: core.Size{Width: 64, Height: 64}}
	var d core.Drawing
	for i := range 16 {
		x := float32((i % 4) * 60)
		y := float32((i / 4) * 40)
		d.SetFillColor(core.RGBA(0x336699, 1)).FillRect(x, y, 56, 36)
		d.SetFillColor(core.RGBA(0xff8844, 0.5)).FillRect(x+4, y+4, 48, 28)
		d.DrawImageIn(src, x+8, y+6, 32, 24)
	}
	opt := softraster.Options{Background: color.RGBA{R: 16, G: 20, B: 32, A: 255}}

	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		img := softraster.RenderOps(256, 180, &d, opt)
		if img == nil {
			b.Fatal("nil image")
		}
	}
}

func BenchmarkRenderOpsVerticesMesh(b *testing.B) {
	tex := buildBenchImageRGBA(64, 64)
	src := core.ImageSource{Pixels: tex, Size: core.Size{Width: 64, Height: 64}}
	verts := []core.CanvasVertex{
		{Position: core.Point{X: 10, Y: 10}, TexCoord: core.Point{X: 0, Y: 0}, Color: core.RGB(0xffffff)},
		{Position: core.Point{X: 240, Y: 20}, TexCoord: core.Point{X: 64, Y: 0}, Color: core.RGB(0xffffff)},
		{Position: core.Point{X: 230, Y: 160}, TexCoord: core.Point{X: 64, Y: 64}, Color: core.RGB(0xffffff)},
		{Position: core.Point{X: 10, Y: 10}, TexCoord: core.Point{X: 0, Y: 0}, Color: core.RGB(0xffffff)},
		{Position: core.Point{X: 230, Y: 160}, TexCoord: core.Point{X: 64, Y: 64}, Color: core.RGB(0xffffff)},
		{Position: core.Point{X: 20, Y: 170}, TexCoord: core.Point{X: 0, Y: 64}, Color: core.RGB(0xffffff)},
	}
	var d core.Drawing
	d.DrawVertices(src, verts)
	opt := softraster.Options{Background: color.RGBA{R: 16, G: 20, B: 32, A: 255}}

	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		img := softraster.RenderOps(256, 180, &d, opt)
		if img == nil {
			b.Fatal("nil image")
		}
	}
}

func BenchmarkRasterizeRectsAndSprites(b *testing.B) {
	tex := buildBenchImageRGBA(64, 64)
	src := core.ImageSource{Pixels: tex, Size: core.Size{Width: 64, Height: 64}}
	var d core.Drawing
	for i := range 16 {
		x := float32((i % 4) * 60)
		y := float32((i / 4) * 40)
		d.SetFillColor(core.RGBA(0x336699, 1)).FillRect(x, y, 56, 36)
		d.DrawImageIn(src, x+8, y+6, 32, 24)
	}

	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		img, _ := softraster.Rasterize(&d, 256, 180, core.RGB(0x101420))
		if img == nil {
			b.Fatal("nil image")
		}
	}
}

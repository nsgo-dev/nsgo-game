package scene_test

import (
	"image"
	"image/color"
	"math"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/scene"
	"github.com/nsgo-dev/nsgo-game/pkg/softraster"
	"github.com/nsgo-dev/nsgo-game/pkg/sprite"
	"github.com/nsgo-dev/nsgo/core"
)

func TestLayerMaskAndBlend(t *testing.T) {
	t.Run("Layer.Mask geometric and hit testing", func(t *testing.T) {
		s := scene.NewScene(nil)
		layer := scene.NewLayer("hud", scene.SpaceScreen, 0)
		mask := sprite.CircleMask(20, 20, 10)
		layer.Mask = &mask

		dr := scene.NewDrawable(func(d *core.Drawing) {
			d.SetFillColor(core.RGB(0xff0000)).FillRect(0, 0, 40, 40)
		})
		dr.Hit = scene.RectHit(core.Bounds{Size: core.Size{Width: 40, Height: 40}})
		layer.AddDrawable(dr)
		s.AddLayer(layer)

		var d core.Drawing
		s.Draw(&d)
		img := softraster.RenderOps(40, 40, &d, softraster.Options{})
		if got := img.RGBAAt(20, 20); got != (color.RGBA{R: 255, A: 255}) {
			t.Errorf("inside layer mask (20,20) = %v, want red", got)
		}
		if got := img.RGBAAt(2, 2); got != (color.RGBA{}) {
			t.Errorf("outside layer mask (2,2) = %v, want transparent", got)
		}

		// HitTest respects Layer.Mask!
		if hit, ok := s.HitTest(core.Point{X: 20, Y: 20}); !ok || hit.Drawable != dr {
			t.Errorf("HitTest inside layer mask = (%v, %v), want hit on dr", hit, ok)
		}
		if hit, ok := s.HitTest(core.Point{X: 2, Y: 2}); ok {
			t.Errorf("HitTest outside layer mask = %v, want miss", hit)
		}

		// Inverted mask punches hole in both drawing and HitTest!
		inv := sprite.InvertMask(mask)
		layer.Mask = &inv
		var dInv core.Drawing
		s.Draw(&dInv)
		imgInv := softraster.RenderOps(40, 40, &dInv, softraster.Options{})
		if got := imgInv.RGBAAt(20, 20); got != (color.RGBA{}) {
			t.Errorf("inside inverted layer mask (20,20) = %v, want transparent", got)
		}
		if got := imgInv.RGBAAt(2, 2); got != (color.RGBA{R: 255, A: 255}) {
			t.Errorf("outside inverted layer mask (2,2) = %v, want red", got)
		}
		if _, ok := s.HitTest(core.Point{X: 20, Y: 20}); ok {
			t.Error("HitTest inside inverted hole = hit, want miss")
		}
		if hit, ok := s.HitTest(core.Point{X: 2, Y: 2}); !ok || hit.Drawable != dr {
			t.Errorf("HitTest outside inverted hole = (%v, %v), want hit", hit, ok)
		}
	})

	t.Run("Layer.Mask AlphaMask", func(t *testing.T) {
		grad := image.NewRGBA(image.Rect(0, 0, 40, 40))
		for y := range 40 {
			for x := range 40 {
				a := uint8(math.Round(float64(x) / 39.0 * 255))
				grad.SetRGBA(x, y, color.RGBA{R: a, G: a, B: a, A: a})
			}
		}
		mask := sprite.AlphaMask(core.ImageSource{
			Pixels: grad,
			Size:   core.Size{Width: 40, Height: 40},
		}, core.Bounds{Size: core.Size{Width: 40, Height: 40}})

		s := scene.NewScene(nil)
		layer := scene.NewLayer("fx", scene.SpaceScreen, 0)
		layer.Mask = &mask
		layer.AddDrawable(scene.NewDrawable(func(d *core.Drawing) {
			d.SetFillColor(core.RGB(0x00ff00)).FillRect(0, 0, 40, 40)
		}))
		s.AddLayer(layer)

		var d core.Drawing
		s.Draw(&d)
		img := softraster.RenderOps(40, 40, &d, softraster.Options{})
		if got := img.RGBAAt(0, 20); got.A != 0 {
			t.Errorf("left edge alpha = %d, want 0", got.A)
		}
		mid := img.RGBAAt(20, 20)
		if mid.G < 110 || mid.G > 150 || mid.A < 110 || mid.A > 150 {
			t.Errorf("middle feathered pixel = %v, want ~50%% green", mid)
		}
		if got := img.RGBAAt(39, 20); got != (color.RGBA{G: 255, A: 255}) {
			t.Errorf("right edge = %v, want opaque green", got)
		}
	})

	t.Run("Layer.Blend without Isolate and with Isolate", func(t *testing.T) {
		for _, isolate := range []bool{false, true} {
			s := scene.NewScene(nil)
			bg := scene.NewLayer("bg", scene.SpaceScreen, 0)
			bg.AddDrawable(scene.NewDrawable(func(d *core.Drawing) {
				d.SetFillColor(core.RGB(0xff8040)).FillRect(0, 0, 32, 32)
			}))
			fg := scene.NewLayer("fg", scene.SpaceScreen, 1)
			fg.Blend = core.CompositeMultiply
			fg.Isolate = isolate
			fg.AddDrawable(scene.NewDrawable(func(d *core.Drawing) {
				d.SetFillColor(core.RGB(0x80ff00)).FillRect(8, 8, 16, 16)
			}))
			s.AddLayer(bg)
			s.AddLayer(fg)

			var d core.Drawing
			s.Draw(&d)
			img := softraster.RenderOps(32, 32, &d, softraster.Options{})

			// Inside fg (16, 16): Multiply(#ff8040, #80ff00) = ~(#80, #80, #00)
			got := img.RGBAAt(16, 16)
			if got.R < 126 || got.R > 130 || got.G < 126 || got.G > 130 || got.B != 0 || got.A != 255 {
				t.Errorf("isolate=%v multiply pixel = %v, want ~{128 128 0 255}", isolate, got)
			}
			// Outside fg (2, 2): untouched background #ff8040
			if out := img.RGBAAt(2, 2); out != (color.RGBA{R: 255, G: 128, B: 64, A: 255}) {
				t.Errorf("isolate=%v background pixel = %v, want #ff8040", isolate, out)
			}
		}
	})

	t.Run("Layer.CacheAsTexture + Layer.Blend + AlphaMask preserves outer blend", func(t *testing.T) {
		maskImg := image.NewRGBA(image.Rect(0, 0, 20, 20))
		for y := range 20 {
			for x := range 20 {
				maskImg.SetRGBA(x, y, color.RGBA{R: 255, G: 255, B: 255, A: 255})
			}
		}
		alphaMask := sprite.AlphaMask(
			core.ImageSource{Pixels: maskImg, Size: core.Size{Width: 20, Height: 20}},
			core.Bounds{Origin: core.Point{X: 10, Y: 10}, Size: core.Size{Width: 20, Height: 20}},
		)

		s := scene.NewScene(nil)
		bg := scene.NewLayer("bg", scene.SpaceScreen, 0)
		bg.AddDrawable(scene.NewDrawable(func(d *core.Drawing) {
			d.SetFillColor(core.RGB(0x0000ff)).FillRect(0, 0, 40, 40)
		}))
		s.AddLayer(bg)

		fg := scene.NewLayer("fg", scene.SpaceScreen, 10)
		fg.CacheAsTexture = true
		fg.Blend = core.CompositeLighter
		fg.Mask = &alphaMask
		fg.AddDrawable(scene.NewDrawable(func(d *core.Drawing) {
			d.SetFillColor(core.RGB(0xff0000)).FillRect(0, 0, 40, 40)
		}))
		s.AddLayer(fg)

		var d core.Drawing
		s.Draw(&d)
		img := softraster.RenderOps(40, 40, &d, softraster.Options{})

		// Inside AlphaMask (20, 20): red Lighter over blue = magenta.
		if got := img.RGBAAt(20, 20); got != (color.RGBA{R: 255, B: 255, A: 255}) {
			t.Errorf("cached+blended+masked (20,20) = %v, want magenta", got)
		}
		// Outside AlphaMask (2, 2): untouched blue background.
		if got := img.RGBAAt(2, 2); got != (color.RGBA{B: 255, A: 255}) {
			t.Errorf("outside cached+blended+masked (2,2) = %v, want blue", got)
		}
	})
}

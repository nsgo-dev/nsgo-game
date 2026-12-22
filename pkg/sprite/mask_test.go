package sprite_test

import (
	"image"
	"image/color"
	"math"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/math2d"
	"github.com/nsgo-dev/nsgo-game/pkg/softraster"
	"github.com/nsgo-dev/nsgo-game/pkg/sprite"
	"github.com/nsgo-dev/nsgo/core"
)

func solidImageSource(w, h int, c color.RGBA) core.ImageSource {
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		for x := range w {
			img.SetRGBA(x, y, c)
		}
	}
	return core.ImageSource{
		Pixels: img,
		Size:   core.Size{Width: core.Points(w), Height: core.Points(h)},
	}
}

func horizontalAlphaGradient(w, h int) core.ImageSource {
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		for x := range w {
			a := uint8(math.Round(float64(x) / float64(max(1, w-1)) * 255))
			img.SetRGBA(x, y, color.RGBA{R: a, G: a, B: a, A: a})
		}
	}
	return core.ImageSource{
		Pixels: img,
		Size:   core.Size{Width: core.Points(w), Height: core.Points(h)},
	}
}

func absDiff8(a, b uint8) uint8 {
	if a > b {
		return a - b
	}
	return b - a
}

func TestAlphaMaskFeatherAndInverseCutout(t *testing.T) {
	redAtlas := &sprite.Atlas{
		Image: solidImageSource(40, 40, color.RGBA{R: 255, G: 0, B: 0, A: 255}),
		Frames: map[string]sprite.Frame{
			"box": {W: 40, H: 40, Width: 40, Height: 40},
		},
	}

	// Soft horizontal alpha gradient: x=0 -> alpha 0, x=19 -> alpha ~50%, x=39 -> alpha 100%.
	gradSrc := horizontalAlphaGradient(40, 40)
	mask := sprite.AlphaMask(gradSrc, core.Bounds{Size: core.Size{Width: 40, Height: 40}})

	t.Run("normal soft alpha feather", func(t *testing.T) {
		sp := sprite.NewSprite(redAtlas.Frames["box"])
		sp.Mask = &mask
		batch := &sprite.Batch{Atlas: redAtlas, Sprites: []*sprite.Sprite{&sp}}

		var d core.Drawing
		batch.Draw(&d)
		img := softraster.RenderOps(40, 40, &d, softraster.Options{})

		// Left edge: transparent
		if got := img.RGBAAt(0, 20); got.A != 0 {
			t.Errorf("left edge alpha = %d, want 0 (pixel %v)", got.A, got)
		}
		// Middle: feathered ~50% red (premultiplied ~128, 0, 0, 128)
		mid := img.RGBAAt(20, 20)
		if absDiff8(mid.R, 131) > 8 || mid.G != 0 || mid.B != 0 || absDiff8(mid.A, 131) > 8 {
			t.Errorf("middle pixel = %v, want feathered ~50%% red", mid)
		}
		// Right edge: opaque red
		if got := img.RGBAAt(39, 20); got != (color.RGBA{R: 255, A: 255}) {
			t.Errorf("right edge pixel = %v, want opaque red", got)
		}
	})

	t.Run("inverse alpha mask punches soft hole and preserves outside", func(t *testing.T) {
		// Place an opaque 20x20 center alpha mask inside a 40x40 red sprite.
		holeGrad := horizontalAlphaGradient(20, 20)
		inv := sprite.InvertMask(sprite.AlphaMask(holeGrad, core.Bounds{
			Origin: core.Point{X: 10, Y: 10},
			Size:   core.Size{Width: 20, Height: 20},
		}))

		sp := sprite.NewSprite(redAtlas.Frames["box"])
		sp.Mask = &inv
		batch := &sprite.Batch{Atlas: redAtlas, Sprites: []*sprite.Sprite{&sp}}

		var d core.Drawing
		// Draw blue background underneath so punched hole shows blue through!
		d.SetFillColor(core.RGB(0x0000ff)).FillRect(0, 0, 40, 40)
		batch.Draw(&d)
		img := softraster.RenderOps(40, 40, &d, softraster.Options{})

		// Outside the cutout rect (2, 2): untouched opaque red!
		if got := img.RGBAAt(2, 2); got != (color.RGBA{R: 255, A: 255}) {
			t.Errorf("outside cutout (2,2) = %v, want opaque red", got)
		}
		// Left edge of cutout (10, 20): gradient alpha is 0 -> untouched opaque red!
		if got := img.RGBAAt(10, 20); got != (color.RGBA{R: 255, A: 255}) {
			t.Errorf("cutout alpha=0 edge (10,20) = %v, want opaque red", got)
		}
		// Right edge of cutout (29, 20): gradient alpha is 255 -> punched clean -> blue background!
		if got := img.RGBAAt(29, 20); got != (color.RGBA{B: 255, A: 255}) {
			t.Errorf("cutout alpha=255 edge (29,20) = %v, want blue background", got)
		}
		// Middle of cutout (20, 20): ~50% red over blue -> purple (~120..135 R and B)!
		mid := img.RGBAAt(20, 20)
		if mid.R < 90 || mid.R > 165 || mid.B < 90 || mid.B > 165 || mid.A != 255 {
			t.Errorf("cutout mid (20,20) = %v, want feathered red/blue blend", mid)
		}
	})

	t.Run("AlphaMask Contains pixel sampling", func(t *testing.T) {
		if mask.Contains(math2d.Vec2{X: 0.2, Y: 20}) {
			t.Error("expected transparent pixel x=0 to be outside AlphaMask")
		}
		if !mask.Contains(math2d.Vec2{X: 39.2, Y: 20}) {
			t.Error("expected opaque pixel x=39 to be inside AlphaMask")
		}
		inv := sprite.InvertMask(mask)
		if !inv.Contains(math2d.Vec2{X: 0.2, Y: 20}) {
			t.Error("expected transparent pixel x=0 to be inside inverted AlphaMask")
		}
		if inv.Contains(math2d.Vec2{X: 39.2, Y: 20}) {
			t.Error("expected opaque pixel x=39 to be outside inverted AlphaMask")
		}
	})
}

func TestRoundRectPathAndInverseGeometricMasks(t *testing.T) {
	red := color.RGBA{R: 255, A: 255}
	clearPx := color.RGBA{}

	t.Run("RoundRectMask normal and inverse", func(t *testing.T) {
		rr := sprite.RoundRectMask(core.Bounds{
			Origin: core.Point{X: 5, Y: 5},
			Size:   core.Size{Width: 30, Height: 30},
		}, 12)

		var d core.Drawing
		sprite.DrawMasked(&d, rr, func(d *core.Drawing) {
			d.SetFillColor(core.RGB(0xff0000)).FillRect(0, 0, 40, 40)
		})
		img := softraster.RenderOps(40, 40, &d, softraster.Options{})
		if got := img.RGBAAt(20, 20); got != red {
			t.Errorf("center = %v, want red", got)
		}
		// Corner of bounding box (6, 6) is outside the 12px rounded corner arc.
		if got := img.RGBAAt(6, 6); got != clearPx {
			t.Errorf("rounded corner (6,6) = %v, want transparent", got)
		}
		if rr.Contains(math2d.Vec2{X: 6, Y: 6}) {
			t.Error("RoundRectMask.Contains(6, 6) = true, want false")
		}
		if !rr.Contains(math2d.Vec2{X: 20, Y: 20}) {
			t.Error("RoundRectMask.Contains(20, 20) = false, want true")
		}

		// Inverted RoundRectMask punches a rounded hole!
		inv := sprite.InvertMask(rr)
		var dInv core.Drawing
		sprite.DrawMasked(&dInv, inv, func(d *core.Drawing) {
			d.SetFillColor(core.RGB(0xff0000)).FillRect(0, 0, 40, 40)
		})
		imgInv := softraster.RenderOps(40, 40, &dInv, softraster.Options{})
		if got := imgInv.RGBAAt(20, 20); got != clearPx {
			t.Errorf("inverse center = %v, want transparent hole", got)
		}
		if got := imgInv.RGBAAt(6, 6); got != red {
			t.Errorf("inverse rounded corner (6,6) = %v, want red", got)
		}
		if got := imgInv.RGBAAt(1, 1); got != red {
			t.Errorf("inverse outside (1,1) = %v, want red", got)
		}
	})

	t.Run("PathMask NonZero and EvenOdd normal and inverse", func(t *testing.T) {
		// Concentric clockwise squares: outer [4..36], inner [14..26].
		p := (&core.Path{}).Rect(4, 4, 32, 32).Rect(14, 14, 12, 12)

		eoMask := sprite.PathMask(p, core.EvenOdd)
		var dEO core.Drawing
		sprite.DrawMasked(&dEO, eoMask, func(d *core.Drawing) {
			d.SetFillColor(core.RGB(0xff0000)).FillRect(0, 0, 40, 40)
		})
		imgEO := softraster.RenderOps(40, 40, &dEO, softraster.Options{})
		if got := imgEO.RGBAAt(8, 20); got != red {
			t.Errorf("EvenOdd ring = %v, want red", got)
		}
		if got := imgEO.RGBAAt(20, 20); got != clearPx {
			t.Errorf("EvenOdd center = %v, want transparent", got)
		}
		if !eoMask.Contains(math2d.Vec2{X: 8, Y: 20}) || eoMask.Contains(math2d.Vec2{X: 20, Y: 20}) {
			t.Error("EvenOdd PathMask.Contains mismatch")
		}

		// Inverse NonZero PathMask: center has winding 2 (still inside NonZero), so BOTH ring and center must be punched out!
		invNZ := sprite.InvertMask(sprite.PathMask(p, core.NonZero))
		var dInvNZ core.Drawing
		sprite.DrawMasked(&dInvNZ, invNZ, func(d *core.Drawing) {
			d.SetFillColor(core.RGB(0xff0000)).FillRect(0, 0, 40, 40)
		})
		imgInvNZ := softraster.RenderOps(40, 40, &dInvNZ, softraster.Options{})
		if got := imgInvNZ.RGBAAt(1, 1); got != red {
			t.Errorf("inv NonZero outside = %v, want red", got)
		}
		if got := imgInvNZ.RGBAAt(8, 20); got != clearPx {
			t.Errorf("inv NonZero ring = %v, want transparent", got)
		}
		if got := imgInvNZ.RGBAAt(20, 20); got != clearPx {
			t.Errorf("inv NonZero center (winding 2) = %v, want transparent", got)
		}
	})

	t.Run("Inverse CircleMask punches circular hole", func(t *testing.T) {
		hole := sprite.CircleMask(20, 20, 10)
		hole.Inverse = true
		var d core.Drawing
		sprite.DrawMasked(&d, hole, func(d *core.Drawing) {
			d.SetFillColor(core.RGB(0xff0000)).FillRect(0, 0, 40, 40)
		})
		img := softraster.RenderOps(40, 40, &d, softraster.Options{})
		if got := img.RGBAAt(20, 20); got != clearPx {
			t.Errorf("circle hole center = %v, want transparent", got)
		}
		if got := img.RGBAAt(3, 3); got != red {
			t.Errorf("outside circle hole = %v, want red", got)
		}
	})
}

func TestMaskDegenerateInputsTransformsNestedAndIDReuse(t *testing.T) {
	nan := float32(math.NaN())
	inf := float32(math.Inf(1))

	degenerates := []sprite.Mask{
		sprite.RectMask(core.Bounds{Size: core.Size{Width: 0, Height: 10}}),
		sprite.RectMask(core.Bounds{Origin: core.Point{X: core.Points(nan)}, Size: core.Size{Width: 10, Height: 10}}),
		sprite.RoundRectMask(core.Bounds{Size: core.Size{Width: 10, Height: 10}}, nan),
		sprite.CircleMask(10, 10, -5),
		sprite.CircleMask(inf, 10, 5),
		sprite.EllipseMask(10, 10, 0, 5),
		sprite.PolygonMask([]core.Point{{X: 0, Y: 0}, {X: 5, Y: 5}}),
		sprite.PathMask(nil, core.NonZero),
		sprite.PathMask(&core.Path{}, core.EvenOdd),
		sprite.AlphaMask(core.ImageSource{}, core.Bounds{Size: core.Size{Width: 10, Height: 10}}),
		sprite.AlphaMask(solidImageSource(4, 4, color.RGBA{A: 255}), core.Bounds{Size: core.Size{Width: 0, Height: 10}}),
	}
	for i, m := range degenerates {
		called := false
		var d core.Drawing
		sprite.DrawMasked(&d, m, func(d *core.Drawing) { called = true })
		if called {
			t.Errorf("degenerate mask[%d] invoked draw callback, want skipped", i)
		}
		if m.Contains(math2d.Vec2{X: 5, Y: 5}) {
			t.Errorf("degenerate mask[%d].Contains(5,5) = true, want false", i)
		}
		// Inverting an empty mask punches nothing -> runs draw!
		inv := sprite.InvertMask(m)
		invCalled := false
		sprite.DrawMasked(&d, inv, func(d *core.Drawing) { invCalled = true })
		if !invCalled {
			t.Errorf("inverted degenerate mask[%d] did not invoke draw callback", i)
		}
		if !inv.Contains(math2d.Vec2{X: 5, Y: 5}) {
			t.Errorf("inverted degenerate mask[%d].Contains(5,5) = false, want true", i)
		}
	}

	// Transform (Translate + 2x Scale) + nested AlphaMask inside CircleMask.
	t.Run("transform and nested masks", func(t *testing.T) {
		grad := horizontalAlphaGradient(20, 20)
		alpha := sprite.AlphaMask(grad, core.Bounds{Size: core.Size{Width: 20, Height: 20}})
		circ := sprite.CircleMask(10, 10, 8)

		var d core.Drawing
		d.Save()
		d.Translate(10, 10)
		d.Scale(2, 2)
		sprite.DrawMasked(&d, circ, func(d *core.Drawing) {
			sprite.DrawMasked(d, alpha, func(d *core.Drawing) {
				d.SetFillColor(core.RGB(0x00ff00)).FillRect(0, 0, 20, 20)
			})
		})
		d.Restore()

		img := softraster.RenderOps(60, 60, &d, softraster.Options{})
		// Center of local (10,10) maps to (10 + 2*10, 10 + 2*10) = (30, 30); gradient ~50% green!
		center := img.RGBAAt(30, 30)
		if center.G < 90 || center.G > 170 || center.A < 90 || center.A > 170 {
			t.Errorf("transformed nested center (30,30) = %v, want feathered green", center)
		}
		// Local (1,1) -> (12,12) is outside circle radius 8 around (10,10) -> transparent!
		if got := img.RGBAAt(12, 12); got.A != 0 {
			t.Errorf("outside nested circle (12,12) = %v, want transparent", got)
		}
	})

	// Offscreen ID reuse across frames (zero surface leak).
	t.Run("offscreen ID reuse across frames", func(t *testing.T) {
		grad := horizontalAlphaGradient(16, 16)
		m := sprite.AlphaMask(grad, core.Bounds{Size: core.Size{Width: 16, Height: 16}})
		var ids []uint64
		for range 5 {
			var d core.Drawing
			sprite.DrawMasked(&d, m, func(d *core.Drawing) {
				d.SetFillColor(core.RGB(0xff0000)).FillRect(0, 0, 16, 16)
			})
			if len(d.Images) != 1 || d.Images[0].Offscreen == nil {
				t.Fatalf("expected 1 offscreen image, got %d", len(d.Images))
			}
			ids = append(ids, d.Images[0].Offscreen.ID)
		}
		for i := 1; i < len(ids); i++ {
			if ids[i] != ids[0] {
				t.Errorf("frame %d offscreen ID = %d, want reused %d", i, ids[i], ids[0])
			}
		}
	})
}

func TestLineAndPolygonBlendAndMask(t *testing.T) {
	// Blue background (0, 0, 255) + white-ish/red shapes with Multiply / Screen / Lighter.
	t.Run("Line Blend and Mask", func(t *testing.T) {
		mask := sprite.RectMask(core.Bounds{Origin: core.Point{X: 10, Y: 0}, Size: core.Size{Width: 20, Height: 40}})
		line := &sprite.Line{
			Points: []math2d.Vec2{{X: 0, Y: 20}, {X: 40, Y: 20}},
			Width:  10,
			Color:  core.RGB(0xff0000),
			Blend:  core.CompositeLighter,
			Mask:   &mask,
		}
		var d core.Drawing
		d.SetFillColor(core.RGB(0x0000ff)).FillRect(0, 0, 40, 40)
		line.Draw(&d)
		img := softraster.RenderOps(40, 40, &d, softraster.Options{})

		// Inside mask (20, 20): red + blue (Lighter) = magenta!
		if got := img.RGBAAt(20, 20); got != (color.RGBA{R: 255, B: 255, A: 255}) {
			t.Errorf("line inside mask = %v, want magenta", got)
		}
		// Outside mask (4, 20): untouched blue!
		if got := img.RGBAAt(4, 20); got != (color.RGBA{B: 255, A: 255}) {
			t.Errorf("line outside mask = %v, want blue", got)
		}
	})

	t.Run("Polygon Blend and Mask", func(t *testing.T) {
		mask := sprite.CircleMask(20, 20, 10)
		poly := &sprite.Polygon{
			Points: []math2d.Vec2{{X: 0, Y: 0}, {X: 40, Y: 0}, {X: 40, Y: 40}, {X: 0, Y: 40}},
			Color:  core.RGB(0x80ff00), // green + half red
			Blend:  core.CompositeMultiply,
			Mask:   &mask,
		}
		if !poly.Contains(math2d.Vec2{X: 20, Y: 20}) {
			t.Error("Polygon.Contains inside mask = false, want true")
		}
		if poly.Contains(math2d.Vec2{X: 2, Y: 2}) {
			t.Error("Polygon.Contains outside mask = true, want false")
		}

		var d core.Drawing
		// Background: #ff8040
		d.SetFillColor(core.RGB(0xff8040)).FillRect(0, 0, 40, 40)
		poly.Draw(&d)
		img := softraster.RenderOps(40, 40, &d, softraster.Options{})

		// Inside circle mask (20, 20): Multiply(#ff8040, #80ff00) = (#80, #80, #00)
		got := img.RGBAAt(20, 20)
		if absDiff8(got.R, 128) > 2 || absDiff8(got.G, 128) > 2 || got.B != 0 || got.A != 255 {
			t.Errorf("polygon multiply inside mask = %v, want ~{128 128 0 255}", got)
		}
		// Outside circle mask (2, 2): untouched background #ff8040
		if out := img.RGBAAt(2, 2); out != (color.RGBA{R: 255, G: 128, B: 64, A: 255}) {
			t.Errorf("polygon outside mask = %v, want background #ff8040", out)
		}
	})
}

package softraster_test

import (
	"image/color"
	"math"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/softraster"
	"github.com/nsgo-dev/nsgo/core"
)

func absDiffU8(a, b uint8) uint8 {
	if a > b {
		return a - b
	}
	return b - a
}

func assertPixelNear(t *testing.T, label string, got, want color.RGBA, tol uint8) {
	t.Helper()
	if absDiffU8(got.R, want.R) > tol || absDiffU8(got.G, want.G) > tol ||
		absDiffU8(got.B, want.B) > tol || absDiffU8(got.A, want.A) > tol {
		t.Errorf("%s: got %v, want %v (tol %d)", label, got, want, tol)
	}
}

func TestRenderOpsAll26CompositeModes(t *testing.T) {
	// Premultiplied destination (0.6, 0.3, 0.2, 0.8) -> straight (0.75, 0.375, 0.25)
	// Premultiplied source      (0.2, 0.5, 0.4, 0.6) -> straight (1/3, 5/6, 2/3)
	// Choose exact 8-bit colors:
	// dstColor = RGBA(0xc06040, 0.8): straight (192, 96, 64), a=204/255=0.8
	// srcColor = RGBA(0x55d5aa, 0.6): straight (85, 213, 170), a=153/255=0.6
	dstColor := core.Color(0xc06040cc)
	srcColor := core.Color(0x55d5aa99)

	// Reference W3C Compositing & Blending Level 1 evaluator for independent check.
	da := float64(0xcc) / 255
	cbR, cbG, cbB := float64(0xc0)/255, float64(0x60)/255, float64(0x40)/255
	dr, dg, db := cbR*da, cbG*da, cbB*da

	sa := float64(0x99) / 255
	csR, csG, csB := float64(0x55)/255, float64(0xd5)/255, float64(0xaa)/255
	sr, sg, sb := csR*sa, csG*sa, csB*sa

	toU8 := func(v float64) uint8 {
		if v < 0 {
			v = 0
		}
		if v > 1 {
			v = 1
		}
		return uint8(math.Round(v * 255))
	}
	mkRGBA := func(r, g, b, a float64) color.RGBA {
		return color.RGBA{R: toU8(r), G: toU8(g), B: toU8(b), A: toU8(a)}
	}
	blendSep := func(f func(cb, cs float64) float64) color.RGBA {
		br, bg, bb := f(cbR, csR), f(cbG, csG), f(cbB, csB)
		return mkRGBA(
			sr*(1-da)+dr*(1-sa)+sa*da*br,
			sg*(1-da)+dg*(1-sa)+sa*da*bg,
			sb*(1-da)+db*(1-sa)+sa*da*bb,
			sa+da*(1-sa),
		)
	}

	// Non-separable reference (W3C §10.2).
	lum := func(r, g, b float64) float64 { return 0.3*r + 0.59*g + 0.11*b }
	clipC := func(r, g, b float64) (float64, float64, float64) {
		l := lum(r, g, b)
		n := min(r, g, b)
		x := max(r, g, b)
		if n < 0 {
			r = l + ((r-l)*l)/(l-n)
			g = l + ((g-l)*l)/(l-n)
			b = l + ((b-l)*l)/(l-n)
		}
		if x > 1 {
			r = l + ((r-l)*(1-l))/(x-l)
			g = l + ((g-l)*(1-l))/(x-l)
			b = l + ((b-l)*(1-l))/(x-l)
		}
		return r, g, b
	}
	setLum := func(r, g, b, l float64) (float64, float64, float64) {
		d := l - lum(r, g, b)
		return clipC(r+d, g+d, b+d)
	}
	sat := func(r, g, b float64) float64 { return max(r, g, b) - min(r, g, b) }
	setSat := func(r, g, b, s float64) (float64, float64, float64) {
		c := [3]float64{r, g, b}
		lo, mid, hi := 0, 1, 2
		if c[lo] > c[mid] {
			lo, mid = mid, lo
		}
		if c[mid] > c[hi] {
			mid, hi = hi, mid
		}
		if c[lo] > c[mid] {
			lo, mid = mid, lo
		}
		if c[hi] > c[lo] {
			c[mid] = ((c[mid] - c[lo]) * s) / (c[hi] - c[lo])
			c[hi] = s
		} else {
			c[mid], c[hi] = 0, 0
		}
		c[lo] = 0
		return c[0], c[1], c[2]
	}
	blendNonSep := func(br, bg, bb float64) color.RGBA {
		return mkRGBA(
			sr*(1-da)+dr*(1-sa)+sa*da*br,
			sg*(1-da)+dg*(1-sa)+sa*da*bg,
			sb*(1-da)+db*(1-sa)+sa*da*bb,
			sa+da*(1-sa),
		)
	}

	hr0, hg0, hb0 := setSat(csR, csG, csB, sat(cbR, cbG, cbB))
	hueR, hueG, hueB := setLum(hr0, hg0, hb0, lum(cbR, cbG, cbB))
	sr0, sg0, sb0 := setSat(cbR, cbG, cbB, sat(csR, csG, csB))
	satR, satG, satB := setLum(sr0, sg0, sb0, lum(cbR, cbG, cbB))
	colR, colG, colB := setLum(csR, csG, csB, lum(cbR, cbG, cbB))
	lumR, lumG, lumB := setLum(cbR, cbG, cbB, lum(csR, csG, csB))

	cases := []struct {
		name      string
		op        core.CompositeOp
		want      color.RGBA
		unbounded bool
	}{
		{"source-over", core.CompositeSourceOver, mkRGBA(sr+dr*(1-sa), sg+dg*(1-sa), sb+db*(1-sa), sa+da*(1-sa)), false},
		{"source-in", core.CompositeSourceIn, mkRGBA(sr*da, sg*da, sb*da, sa*da), true},
		{"source-out", core.CompositeSourceOut, mkRGBA(sr*(1-da), sg*(1-da), sb*(1-da), sa*(1-da)), true},
		{"source-atop", core.CompositeSourceAtop, mkRGBA(sr*da+dr*(1-sa), sg*da+dg*(1-sa), sb*da+db*(1-sa), sa*da+da*(1-sa)), false},
		{"destination-over", core.CompositeDestinationOver, mkRGBA(sr*(1-da)+dr, sg*(1-da)+dg, sb*(1-da)+db, sa*(1-da)+da), false},
		{"destination-in", core.CompositeDestinationIn, mkRGBA(dr*sa, dg*sa, db*sa, da*sa), true},
		{"destination-out", core.CompositeDestinationOut, mkRGBA(dr*(1-sa), dg*(1-sa), db*(1-sa), da*(1-sa)), false},
		{"destination-atop", core.CompositeDestinationAtop, mkRGBA(sr*(1-da)+dr*sa, sg*(1-da)+dg*sa, sb*(1-da)+db*sa, sa*(1-da)+da*sa), true},
		{"lighter", core.CompositeLighter, mkRGBA(sr+dr, sg+dg, sb+db, sa+da), false},
		{"copy", core.CompositeCopy, mkRGBA(sr, sg, sb, sa), true},
		{"xor", core.CompositeXor, mkRGBA(sr*(1-da)+dr*(1-sa), sg*(1-da)+dg*(1-sa), sb*(1-da)+db*(1-sa), sa*(1-da)+da*(1-sa)), false},
		{"multiply", core.CompositeMultiply, blendSep(func(b, s float64) float64 { return b * s }), false},
		{"screen", core.CompositeScreen, blendSep(func(b, s float64) float64 { return b + s - b*s }), false},
		{"overlay", core.CompositeOverlay, blendSep(func(b, s float64) float64 {
			if b <= 0.5 {
				return 2 * b * s
			}
			return 1 - 2*(1-b)*(1-s)
		}), false},
		{"darken", core.CompositeDarken, blendSep(func(b, s float64) float64 { return min(b, s) }), false},
		{"lighten", core.CompositeLighten, blendSep(func(b, s float64) float64 { return max(b, s) }), false},
		{"color-dodge", core.CompositeColorDodge, blendSep(func(b, s float64) float64 {
			if b == 0 {
				return 0
			}
			if s == 1 {
				return 1
			}
			return min(1, b/(1-s))
		}), false},
		{"color-burn", core.CompositeColorBurn, blendSep(func(b, s float64) float64 {
			if b == 1 {
				return 1
			}
			if s == 0 {
				return 0
			}
			return 1 - min(1, (1-b)/s)
		}), false},
		{"hard-light", core.CompositeHardLight, blendSep(func(b, s float64) float64 {
			if s <= 0.5 {
				return 2 * b * s
			}
			return 1 - 2*(1-b)*(1-s)
		}), false},
		{"soft-light", core.CompositeSoftLight, blendSep(func(b, s float64) float64 {
			if s <= 0.5 {
				return b - (1-2*s)*b*(1-b)
			}
			var d float64
			if b <= 0.25 {
				d = ((16*b-12)*b + 4) * b
			} else {
				d = math.Sqrt(b)
			}
			return b + (2*s-1)*(d-b)
		}), false},
		{"difference", core.CompositeDifference, blendSep(func(b, s float64) float64 { return math.Abs(b - s) }), false},
		{"exclusion", core.CompositeExclusion, blendSep(func(b, s float64) float64 { return b + s - 2*b*s }), false},
		{"hue", core.CompositeHue, blendNonSep(hueR, hueG, hueB), false},
		{"saturation", core.CompositeSaturation, blendNonSep(satR, satG, satB), false},
		{"color", core.CompositeColor, blendNonSep(colR, colG, colB), false},
		{"luminosity", core.CompositeLuminosity, blendNonSep(lumR, lumG, lumB), false},
	}

	if len(cases) != 26 {
		t.Fatalf("expected all 26 W3C CompositeOp modes, got %d", len(cases))
	}

	dstPremul := mkRGBA(dr, dg, db, da)
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var d core.Drawing
			d.SetFillColor(dstColor).FillRect(0, 0, 16, 16)
			d.SetComposite(tc.op).SetFillColor(srcColor).FillRect(4, 4, 8, 8)
			img := softraster.RenderOps(16, 16, &d, softraster.Options{})

			// Inside the overlap (6, 6): tolerance 2 accounts for 8-bit quantization of dst buffer.
			assertPixelNear(t, tc.name+" overlap", img.RGBAAt(6, 6), tc.want, 2)

			// Outside the source rect (1, 1): unbounded ops clear it; bounded ops preserve dst.
			if tc.unbounded {
				assertPixelNear(t, tc.name+" outside", img.RGBAAt(1, 1), color.RGBA{}, 0)
			} else {
				assertPixelNear(t, tc.name+" outside", img.RGBAAt(1, 1), dstPremul, 1)
			}
		})
	}
}

func TestRenderOpsCompositeEdgeCases(t *testing.T) {
	// Zero-alpha source & zero-alpha destination, plus extreme 0/1 channels for dodge/burn/softlight/hue.
	edges := []struct {
		name     string
		dst, src core.Color
		op       core.CompositeOp
		want     color.RGBA
	}{
		{"color-dodge black dst + white src", core.RGB(0x000000), core.RGB(0xffffff), core.CompositeColorDodge, color.RGBA{R: 0, G: 0, B: 0, A: 255}},
		{"color-dodge mid dst + white src", core.RGB(0x808080), core.RGB(0xffffff), core.CompositeColorDodge, color.RGBA{R: 255, G: 255, B: 255, A: 255}},
		{"color-burn white dst + black src", core.RGB(0xffffff), core.RGB(0x000000), core.CompositeColorBurn, color.RGBA{R: 255, G: 255, B: 255, A: 255}},
		{"color-burn mid dst + black src", core.RGB(0x808080), core.RGB(0x000000), core.CompositeColorBurn, color.RGBA{R: 0, G: 0, B: 0, A: 255}},
		{"multiply over transparent", core.Transparent, core.RGB(0xff4020), core.CompositeMultiply, color.RGBA{R: 255, G: 64, B: 32, A: 255}},
		{"destination-in transparent clears", core.RGB(0xff0000), core.Transparent, core.CompositeDestinationIn, color.RGBA{}},
		{"copy transparent clears", core.RGB(0xff0000), core.Transparent, core.CompositeCopy, color.RGBA{}},
		{"soft-light dark dst <= 0.25", core.RGB(0x202020), core.RGB(0xc0c0c0), core.CompositeSoftLight, color.RGBA{R: 60, G: 60, B: 60, A: 255}},
	}
	for _, tc := range edges {
		t.Run(tc.name, func(t *testing.T) {
			var d core.Drawing
			if tc.dst != core.Transparent {
				d.SetFillColor(tc.dst).FillRect(0, 0, 8, 8)
			}
			d.SetComposite(tc.op).SetFillColor(tc.src).FillRect(0, 0, 8, 8)
			img := softraster.RenderOps(8, 8, &d, softraster.Options{})
			assertPixelNear(t, tc.name, img.RGBAAt(4, 4), tc.want, 2)
		})
	}
}

func TestRenderOpsDrawClipNonZeroEvenOddNestedAndSaveRestore(t *testing.T) {
	red := color.RGBA{R: 255, A: 255}
	blue := color.RGBA{B: 255, A: 255}
	green := color.RGBA{G: 255, A: 255}
	clearPx := color.RGBA{}

	t.Run("rect clip and save/restore", func(t *testing.T) {
		var d core.Drawing
		d.Save()
		d.BeginPath().Rect(10, 10, 20, 20).Clip().BeginPath()
		d.SetFillColor(core.RGB(0xff0000)).FillRect(0, 0, 40, 40)
		d.Restore()
		// After Restore, clip is gone: fill a blue bar at top-left (0..8, 0..8).
		d.SetFillColor(core.RGB(0x0000ff)).FillRect(0, 0, 8, 8)

		img := softraster.RenderOps(40, 40, &d, softraster.Options{})
		assertPixelNear(t, "inside clip", img.RGBAAt(15, 15), red, 0)
		assertPixelNear(t, "outside clip", img.RGBAAt(35, 35), clearPx, 0)
		assertPixelNear(t, "after restore", img.RGBAAt(4, 4), blue, 0)
	})

	t.Run("nested intersection clips", func(t *testing.T) {
		var d core.Drawing
		d.Save()
		// Circle centered at (20, 20) radius 15
		d.BeginPath().Arc(20, 20, 15, 0, 2*math.Pi, false).Clip().BeginPath()
		// Nested rect covering only right half (20..40, 0..40)
		d.BeginPath().Rect(20, 0, 20, 40).Clip().BeginPath()
		d.SetFillColor(core.RGB(0x00ff00)).FillRect(0, 0, 40, 40)
		d.Restore()

		img := softraster.RenderOps(40, 40, &d, softraster.Options{})
		// Right half inside circle -> green
		assertPixelNear(t, "right half inside circle", img.RGBAAt(26, 20), green, 0)
		// Left half inside circle -> clipped out by inner rect
		assertPixelNear(t, "left half inside circle", img.RGBAAt(14, 20), clearPx, 0)
		// Right half outside circle -> clipped out by outer circle
		assertPixelNear(t, "right half outside circle", img.RGBAAt(38, 2), clearPx, 0)
	})

	t.Run("EvenOdd vs NonZero concentric ClipPath", func(t *testing.T) {
		// Two clockwise concentric squares: outer [4..36] and inner [14..26].
		p := (&core.Path{}).Rect(4, 4, 32, 32).Rect(14, 14, 12, 12)

		var dEO core.Drawing
		dEO.Save().ClipPath(p, core.EvenOdd).SetFillColor(core.RGB(0xff0000)).FillRect(0, 0, 40, 40).Restore()
		imgEO := softraster.RenderOps(40, 40, &dEO, softraster.Options{})
		assertPixelNear(t, "EvenOdd ring", imgEO.RGBAAt(8, 20), red, 0)
		assertPixelNear(t, "EvenOdd hole", imgEO.RGBAAt(20, 20), clearPx, 0)
		assertPixelNear(t, "EvenOdd outside", imgEO.RGBAAt(1, 1), clearPx, 0)

		var dNZ core.Drawing
		dNZ.Save().ClipPath(p, core.NonZero).SetFillColor(core.RGB(0xff0000)).FillRect(0, 0, 40, 40).Restore()
		imgNZ := softraster.RenderOps(40, 40, &dNZ, softraster.Options{})
		assertPixelNear(t, "NonZero ring", imgNZ.RGBAAt(8, 20), red, 0)
		assertPixelNear(t, "NonZero center filled", imgNZ.RGBAAt(20, 20), red, 0)
		assertPixelNear(t, "NonZero outside", imgNZ.RGBAAt(1, 1), clearPx, 0)
	})

	t.Run("bezier ClipPath and transform", func(t *testing.T) {
		// Curved teardrop/lens built with CubicTo, shifted by Translate(10, 10).
		p := (&core.Path{}).
			MoveTo(0, 10).
			CubicTo(0, 0, 20, 0, 20, 10).
			CubicTo(20, 20, 0, 20, 0, 10).
			ClosePath()

		var d core.Drawing
		d.Save()
		d.Translate(10, 10)
		d.ClipPath(p, core.NonZero)
		d.SetFillColor(core.RGB(0x0000ff)).FillRect(-10, -10, 40, 40)
		d.Restore()

		img := softraster.RenderOps(40, 40, &d, softraster.Options{})
		// Center of translated lens is at (20, 20)
		assertPixelNear(t, "inside bezier clip", img.RGBAAt(20, 20), blue, 0)
		// Corner of bounding box (10, 10) is outside curved lens
		assertPixelNear(t, "corner outside bezier clip", img.RGBAAt(10, 10), clearPx, 0)
		assertPixelNear(t, "far outside", img.RGBAAt(2, 2), clearPx, 0)
	})

	t.Run("unbounded destination-in respects active clip", func(t *testing.T) {
		// Matches NSGo canvastest.go: clip to [0..40, 0..40], fill blue, destination-in circle.
		// Outside the clip [45..55, 10..20], earlier red rect must remain untouched!
		var d core.Drawing
		d.SetFillColor(core.RGB(0xff0000)).FillRect(45, 10, 10, 10)
		d.Save()
		d.BeginPath().Rect(0, 0, 40, 40).Clip().BeginPath()
		d.SetFillColor(core.RGB(0x0000ff)).FillRect(0, 0, 40, 40)
		d.SetComposite(core.CompositeDestinationIn).BeginPath().Arc(20, 20, 10, 0, 2*math.Pi, false).Fill()
		d.Restore()

		img := softraster.RenderOps(60, 40, &d, softraster.Options{})
		assertPixelNear(t, "inside dest-in circle", img.RGBAAt(20, 20), blue, 0)
		assertPixelNear(t, "inside clip outside circle cleared", img.RGBAAt(4, 4), clearPx, 0)
		assertPixelNear(t, "outside clip preserved", img.RGBAAt(50, 15), red, 0)
	})
}

func TestRenderOpsReviewRegressions(t *testing.T) {
	t.Run("FillPath EvenOdd on two concentric Rects punches inner hole", func(t *testing.T) {
		p := (&core.Path{}).Rect(2, 2, 36, 36).Rect(12, 12, 16, 16)
		var d core.Drawing
		d.SetFillColor(core.RGB(0x00ff00)).FillPath(p, core.EvenOdd)
		img := softraster.RenderOps(40, 40, &d, softraster.Options{})

		if got := img.RGBAAt(6, 6); got != (color.RGBA{G: 255, A: 255}) {
			t.Errorf("outer ring (6,6) = %v, want green", got)
		}
		if got := img.RGBAAt(20, 20); got != (color.RGBA{}) {
			t.Errorf("EvenOdd inner rect hole (20,20) = %v, want transparent", got)
		}
	})

	t.Run("ResetTransform inside 2x OffscreenCanvas preserves initScale", func(t *testing.T) {
		offDraw := core.NewDrawing(nil)
		offDraw.Translate(5, 5)
		offDraw.ResetTransform()
		offDraw.SetFillColor(core.RGB(0xff0000)).FillRect(0, 0, 10, 10)
		off := &core.OffscreenCanvas{
			ID:      42,
			Version: 1,
			Size:    core.Size{Width: 10, Height: 10},
			Scale:   2,
			Drawing: offDraw,
		}
		var d core.Drawing
		d.DrawImageIn(core.ImageSource{Offscreen: off, Size: off.Size, Version: 1}, 0, 0, 20, 20)
		img := softraster.RenderOps(20, 20, &d, softraster.Options{})

		// Bottom-right quadrant (15, 15) must be red (proving 10x10 filled the full 20x20 scaled offscreen, not just 10x10).
		if got := img.RGBAAt(15, 15); got != (color.RGBA{R: 255, A: 255}) {
			t.Errorf("scaled offscreen after ResetTransform (15,15) = %v, want red", got)
		}
	})

	t.Run("distinct zero-ID OffscreenCanvas images do not collide", func(t *testing.T) {
		dRed := core.NewDrawing(nil)
		dRed.SetFillColor(core.RGB(0xff0000)).FillRect(0, 0, 10, 10)
		dBlue := core.NewDrawing(nil)
		dBlue.SetFillColor(core.RGB(0x0000ff)).FillRect(0, 0, 10, 10)
		offRed := &core.OffscreenCanvas{Size: core.Size{Width: 10, Height: 10}, Scale: 1, Drawing: dRed}
		offBlue := &core.OffscreenCanvas{Size: core.Size{Width: 10, Height: 10}, Scale: 1, Drawing: dBlue}
		var d core.Drawing
		d.DrawImageIn(core.ImageSource{Offscreen: offRed, Size: offRed.Size}, 0, 0, 10, 10)
		d.DrawImageIn(core.ImageSource{Offscreen: offBlue, Size: offBlue.Size}, 10, 0, 10, 10)
		img := softraster.RenderOps(20, 10, &d, softraster.Options{})

		if got := img.RGBAAt(5, 5); got != (color.RGBA{R: 255, A: 255}) {
			t.Errorf("first zero-ID offscreen = %v, want red", got)
		}
		if got := img.RGBAAt(15, 5); got != (color.RGBA{B: 255, A: 255}) {
			t.Errorf("second zero-ID offscreen = %v, want blue (cache collision)", got)
		}
	})

	t.Run("NaN RoundRect radius and huge DrawClip coordinates stay safe", func(t *testing.T) {
		var d core.Drawing
		d.BeginPath().Rect(-1e20, -1e20, 2e20, 2e20).Clip().BeginPath()
		d.SetFillColor(core.RGB(0x00ff00)).BeginPath().RoundRect(5, 5, 10, 10, float32(math.NaN())).Fill()
		img := softraster.RenderOps(20, 20, &d, softraster.Options{})
		if got := img.RGBAAt(10, 10); got != (color.RGBA{G: 255, A: 255}) {
			t.Errorf("NaN RoundRect inside huge clip = %v, want green", got)
		}
	})

	t.Run("unbounded CompositeCopy preserves shadow", func(t *testing.T) {
		var d core.Drawing
		d.SetFillColor(core.RGB(0x0000ff)).FillRect(0, 0, 30, 30)
		d.SetComposite(core.CompositeCopy)
		d.SetShadow(core.RGB(0x00ff00), 6, 0, 0)
		d.SetFillColor(core.RGB(0xff0000)).FillRect(4, 4, 8, 8)
		img := softraster.RenderOps(30, 30, &d, softraster.Options{})

		// Red rect at (6, 8)
		if got := img.RGBAAt(6, 8); got != (color.RGBA{R: 255, A: 255}) {
			t.Errorf("copy fill (6,8) = %v, want red", got)
		}
		// Green shadow offset +6 at (15, 8) must survive CompositeCopy!
		if got := img.RGBAAt(15, 8); got != (color.RGBA{G: 255, A: 255}) {
			t.Errorf("copy shadow (15,8) = %v, want green", got)
		}
		// Uncovered blue background at (25, 25) cleared by unbounded Copy.
		if got := img.RGBAAt(25, 25); got != (color.RGBA{}) {
			t.Errorf("copy cleared background (25,25) = %v, want transparent", got)
		}
	})
}

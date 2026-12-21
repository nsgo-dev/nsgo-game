package gamewidget

import (
	"image"
	"math"

	"github.com/nsgo-dev/nsgo/core"
)

const (
	maxFallbackBlurRadius float32 = 1024
	maxFallbackSaturation float32 = 10
	maxFallbackPixRadius          = 512
	defaultMaterialBlur   float32 = 12
)

type backdropBlurKey struct {
	radiusHalf int // blur radius quantized to 0.5pt increments
	satTwent   int // saturation quantized to 0.05 increments
	downsample int
	passes     int
}

type backdropBlurEntry struct {
	key     backdropBlurKey
	srcVer  uint64
	imgVer  uint64
	img     *image.RGBA
	scratch *image.RGBA
}

// BackdropFallback provides an optional CPU downsampled separable-blur fallback for
// single-canvas compositions or targets without native backdrop filters. When no source
// image is supplied or blur radius is zero, blurred widgets and layers degrade cleanly
// to BackdropEffect.Tint.
type BackdropFallback struct {
	// Downsample sets the per-axis downscale factor (>= 1) applied before separable blur.
	// Zero defaults to 2 (half resolution per axis, 4x fewer pixels).
	Downsample int
	// Passes sets the number of separable box-blur passes approximating a Gaussian blur (1..3).
	// Zero defaults to 3.
	Passes int
	// SourceSize optionally sets the logical window size (in points) covered by the source image.
	// Zero uses the source image's pixel dimensions directly.
	SourceSize core.Size

	source  *image.RGBA
	version uint64
	imgSeq  uint64
	cache   []backdropBlurEntry
	dsBuf   *image.RGBA
}

// NewBackdropFallback returns a BackdropFallback with default downsampling (2x) and 3-pass separable blur.
func NewBackdropFallback() *BackdropFallback {
	return &BackdropFallback{
		Downsample: 2,
		Passes:     3,
	}
}

// SetSource supplies the captured background frame (in RGBA pixels) to blur behind HUD panels
// and modal layers. Passing nil clears the source image so surfaces fall back to BackdropEffect.Tint.
func (fb *BackdropFallback) SetSource(img *image.RGBA) {
	if fb == nil {
		return
	}
	fb.source = img
	fb.version++
	if img == nil {
		fb.cache = fb.cache[:0]
	}
}

// Source returns the currently configured background RGBA image, or nil if none is set.
func (fb *BackdropFallback) Source() *image.RGBA {
	if fb == nil {
		return nil
	}
	return fb.source
}

func (fb *BackdropFallback) effectiveDownsample() int {
	if fb == nil || fb.Downsample <= 0 {
		return 2
	}
	return fb.Downsample
}

func (fb *BackdropFallback) effectivePasses() int {
	if fb == nil || fb.Passes <= 0 {
		return 3
	}
	if fb.Passes > 3 {
		return 3
	}
	return fb.Passes
}

func (fb *BackdropFallback) logicalSourceSize() (float32, float32) {
	if fb == nil || fb.source == nil {
		return 0, 0
	}
	if fb.SourceSize.Width > 0 && fb.SourceSize.Height > 0 {
		return float32(fb.SourceSize.Width), float32(fb.SourceSize.Height)
	}
	b := fb.source.Bounds()
	return float32(b.Dx()), float32(b.Dy())
}

// BlurImage returns a downsampled separable-blurred copy of src using fb's Downsample and Passes settings.
// When radius <= 0 and saturation is unchanged (0 or 1), BlurImage returns nil.
func (fb *BackdropFallback) BlurImage(src *image.RGBA, radius, saturation float32) *image.RGBA {
	if src == nil || src.Bounds().Empty() {
		return nil
	}
	if !isPositiveFinite32(radius) {
		radius = 0
	} else if radius > maxFallbackBlurRadius {
		radius = maxFallbackBlurRadius
	}
	if !isPositiveFinite32(saturation) {
		saturation = 0
	} else if saturation > maxFallbackSaturation {
		saturation = maxFallbackSaturation
	}
	if radius == 0 && (saturation == 0 || saturation == 1) {
		return nil
	}
	ds := fb.effectiveDownsample()
	passes := fb.effectivePasses()
	pixScale := float32(1)
	if fb != nil && fb.SourceSize.Width > 0 {
		pixScale = float32(src.Bounds().Dx()) / float32(fb.SourceSize.Width)
	}
	down := downsampleRGBA(src, ds, nil)
	db := down.Bounds()
	maxPix := min(max(db.Dx(), db.Dy()), maxFallbackPixRadius)
	pixRadius := 0
	if radius > 0 && maxPix > 0 {
		raw := math.Round(float64(radius) * float64(pixScale) / float64(ds))
		if raw >= float64(maxPix) {
			pixRadius = maxPix
		} else {
			pixRadius = max(1, int(raw))
		}
	}
	out := image.NewRGBA(down.Bounds())
	copy(out.Pix, down.Pix)
	if pixRadius > 0 {
		scratch := image.NewRGBA(down.Bounds())
		separableBoxBlurRGBA(out, scratch, pixRadius, passes)
	}
	if saturation > 0 && saturation != 1 {
		applySaturationRGBA(out, saturation)
	}
	return out
}

func (fb *BackdropFallback) blurredFor(radius, saturation float32) (core.ImageSource, bool) {
	if fb == nil || fb.source == nil || fb.source.Bounds().Empty() {
		return core.ImageSource{}, false
	}
	if !isPositiveFinite32(radius) {
		radius = 0
	} else if radius > maxFallbackBlurRadius {
		radius = maxFallbackBlurRadius
	}
	if !isPositiveFinite32(saturation) {
		saturation = 0
	} else if saturation > maxFallbackSaturation {
		saturation = maxFallbackSaturation
	}
	if radius == 0 && (saturation == 0 || saturation == 1) {
		return core.ImageSource{}, false
	}
	ds := fb.effectiveDownsample()
	passes := fb.effectivePasses()
	key := backdropBlurKey{
		radiusHalf: int(math.Round(float64(radius) * 2)),
		satTwent:   int(math.Round(float64(saturation) * 20)),
		downsample: ds,
		passes:     passes,
	}
	for i := range fb.cache {
		e := &fb.cache[i]
		if e.key == key && e.srcVer == fb.version && e.img != nil {
			b := e.img.Bounds()
			return core.ImageSource{
				Pixels:  e.img,
				Version: e.imgVer,
				Size:    core.Size{Width: core.Points(b.Dx()), Height: core.Points(b.Dy())},
			}, true
		}
	}

	fb.dsBuf = downsampleRGBA(fb.source, ds, fb.dsBuf)
	b := fb.dsBuf.Bounds()
	var entry *backdropBlurEntry
	for i := range fb.cache {
		if fb.cache[i].key == key {
			entry = &fb.cache[i]
			break
		}
	}
	if entry == nil {
		if len(fb.cache) >= 8 {
			entry = &fb.cache[0]
		} else {
			fb.cache = append(fb.cache, backdropBlurEntry{})
			entry = &fb.cache[len(fb.cache)-1]
		}
	}
	entry.key = key
	entry.srcVer = fb.version
	if entry.img == nil || entry.img.Bounds() != b {
		entry.img = image.NewRGBA(b)
	}
	copy(entry.img.Pix, fb.dsBuf.Pix)
	if radius > 0 {
		pixScale := float32(1)
		if fb.SourceSize.Width > 0 {
			pixScale = float32(fb.source.Bounds().Dx()) / float32(fb.SourceSize.Width)
		}
		maxPix := min(max(b.Dx(), b.Dy()), maxFallbackPixRadius)
		pixRadius := 0
		if maxPix > 0 {
			raw := math.Round(float64(radius) * float64(pixScale) / float64(ds))
			if raw >= float64(maxPix) {
				pixRadius = maxPix
			} else {
				pixRadius = max(1, int(raw))
			}
		}
		if pixRadius > 0 {
			if entry.scratch == nil || entry.scratch.Bounds() != b {
				entry.scratch = image.NewRGBA(b)
			}
			separableBoxBlurRGBA(entry.img, entry.scratch, pixRadius, passes)
		}
	}
	if saturation > 0 && saturation != 1 {
		applySaturationRGBA(entry.img, saturation)
	}
	fb.imgSeq++
	entry.imgVer = fb.imgSeq
	return core.ImageSource{
		Pixels:  entry.img,
		Version: entry.imgVer,
		Size:    core.Size{Width: core.Points(b.Dx()), Height: core.Points(b.Dy())},
	}, true
}

func (fb *BackdropFallback) drawBlurred(d *core.Drawing, localBounds, winBounds core.Bounds, radius CornerRadii, eff BackdropEffect, opacity float32) bool {
	if fb == nil || fb.source == nil || d == nil {
		return false
	}
	lw, lh := float32(localBounds.Size.Width), float32(localBounds.Size.Height)
	if lw <= 0 || lh <= 0 || opacity <= 0 {
		return false
	}
	srcW, srcH := fb.logicalSourceSize()
	if srcW <= 0 || srcH <= 0 {
		return false
	}
	blurRadius := eff.BlurRadius
	if blurRadius <= 0 && (eff.GlassEffect || eff.Material != 0) {
		blurRadius = defaultMaterialBlur
	}
	img, ok := fb.blurredFor(blurRadius, eff.Saturation)
	if !ok {
		return false
	}
	wx0, wy0 := float32(winBounds.Origin.X), float32(winBounds.Origin.Y)
	ww, wh := float32(winBounds.Size.Width), float32(winBounds.Size.Height)
	if ww <= 0 || wh <= 0 {
		return false
	}
	cx0 := clampf(wx0, 0, srcW)
	cy0 := clampf(wy0, 0, srcH)
	cx1 := clampf(wx0+ww, 0, srcW)
	cy1 := clampf(wy0+wh, 0, srcH)
	cw, ch := cx1-cx0, cy1-cy0
	if cw <= 0 || ch <= 0 {
		return false
	}
	bw := float32(img.Size.Width)
	bh := float32(img.Size.Height)
	sx := cx0 / srcW * bw
	sy := cy0 / srcH * bh
	sw := cw / srcW * bw
	sh := ch / srcH * bh

	x, y := float32(localBounds.Origin.X), float32(localBounds.Origin.Y)
	dx := x + float32((cx0-wx0)/ww*lw)
	dy := y + float32((cy0-wy0)/wh*lh)
	dw := cw / ww * lw
	dh := ch / wh * lh
	d.Save()
	d.ClipPath(boxPath(new(core.Path), x, y, lw, lh, radius), core.NonZero)
	if opacity < 1 {
		d.SetAlpha(opacity)
	}
	d.DrawImageFrom(img, sx, sy, sw, sh, dx, dy, dw, dh)
	if visibleColor(eff.Tint) {
		d.SetFillColor(eff.Tint).FillPath(boxPath(new(core.Path), x, y, lw, lh, radius), core.NonZero)
	}
	d.Restore()
	return true
}

func scaleColorAlpha(c core.Color, factor float32) core.Color {
	if !visibleColor(c) {
		return c
	}
	if !isFinite32(factor) {
		return c
	}
	factor = clampf(factor, 0, 1)
	a := uint32(math.Round(float64(c&0xff) * float64(factor)))
	if a == 0 {
		return core.Transparent
	}
	return (c & 0xffffff00) | core.Color(a)
}

// drawBackdropSurface renders a widget or layer's backdrop fallback (software blur + tint, or tint only)
// when native BackdropOverlay is not active. Returns true when effect is active (whether handled natively or on canvas).
func drawBackdropSurface(d *core.Drawing, theme *Theme, localBounds core.Bounds, radius CornerRadii, effect *BackdropEffect, opacity float32) bool {
	if d == nil || !effect.Active() || opacity <= 0 {
		return false
	}
	if theme != nil && theme.nativeBackdrop {
		return true
	}
	w, h := float32(localBounds.Size.Width), float32(localBounds.Size.Height)
	if w <= 0 || h <= 0 {
		return true
	}
	eff := effect.Normalized()
	if theme != nil && theme.backdropFallback != nil && eff.HasBlur() {
		winBounds := localBounds
		if theme.hasBackdropMat {
			winBounds, _, _, _ = theme.backdropMat.mapRect(localBounds)
		} else if theme.backdropRoot != nil {
			winBounds = theme.backdropRoot.widgetWindowBounds(localBounds)
		}
		if theme.backdropFallback.drawBlurred(d, localBounds, winBounds, radius, eff, opacity) {
			return true
		}
	}
	// Degrade cleanly to Tint where blur is unavailable.
	tint := scaleColorAlpha(eff.Tint, opacity)
	if visibleColor(tint) {
		x, y := float32(localBounds.Origin.X), float32(localBounds.Origin.Y)
		d.Save()
		d.SetFillColor(tint).FillPath(boxPath(new(core.Path), x, y, w, h, radius), core.NonZero)
		d.Restore()
	}
	return true
}

// downsampleRGBA area-averages src by factor ds into dst (reusing dst if dimensions match).
func downsampleRGBA(src *image.RGBA, ds int, dst *image.RGBA) *image.RGBA {
	sb := src.Bounds()
	sw, sh := sb.Dx(), sb.Dy()
	if ds < 1 {
		ds = 1
	}
	dw := max(1, (sw+ds-1)/ds)
	dh := max(1, (sh+ds-1)/ds)
	want := image.Rect(0, 0, dw, dh)
	if dst == nil || dst.Bounds() != want {
		dst = image.NewRGBA(want)
	}
	if ds == 1 {
		for y := range dh {
			srcOff := (y) * src.Stride
			dstOff := y * dst.Stride
			copy(dst.Pix[dstOff:dstOff+dw*4], src.Pix[srcOff:srcOff+dw*4])
		}
		return dst
	}
	for dy := range dh {
		sy0 := dy * ds
		sy1 := min(sh, sy0+ds)
		for dx := range dw {
			sx0 := dx * ds
			sx1 := min(sw, sx0+ds)
			var sr, sg, sbSum, sa, count uint32
			for sy := sy0; sy < sy1; sy++ {
				row := sy * src.Stride
				for sx := sx0; sx < sx1; sx++ {
					off := row + sx*4
					sr += uint32(src.Pix[off+0])
					sg += uint32(src.Pix[off+1])
					sbSum += uint32(src.Pix[off+2])
					sa += uint32(src.Pix[off+3])
					count++
				}
			}
			out := dy*dst.Stride + dx*4
			if count > 0 {
				dst.Pix[out+0] = uint8((sr + count/2) / count)
				dst.Pix[out+1] = uint8((sg + count/2) / count)
				dst.Pix[out+2] = uint8((sbSum + count/2) / count)
				dst.Pix[out+3] = uint8((sa + count/2) / count)
			}
		}
	}
	return dst
}

// separableBoxBlurRGBA runs passes iterations of O(W*H) horizontal + vertical box blur in-place on img using scratch.
func separableBoxBlurRGBA(img, scratch *image.RGBA, radius, passes int) {
	if radius <= 0 || passes <= 0 {
		return
	}
	w, h := img.Bounds().Dx(), img.Bounds().Dy()
	if w <= 1 && h <= 1 {
		return
	}
	maxR := min(max(w, h), maxFallbackPixRadius)
	if radius > maxR {
		radius = maxR
	}
	div := uint32(2*radius + 1)
	half := div / 2
	for range passes {
		// Horizontal pass: img -> scratch.
		for y := range h {
			inRow := y * img.Stride
			outRow := y * scratch.Stride
			var sr, sg, sb, sa uint32
			// Seed window for x = 0 with clamped left samples.
			sr = uint32(img.Pix[inRow+0]) * uint32(radius+1)
			sg = uint32(img.Pix[inRow+1]) * uint32(radius+1)
			sb = uint32(img.Pix[inRow+2]) * uint32(radius+1)
			sa = uint32(img.Pix[inRow+3]) * uint32(radius+1)
			for k := 1; k <= radius; k++ {
				xk := min(k, w-1)
				off := inRow + xk*4
				sr += uint32(img.Pix[off+0])
				sg += uint32(img.Pix[off+1])
				sb += uint32(img.Pix[off+2])
				sa += uint32(img.Pix[off+3])
			}
			for x := range w {
				out := outRow + x*4
				scratch.Pix[out+0] = uint8((sr + half) / div)
				scratch.Pix[out+1] = uint8((sg + half) / div)
				scratch.Pix[out+2] = uint8((sb + half) / div)
				scratch.Pix[out+3] = uint8((sa + half) / div)

				remX := max(0, x-radius)
				addX := min(w-1, x+radius+1)
				remOff := inRow + remX*4
				addOff := inRow + addX*4
				sr = sr - uint32(img.Pix[remOff+0]) + uint32(img.Pix[addOff+0])
				sg = sg - uint32(img.Pix[remOff+1]) + uint32(img.Pix[addOff+1])
				sb = sb - uint32(img.Pix[remOff+2]) + uint32(img.Pix[addOff+2])
				sa = sa - uint32(img.Pix[remOff+3]) + uint32(img.Pix[addOff+3])
			}
		}
		// Vertical pass: scratch -> img.
		for x := range w {
			xOff := x * 4
			var sr, sg, sb, sa uint32
			sr = uint32(scratch.Pix[xOff+0]) * uint32(radius+1)
			sg = uint32(scratch.Pix[xOff+1]) * uint32(radius+1)
			sb = uint32(scratch.Pix[xOff+2]) * uint32(radius+1)
			sa = uint32(scratch.Pix[xOff+3]) * uint32(radius+1)
			for k := 1; k <= radius; k++ {
				yk := min(k, h-1)
				off := yk*scratch.Stride + xOff
				sr += uint32(scratch.Pix[off+0])
				sg += uint32(scratch.Pix[off+1])
				sb += uint32(scratch.Pix[off+2])
				sa += uint32(scratch.Pix[off+3])
			}
			for y := range h {
				out := y*img.Stride + xOff
				img.Pix[out+0] = uint8((sr + half) / div)
				img.Pix[out+1] = uint8((sg + half) / div)
				img.Pix[out+2] = uint8((sb + half) / div)
				img.Pix[out+3] = uint8((sa + half) / div)

				remY := max(0, y-radius)
				addY := min(h-1, y+radius+1)
				remOff := remY*scratch.Stride + xOff
				addOff := addY*scratch.Stride + xOff
				sr = sr - uint32(scratch.Pix[remOff+0]) + uint32(scratch.Pix[addOff+0])
				sg = sg - uint32(scratch.Pix[remOff+1]) + uint32(scratch.Pix[addOff+1])
				sb = sb - uint32(scratch.Pix[remOff+2]) + uint32(scratch.Pix[addOff+2])
				sa = sa - uint32(scratch.Pix[remOff+3]) + uint32(scratch.Pix[addOff+3])
			}
		}
	}
}

func applySaturationRGBA(img *image.RGBA, sat float32) {
	if img == nil || !isPositiveFinite32(sat) || sat == 1 {
		return
	}
	w, h := img.Bounds().Dx(), img.Bounds().Dy()
	for y := range h {
		row := y * img.Stride
		for x := range w {
			off := row + x*4
			r := float32(img.Pix[off+0])
			g := float32(img.Pix[off+1])
			b := float32(img.Pix[off+2])
			a := float32(img.Pix[off+3])
			luma := float32(0.2126*r) + float32(0.7152*g) + float32(0.0722*b)
			img.Pix[off+0] = clampByteMax(luma+float32((r-luma)*sat), a)
			img.Pix[off+1] = clampByteMax(luma+float32((g-luma)*sat), a)
			img.Pix[off+2] = clampByteMax(luma+float32((b-luma)*sat), a)
		}
	}
}

func clampByteMax(v, maxVal float32) uint8 {
	if v <= 0 {
		return 0
	}
	if v >= maxVal {
		if maxVal >= 255 {
			return 255
		}
		return uint8(maxVal + 0.5)
	}
	return uint8(v + 0.5)
}

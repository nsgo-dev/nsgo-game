package text

import (
	"hash/fnv"
	"image"
	"math"
	"sort"

	"github.com/nsgo-dev/nsgo-game/pkg/sprite"
	"github.com/nsgo-dev/nsgo/core"
)

// GradientStop defines one color stop along a TextGradient in [0, 1].
type GradientStop struct {
	// Offset is the normalized position along the gradient axis, clamped to [0, 1].
	Offset float32
	// Color is the unpremultiplied RGBA color at this stop.
	Color core.Color
}

// TextGradient configures a multi-stop linear gradient fill across rendered text.
//
// By default (Angle == 0), the gradient runs vertically from top (0) to bottom (1).
// Angle rotates the gradient direction clockwise in degrees:
// 0 = top-to-bottom, 90 = left-to-right, 180 = bottom-to-top, 270 = right-to-left.
type TextGradient struct {
	// Stops holds the gradient color stops. Stops are sorted by clamped Offset
	// in [0, 1] without mutating the caller's slice. At least one stop is required
	// for the gradient to be active.
	Stops []GradientStop
	// Angle is the gradient direction in degrees clockwise from top-to-bottom.
	// Non-finite values are treated as 0.
	Angle float32
	// PerLine applies the gradient independently to each line's bounds instead
	// of spanning the entire text block.
	PerLine bool
}

// LinearGradient returns a TextGradient with evenly spaced color stops along
// angle degrees (0 = top-to-bottom, 90 = left-to-right).
func LinearGradient(angle float32, colors ...core.Color) *TextGradient {
	if len(colors) == 0 {
		return &TextGradient{Angle: angle}
	}
	stops := make([]GradientStop, len(colors))
	if len(colors) == 1 {
		stops[0] = GradientStop{Offset: 0, Color: colors[0]}
	} else {
		denom := float32(len(colors) - 1)
		for i, c := range colors {
			stops[i] = GradientStop{Offset: float32(i) / denom, Color: c}
		}
	}
	return &TextGradient{Stops: stops, Angle: angle}
}

// VerticalGradient returns a top-to-bottom TextGradient (Angle == 0) with evenly spaced colors.
func VerticalGradient(colors ...core.Color) *TextGradient {
	return LinearGradient(0, colors...)
}

// HorizontalGradient returns a left-to-right TextGradient (Angle == 90) with evenly spaced colors.
func HorizontalGradient(colors ...core.Color) *TextGradient {
	return LinearGradient(90, colors...)
}

// Active reports whether g has at least one color stop.
func (g *TextGradient) Active() bool {
	return g != nil && len(g.Stops) > 0
}

type normalizedGradient struct {
	stops []GradientStop
	dx    float64
	dy    float64
	hash  uint64
}

func normalizeGradient(g *TextGradient) normalizedGradient {
	if !g.Active() {
		return normalizedGradient{}
	}
	stops := make([]GradientStop, len(g.Stops))
	for i, s := range g.Stops {
		off := s.Offset
		if math.IsNaN(float64(off)) || off < 0 {
			off = 0
		} else if off > 1 {
			off = 1
		}
		stops[i] = GradientStop{Offset: off, Color: s.Color}
	}
	sort.SliceStable(stops, func(i, j int) bool {
		return stops[i].Offset < stops[j].Offset
	})

	angle := g.Angle
	if !finite32(angle) {
		angle = 0
	}
	rad := float64(angle) * math.Pi / 180.0
	dx := math.Sin(rad)
	dy := math.Cos(rad)
	// Snap tiny trig rounding noise at cardinal angles (0, 90, 180, 270) to exact 0/±1.
	if math.Abs(dx) < 1e-6 {
		dx = 0
	}
	if math.Abs(dy) < 1e-6 {
		dy = 0
	}

	h := fnv.New64a()
	var buf [8]byte
	putU32 := func(v uint32) {
		buf[0] = byte(v)
		buf[1] = byte(v >> 8)
		buf[2] = byte(v >> 16)
		buf[3] = byte(v >> 24)
		_, _ = h.Write(buf[:4])
	}
	putU32(math.Float32bits(angle))
	for _, s := range stops {
		putU32(math.Float32bits(s.Offset))
		putU32(uint32(s.Color))
	}

	return normalizedGradient{
		stops: stops,
		dx:    dx,
		dy:    dy,
		hash:  h.Sum64(),
	}
}

// Sample returns the gradient's unpremultiplied RGBA color at normalized offset
// t clamped to [0, 1], interpolating channels in premultiplied-alpha space so
// transitions to or from transparent stops never produce dark fringes.
func (g *TextGradient) Sample(t float32) core.Color {
	if !g.Active() {
		return 0
	}
	return normalizeGradient(g).sampleColor(float64(t))
}

func (ng normalizedGradient) sampleColor(t float64) core.Color {
	r, gr, b, a := ng.samplePremul(t)
	if a <= 0 {
		return 0
	}
	return packColor(
		uint32(to8(r/a)),
		uint32(to8(gr/a)),
		uint32(to8(b/a)),
		uint32(to8(a)),
	)
}

// samplePremul returns premultiplied (r, g, b, a) in [0, 1] with r, g, b <= a.
func (ng normalizedGradient) samplePremul(t float64) (r, g, b, a float64) {
	if len(ng.stops) == 0 {
		return 0, 0, 0, 0
	}
	if math.IsNaN(t) || t <= 0 {
		t = 0
	} else if t >= 1 {
		t = 1
	}
	s := ng.stops
	if t <= float64(s[0].Offset) {
		cr, cg, cb, ca := s[0].Color.Components()
		return cr * ca, cg * ca, cb * ca, ca
	}
	for i := 1; i < len(s); i++ {
		if t <= float64(s[i].Offset) {
			span := float64(s[i].Offset - s[i-1].Offset)
			if span <= 0 {
				cr, cg, cb, ca := s[i].Color.Components()
				return cr * ca, cg * ca, cb * ca, ca
			}
			u := (t - float64(s[i-1].Offset)) / span
			r0, g0, b0, a0 := s[i-1].Color.Components()
			r1, g1, b1, a1 := s[i].Color.Components()
			pr0, pg0, pb0 := r0*a0, g0*a0, b0*a0
			pr1, pg1, pb1 := r1*a1, g1*a1, b1*a1
			pa := a0 + (a1-a0)*u
			pr := pr0 + (pr1-pr0)*u
			pg := pg0 + (pg1-pg0)*u
			pb := pb0 + (pb1-pb0)*u
			return pr, pg, pb, pa
		}
	}
	last := s[len(s)-1].Color
	cr, cg, cb, ca := last.Components()
	return cr * ca, cg * ca, cb * ca, ca
}

type gradientBox struct {
	x, y, w, h float32
}

func (b gradientBox) valid() bool {
	return finite32(b.x) && finite32(b.y) && finite32(b.w) && finite32(b.h) && (b.w > 0 || b.h > 0)
}

func (b gradientBox) endpoints(ng normalizedGradient) (x0, y0, x1, y1 float32) {
	cx := float64(b.x) + float64(b.w)*0.5
	cy := float64(b.y) + float64(b.h)*0.5
	halfLen := (math.Abs(ng.dx)*float64(b.w) + math.Abs(ng.dy)*float64(b.h)) * 0.5
	if halfLen <= 0 {
		return float32(cx), float32(cy), float32(cx), float32(cy + 1)
	}
	return float32(cx - ng.dx*halfLen),
		float32(cy - ng.dy*halfLen),
		float32(cx + ng.dx*halfLen),
		float32(cy + ng.dy*halfLen)
}

// projectT returns the normalized gradient parameter t in [0, 1] at world point (px, py).
func (b gradientBox) projectT(ng normalizedGradient, px, py float64) float64 {
	cx := float64(b.x) + float64(b.w)*0.5
	cy := float64(b.y) + float64(b.h)*0.5
	halfLen := (math.Abs(ng.dx)*float64(b.w) + math.Abs(ng.dy)*float64(b.h)) * 0.5
	if halfLen <= 1e-6 {
		return 0
	}
	t := 0.5 + ((px-cx)*ng.dx+(py-cy)*ng.dy)/(2*halfLen)
	return clamp01(t)
}

func (b gradientBox) toCanvasLinear(ng normalizedGradient) *core.CanvasGradient {
	x0, y0, x1, y1 := b.endpoints(ng)
	stops := make([]core.GradientStop, len(ng.stops))
	for i, s := range ng.stops {
		stops[i] = core.GradientStop{Offset: s.Offset, Color: s.Color}
	}
	return core.CanvasLinear(x0, y0, x1, y1, stops...)
}

// toCanvasLinearRotated maps the layout-space gradient endpoints into the local
// coordinate space of a glyph drawn under Translate(cx, cy).Rotate(math.Pi/2).
func (b gradientBox) toCanvasLinearRotated(ng normalizedGradient, cx, cy float32) *core.CanvasGradient {
	x0, y0, x1, y1 := b.endpoints(ng)
	// Forward transform: px = cx - ly, py = cy + lx => inverse: lx = py - cy, ly = -(px - cx).
	lx0, ly0 := y0-cy, -(x0 - cx)
	lx1, ly1 := y1-cy, -(x1 - cx)
	stops := make([]core.GradientStop, len(ng.stops))
	for i, s := range ng.stops {
		stops[i] = core.GradientStop{Offset: s.Offset, Color: s.Color}
	}
	return core.CanvasLinear(lx0, ly0, lx1, ly1, stops...)
}

func placementsGradientBoxes(placements []GlyphPlacement, perLine bool) (globalBox gradientBox, lineBoxes map[int]gradientBox) {
	if len(placements) == 0 {
		return gradientBox{}, nil
	}
	minX, minY := float32(math.Inf(1)), float32(math.Inf(1))
	maxX, maxY := float32(math.Inf(-1)), float32(math.Inf(-1))
	if perLine {
		lineBoxes = make(map[int]gradientBox)
	}
	for _, p := range placements {
		px0, py0 := p.X, p.Y
		px1, py1 := p.X+p.W, p.Y+p.H
		if p.Rotated {
			cx := p.X + p.W*0.5
			cy := p.Y + p.H*0.5
			px0, py0 = cx-p.H*0.5, cy-p.W*0.5
			px1, py1 = cx+p.H*0.5, cy+p.W*0.5
		}
		if px0 < minX {
			minX = px0
		}
		if py0 < minY {
			minY = py0
		}
		if px1 > maxX {
			maxX = px1
		}
		if py1 > maxY {
			maxY = py1
		}
		if perLine {
			if lb, ok := lineBoxes[p.Line]; ok {
				lx0, ly0 := min(lb.x, px0), min(lb.y, py0)
				lx1, ly1 := max(lb.x+lb.w, px1), max(lb.y+lb.h, py1)
				lineBoxes[p.Line] = gradientBox{x: lx0, y: ly0, w: lx1 - lx0, h: ly1 - ly0}
			} else {
				lineBoxes[p.Line] = gradientBox{x: px0, y: py0, w: px1 - px0, h: py1 - py0}
			}
		}
	}
	globalBox = gradientBox{x: minX, y: minY, w: maxX - minX, h: maxY - minY}
	return globalBox, lineBoxes
}

// rasterizeBitmapGlyphGradient modulates a bitmap glyph's RGBA pixels by a
// linear gradient sampled at each pixel's drawn position, producing a valid
// premultiplied RGBA image.
func rasterizeBitmapGlyphGradient(src *image.RGBA, frame sprite.Frame, dstX, dstY, scale float32, rotated bool, ng normalizedGradient, box gradientBox) *image.RGBA {
	sb := src.Bounds()
	sx0 := sb.Min.X + int(math.Floor(float64(frame.X)))
	sy0 := sb.Min.Y + int(math.Floor(float64(frame.Y)))
	fw := max(1, int(math.Ceil(float64(frame.W))))
	fh := max(1, int(math.Ceil(float64(frame.H))))

	dst := image.NewRGBA(image.Rect(0, 0, fw, fh))
	cx := float64(dstX) + float64(frame.W*scale)*0.5
	cy := float64(dstY) + float64(frame.H*scale)*0.5
	halfW := float64(frame.W*scale) * 0.5
	halfH := float64(frame.H*scale) * 0.5

	for y := range fh {
		sy := sy0 + y
		if sy < sb.Min.Y || sy >= sb.Max.Y {
			continue
		}
		srcRow := (sy - sb.Min.Y) * src.Stride
		dstRow := y * dst.Stride
		for x := range fw {
			sx := sx0 + x
			if sx < sb.Min.X || sx >= sb.Max.X {
				continue
			}
			sOff := srcRow + (sx-sb.Min.X)*4
			sa8 := src.Pix[sOff+3]
			if sa8 == 0 {
				continue
			}
			var wx, wy float64
			if rotated {
				// 90° clockwise rotation around (cx, cy): (lx, ly) -> (cx - ly, cy + lx)
				lx := (float64(x)+0.5)*float64(scale) - halfW
				ly := (float64(y)+0.5)*float64(scale) - halfH
				wx = cx - ly
				wy = cy + lx
			} else {
				wx = float64(dstX) + (float64(x)+0.5)*float64(scale)
				wy = float64(dstY) + (float64(y)+0.5)*float64(scale)
			}
			t := box.projectT(ng, wx, wy)
			gpr, gpg, gpb, ga := ng.samplePremul(t)
			if ga <= 0 {
				continue
			}
			// Source image.RGBA stores premultiplied channels (sr, sg, sb <= sa).
			sr := float64(src.Pix[sOff+0]) / 255.0
			sg := float64(src.Pix[sOff+1]) / 255.0
			sbv := float64(src.Pix[sOff+2]) / 255.0
			sa := float64(sa8) / 255.0
			// Multiply premultiplied source by premultiplied gradient:
			// (sr/sa * gr) * (sa * ga) = sr * gr * ga = sr * gpr / ga * ga? Wait:
			// sr_premul * (gr * ga) = (sr_unpremul * sa) * gpr = (sr_unpremul * gr) * (sa * ga)!
			// Exact premultiplied modulation!
			outA := sa * ga
			outR := min(sr*gpr, outA)
			outG := min(sg*gpg, outA)
			outB := min(sbv*gpb, outA)
			dOff := dstRow + x*4
			dst.Pix[dOff+0] = to8(outR)
			dst.Pix[dOff+1] = to8(outG)
			dst.Pix[dOff+2] = to8(outB)
			dst.Pix[dOff+3] = to8(outA)
		}
	}
	return dst
}

// bitmapGradientGlyphKey caches gradient-shaded bitmap glyph frames.
// Quantizing the local t0/dtX/dtY coefficients allows identical glyphs sharing
// the same gradient ramp (for example, glyphs on the same horizontal row under
// a vertical gradient) to share one cached RGBA buffer.
type bitmapGradientGlyphKey struct {
	r        rune
	page     int
	frame    [4]float32
	gradHash uint64
	t0q      int32
	dtXq     int32
	dtYq     int32
	pixels   *image.RGBA
	version  uint64
	dataLen  int
	dataPtr  *byte
}

func quantizeGradParam(v float64) int32 {
	if math.IsNaN(v) {
		return 0
	}
	q := math.Round(v * 4096.0)
	if q > math.MaxInt32 {
		return math.MaxInt32
	}
	if q < math.MinInt32 {
		return math.MinInt32
	}
	return int32(q)
}

func (f *Font) cachedGradientGlyph(atlas *sprite.Atlas, g Glyph, dstX, dstY, scale float32, rotated bool, ng normalizedGradient, box gradientBox) (core.ImageSource, float32, float32, bool) {
	if atlas == nil || g.Frame.W <= 0 || g.Frame.H <= 0 || len(ng.stops) == 0 {
		return core.ImageSource{}, 0, 0, false
	}
	c := f.ensureDrawCache()
	c.mu.Lock()
	defer c.mu.Unlock()
	srcRGBA, dk, ok := atlasPageRGBALocked(c, atlas)
	if !ok {
		return core.ImageSource{}, 0, 0, false
	}
	// Compute local linear t(x, y) = t0 + x*dtX + y*dtY for cache keying.
	cx := float64(dstX) + float64(g.Frame.W*scale)*0.5
	cy := float64(dstY) + float64(g.Frame.H*scale)*0.5
	halfLen := (math.Abs(ng.dx)*float64(box.w) + math.Abs(ng.dy)*float64(box.h)) * 0.5
	var t0, dtX, dtY float64
	if halfLen > 1e-6 {
		bcx := float64(box.x) + float64(box.w)*0.5
		bcy := float64(box.y) + float64(box.h)*0.5
		inv2L := 1.0 / (2.0 * halfLen)
		if rotated {
			halfW := float64(g.Frame.W*scale) * 0.5
			halfH := float64(g.Frame.H*scale) * 0.5
			wx0 := cx - (0.5*float64(scale) - halfH)
			wy0 := cy + (0.5*float64(scale) - halfW)
			t0 = 0.5 + ((wx0-bcx)*ng.dx+(wy0-bcy)*ng.dy)*inv2L
			dtX = (float64(scale) * ng.dy) * inv2L
			dtY = (-float64(scale) * ng.dx) * inv2L
		} else {
			wx0 := float64(dstX) + 0.5*float64(scale)
			wy0 := float64(dstY) + 0.5*float64(scale)
			t0 = 0.5 + ((wx0-bcx)*ng.dx+(wy0-bcy)*ng.dy)*inv2L
			dtX = (float64(scale) * ng.dx) * inv2L
			dtY = (float64(scale) * ng.dy) * inv2L
		}
	}
	key := bitmapGradientGlyphKey{
		r:        g.ID,
		page:     g.Page,
		frame:    [4]float32{g.Frame.X, g.Frame.Y, g.Frame.W, g.Frame.H},
		gradHash: ng.hash,
		t0q:      quantizeGradParam(t0),
		dtXq:     quantizeGradParam(dtX),
		dtYq:     quantizeGradParam(dtY),
		pixels:   dk.pixels,
		version:  dk.version,
		dataLen:  dk.dataLen,
		dataPtr:  dk.dataPtr,
	}
	if c.gradGlyphs == nil {
		c.gradGlyphs = make(map[bitmapGradientGlyphKey]*bitmapGlyphEffectEntry)
	}
	if entry, hit := c.gradGlyphs[key]; hit {
		return entry.img, entry.w, entry.h, true
	}

	img := rasterizeBitmapGlyphGradient(srcRGBA, g.Frame, dstX, dstY, scale, rotated, ng, box)
	entry := &bitmapGlyphEffectEntry{
		img: core.ImageSource{Pixels: img},
		w:   float32(img.Rect.Dx()),
		h:   float32(img.Rect.Dy()),
	}
	entryBytes := len(img.Pix)
	if len(c.gradGlyphs) >= maxBitmapEffectCacheEntries || (c.gradBytes > 0 && c.gradBytes+entryBytes > maxBitmapEffectCacheBytes) {
		clear(c.gradGlyphs)
		c.gradBytes = 0
	}
	c.gradGlyphs[key] = entry
	c.gradBytes += entryBytes
	return entry.img, entry.w, entry.h, true
}

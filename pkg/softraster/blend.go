package softraster

import (
	"image"
	"math"

	"github.com/nsgo-dev/nsgo/core"
)

// isUnboundedComposite reports whether op modifies destination pixels where the
// source coverage is zero (Canvas 2D / W3C unbounded Porter-Duff operators).
func isUnboundedComposite(op core.CompositeOp) bool {
	switch op {
	case core.CompositeSourceIn,
		core.CompositeSourceOut,
		core.CompositeDestinationIn,
		core.CompositeDestinationAtop,
		core.CompositeCopy:
		return true
	default:
		return false
	}
}

// clipMask is an immutable rasterized clip region in destination pixel coordinates.
// A nil *clipMask leaves drawing unclipped. An empty bounds rectangle clips everything.
// When bits is nil and bounds is non-empty, the clip is the axis-aligned rectangle bounds.
type clipMask struct {
	bounds image.Rectangle
	bits   []byte
}

func (c *clipMask) empty() bool {
	return c != nil && c.bounds.Empty()
}

func (c *clipMask) rect(full image.Rectangle) image.Rectangle {
	if c == nil {
		return full
	}
	return c.bounds.Intersect(full)
}

func (c *clipMask) contains(x, y int) bool {
	if c == nil {
		return true
	}
	if x < c.bounds.Min.X || x >= c.bounds.Max.X || y < c.bounds.Min.Y || y >= c.bounds.Max.Y {
		return false
	}
	if c.bits == nil {
		return true
	}
	return c.bits[(y-c.bounds.Min.Y)*c.bounds.Dx()+(x-c.bounds.Min.X)] != 0
}

func intersectClipRect(cur *clipMask, r image.Rectangle) *clipMask {
	if cur == nil {
		return &clipMask{bounds: r}
	}
	nb := cur.bounds.Intersect(r)
	if nb.Empty() {
		return &clipMask{}
	}
	if cur.bits == nil {
		return &clipMask{bounds: nb}
	}
	nw, nh := nb.Dx(), nb.Dy()
	cw := cur.bounds.Dx()
	ox := nb.Min.X - cur.bounds.Min.X
	oy := nb.Min.Y - cur.bounds.Min.Y
	bits := make([]byte, nw*nh)
	minX, minY := nw, nh
	maxX, maxY := -1, -1
	for y := range nh {
		srcRow := cur.bits[(oy+y)*cw+ox:]
		dstRow := bits[y*nw:]
		for x := range nw {
			if srcRow[x] != 0 {
				dstRow[x] = 1
				if x < minX {
					minX = x
				}
				if x > maxX {
					maxX = x
				}
				if y < minY {
					minY = y
				}
				if y > maxY {
					maxY = y
				}
			}
		}
	}
	if maxX < minX {
		return &clipMask{}
	}
	if minX == 0 && minY == 0 && maxX == nw-1 && maxY == nh-1 {
		return &clipMask{bounds: nb, bits: bits}
	}
	return cropClipBits(nb, bits, minX, minY, maxX, maxY)
}

func cropClipBits(bounds image.Rectangle, bits []byte, minX, minY, maxX, maxY int) *clipMask {
	oldW := bounds.Dx()
	tw := maxX - minX + 1
	th := maxY - minY + 1
	tight := make([]byte, tw*th)
	allSet := true
	for y := range th {
		src := bits[(minY+y)*oldW+minX : (minY+y)*oldW+minX+tw]
		dst := tight[y*tw : (y+1)*tw]
		copy(dst, src)
		if allSet {
			for _, v := range src {
				if v == 0 {
					allSet = false
					break
				}
			}
		}
	}
	tb := image.Rect(bounds.Min.X+minX, bounds.Min.Y+minY, bounds.Min.X+maxX+1, bounds.Min.Y+maxY+1)
	if allSet {
		return &clipMask{bounds: tb}
	}
	return &clipMask{bounds: tb, bits: tight}
}

// renderUnboundedOp renders one drawing op into a temporary surface sized to the
// active clip bounds (using SourceOver on transparent pixels) and then composites
// every pixel inside the clip onto dst using the unbounded Porter-Duff op.
func renderUnboundedOp(dst *image.RGBA, clip *clipMask, composite core.CompositeOp, drawFn func(tmp *image.RGBA, shift affine)) {
	cb := clip.rect(dst.Bounds())
	if cb.Empty() {
		return
	}
	tmp := image.NewRGBA(image.Rect(0, 0, cb.Dx(), cb.Dy()))
	shift := affine{a: 1, d: 1, e: -float64(cb.Min.X), f: -float64(cb.Min.Y)}
	drawFn(tmp, shift)

	w := cb.Dx()
	for py := cb.Min.Y; py < cb.Max.Y; py++ {
		ty := py - cb.Min.Y
		tmpRow := tmp.Pix[ty*tmp.Stride:]
		for tx := range w {
			px := cb.Min.X + tx
			if clip != nil && !clip.contains(px, py) {
				continue
			}
			off := tx * 4
			sr := float64(tmpRow[off]) / 255
			sg := float64(tmpRow[off+1]) / 255
			sb := float64(tmpRow[off+2]) / 255
			sa := float64(tmpRow[off+3]) / 255
			blend(dst, nil, px, py, sr, sg, sb, sa, composite)
		}
	}
}

// blend composites premultiplied source (sr, sg, sb, sa) in [0, 1] onto dst at (x, y)
// according to W3C Compositing and Blending Level 1.
func blend(dst *image.RGBA, clip *clipMask, x, y int, sr, sg, sb, sa float64, composite core.CompositeOp) {
	if clip != nil && !clip.contains(x, y) {
		return
	}
	off := dst.PixOffset(x, y)

	// Fast paths for the two most common modes.
	if composite == core.CompositeSourceOver {
		if sa >= 1 {
			dst.Pix[off] = toByte(sr)
			dst.Pix[off+1] = toByte(sg)
			dst.Pix[off+2] = toByte(sb)
			dst.Pix[off+3] = 255
			return
		}
		if sa <= 0 {
			return
		}
		invA := 1 - sa
		dr := float64(dst.Pix[off]) / 255
		dg := float64(dst.Pix[off+1]) / 255
		db := float64(dst.Pix[off+2]) / 255
		da := float64(dst.Pix[off+3]) / 255
		dst.Pix[off] = toByte(sr + dr*invA)
		dst.Pix[off+1] = toByte(sg + dg*invA)
		dst.Pix[off+2] = toByte(sb + db*invA)
		dst.Pix[off+3] = toByte(sa + da*invA)
		return
	}
	if composite == core.CompositeLighter {
		dst.Pix[off] = toByte(float64(dst.Pix[off])/255 + sr)
		dst.Pix[off+1] = toByte(float64(dst.Pix[off+1])/255 + sg)
		dst.Pix[off+2] = toByte(float64(dst.Pix[off+2])/255 + sb)
		dst.Pix[off+3] = toByte(float64(dst.Pix[off+3])/255 + sa)
		return
	}

	dr := float64(dst.Pix[off]) / 255
	dg := float64(dst.Pix[off+1]) / 255
	db := float64(dst.Pix[off+2]) / 255
	da := float64(dst.Pix[off+3]) / 255

	or, og, ob, oa := compositePixel(dr, dg, db, da, sr, sg, sb, sa, composite)
	dst.Pix[off] = toByte(or)
	dst.Pix[off+1] = toByte(og)
	dst.Pix[off+2] = toByte(ob)
	dst.Pix[off+3] = toByte(oa)
}

// compositePixel computes W3C Compositing and Blending Level 1 for premultiplied
// destination (dr, dg, db, da) and premultiplied source (sr, sg, sb, sa).
func compositePixel(dr, dg, db, da, sr, sg, sb, sa float64, op core.CompositeOp) (or, og, ob, oa float64) {
	sr, sg, sb, sa = clamp01(sr), clamp01(sg), clamp01(sb), clamp01(sa)
	dr, dg, db, da = clamp01(dr), clamp01(dg), clamp01(db), clamp01(da)

	switch op {
	// Porter-Duff compositing modes.
	case core.CompositeSourceOver:
		fb := 1 - sa
		return sr + dr*fb, sg + dg*fb, sb + db*fb, sa + da*fb
	case core.CompositeSourceIn:
		return sr * da, sg * da, sb * da, sa * da
	case core.CompositeSourceOut:
		fa := 1 - da
		return sr * fa, sg * fa, sb * fa, sa * fa
	case core.CompositeSourceAtop:
		fb := 1 - sa
		return sr*da + dr*fb, sg*da + dg*fb, sb*da + db*fb, sa*da + da*fb
	case core.CompositeDestinationOver:
		fa := 1 - da
		return sr*fa + dr, sg*fa + dg, sb*fa + db, sa*fa + da
	case core.CompositeDestinationIn:
		return dr * sa, dg * sa, db * sa, da * sa
	case core.CompositeDestinationOut:
		fb := 1 - sa
		return dr * fb, dg * fb, db * fb, da * fb
	case core.CompositeDestinationAtop:
		fa := 1 - da
		return sr*fa + dr*sa, sg*fa + dg*sa, sb*fa + db*sa, sa*fa + da*sa
	case core.CompositeLighter:
		return sr + dr, sg + dg, sb + db, sa + da
	case core.CompositeCopy:
		return sr, sg, sb, sa
	case core.CompositeXor:
		fa := 1 - da
		fb := 1 - sa
		return sr*fa + dr*fb, sg*fa + dg*fb, sb*fa + db*fb, sa*fa + da*fb
	}

	// Separable and non-separable W3C blend modes (all use SourceOver alpha compositing).
	if sa <= 0 {
		return dr, dg, db, da
	}
	if da <= 0 {
		return sr, sg, sb, sa
	}
	// Unpremultiply to straight sRGB in [0, 1].
	csR := clamp01(sr / sa)
	csG := clamp01(sg / sa)
	csB := clamp01(sb / sa)
	cbR := clamp01(dr / da)
	cbG := clamp01(dg / da)
	cbB := clamp01(db / da)

	var bR, bG, bB float64
	switch op {
	case core.CompositeMultiply:
		bR, bG, bB = cbR*csR, cbG*csG, cbB*csB
	case core.CompositeScreen:
		bR = cbR + csR - cbR*csR
		bG = cbG + csG - cbG*csG
		bB = cbB + csB - cbB*csB
	case core.CompositeOverlay:
		bR = blendHardLight(csR, cbR)
		bG = blendHardLight(csG, cbG)
		bB = blendHardLight(csB, cbB)
	case core.CompositeDarken:
		bR, bG, bB = min(cbR, csR), min(cbG, csG), min(cbB, csB)
	case core.CompositeLighten:
		bR, bG, bB = max(cbR, csR), max(cbG, csG), max(cbB, csB)
	case core.CompositeColorDodge:
		bR = blendColorDodge(cbR, csR)
		bG = blendColorDodge(cbG, csG)
		bB = blendColorDodge(cbB, csB)
	case core.CompositeColorBurn:
		bR = blendColorBurn(cbR, csR)
		bG = blendColorBurn(cbG, csG)
		bB = blendColorBurn(cbB, csB)
	case core.CompositeHardLight:
		bR = blendHardLight(cbR, csR)
		bG = blendHardLight(cbG, csG)
		bB = blendHardLight(cbB, csB)
	case core.CompositeSoftLight:
		bR = blendSoftLight(cbR, csR)
		bG = blendSoftLight(cbG, csG)
		bB = blendSoftLight(cbB, csB)
	case core.CompositeDifference:
		bR = math.Abs(cbR - csR)
		bG = math.Abs(cbG - csG)
		bB = math.Abs(cbB - csB)
	case core.CompositeExclusion:
		bR = cbR + csR - 2*cbR*csR
		bG = cbG + csG - 2*cbG*csG
		bB = cbB + csB - 2*cbB*csB
	case core.CompositeHue:
		sr0, sg0, sb0 := setSat(csR, csG, csB, sat(cbR, cbG, cbB))
		bR, bG, bB = setLum(sr0, sg0, sb0, lum(cbR, cbG, cbB))
	case core.CompositeSaturation:
		sr0, sg0, sb0 := setSat(cbR, cbG, cbB, sat(csR, csG, csB))
		bR, bG, bB = setLum(sr0, sg0, sb0, lum(cbR, cbG, cbB))
	case core.CompositeColor:
		bR, bG, bB = setLum(csR, csG, csB, lum(cbR, cbG, cbB))
	case core.CompositeLuminosity:
		bR, bG, bB = setLum(cbR, cbG, cbB, lum(csR, csG, csB))
	default:
		// Unknown op falls back to SourceOver.
		fb := 1 - sa
		return sr + dr*fb, sg + dg*fb, sb + db*fb, sa + da*fb
	}

	// W3C §10.1 general premultiplied compositing:
	// co = sr*(1 - da) + dr*(1 - sa) + sa*da*B(Cb, Cs)
	// ao = sa + da*(1 - sa)
	invDa := 1 - da
	invSa := 1 - sa
	sada := sa * da
	or = sr*invDa + dr*invSa + sada*clamp01(bR)
	og = sg*invDa + dg*invSa + sada*clamp01(bG)
	ob = sb*invDa + db*invSa + sada*clamp01(bB)
	oa = sa + da*invSa
	return or, og, ob, oa
}

func blendHardLight(cb, cs float64) float64 {
	if cs <= 0.5 {
		return 2 * cb * cs
	}
	return 1 - 2*(1-cb)*(1-cs)
}

func blendColorDodge(cb, cs float64) float64 {
	if cb <= 0 {
		return 0
	}
	if cs >= 1 {
		return 1
	}
	return min(1, cb/(1-cs))
}

func blendColorBurn(cb, cs float64) float64 {
	if cb >= 1 {
		return 1
	}
	if cs <= 0 {
		return 0
	}
	return 1 - min(1, (1-cb)/cs)
}

func blendSoftLight(cb, cs float64) float64 {
	if cs <= 0.5 {
		return cb - (1-2*cs)*cb*(1-cb)
	}
	var d float64
	if cb <= 0.25 {
		d = ((16*cb-12)*cb + 4) * cb
	} else {
		d = math.Sqrt(cb)
	}
	return cb + (2*cs-1)*(d-cb)
}

func lum(r, g, b float64) float64 {
	return 0.3*r + 0.59*g + 0.11*b
}

func clipColor(r, g, b float64) (float64, float64, float64) {
	l := lum(r, g, b)
	n := min(r, g, b)
	x := max(r, g, b)
	if n < 0 {
		denom := l - n
		if denom > 0 {
			r = l + ((r-l)*l)/denom
			g = l + ((g-l)*l)/denom
			b = l + ((b-l)*l)/denom
		} else {
			r, g, b = l, l, l
		}
	}
	if x > 1 {
		denom := x - l
		if denom > 0 {
			r = l + ((r-l)*(1-l))/denom
			g = l + ((g-l)*(1-l))/denom
			b = l + ((b-l)*(1-l))/denom
		} else {
			r, g, b = l, l, l
		}
	}
	return clamp01(r), clamp01(g), clamp01(b)
}

func setLum(r, g, b, l float64) (float64, float64, float64) {
	d := l - lum(r, g, b)
	return clipColor(r+d, g+d, b+d)
}

func sat(r, g, b float64) float64 {
	return max(r, g, b) - min(r, g, b)
}

func setSat(r, g, b, s float64) (float64, float64, float64) {
	c := [3]float64{r, g, b}
	iMin, iMid, iMax := 0, 1, 2
	if c[iMin] > c[iMid] {
		iMin, iMid = iMid, iMin
	}
	if c[iMid] > c[iMax] {
		iMid, iMax = iMax, iMid
	}
	if c[iMin] > c[iMid] {
		iMin, iMid = iMid, iMin
	}
	if c[iMax] > c[iMin] {
		c[iMid] = ((c[iMid] - c[iMin]) * s) / (c[iMax] - c[iMin])
		c[iMax] = s
	} else {
		c[iMid] = 0
		c[iMax] = 0
	}
	c[iMin] = 0
	return c[0], c[1], c[2]
}

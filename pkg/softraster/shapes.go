package softraster

import (
	"image"
	"math"
	"unicode/utf8"

	"github.com/nsgo-dev/nsgo/core"
)

func (m affine) scale() float64 {
	s := math.Sqrt(math.Hypot(m.a, m.b) * math.Hypot(m.c, m.d))
	if math.IsNaN(s) || math.IsInf(s, 0) || s <= 0 {
		return 1
	}
	return s
}

func scaleDashPattern(dash []float64, scale float64) []float64 {
	if len(dash) == 0 {
		return nil
	}
	out := make([]float64, len(dash))
	for i, v := range dash {
		out[i] = v * scale
	}
	return out
}

func clampIntRange(v float64, lo, hi int) int {
	if math.IsNaN(v) || v <= float64(lo) {
		return lo
	}
	if v >= float64(hi) {
		return hi
	}
	return int(v)
}

func buildRoundRectSub(m affine, x, y, w, h, r float64) (pathSub, bool) {
	x, y, w, h = normalizeRect(x, y, w, h)
	if w <= 0 || h <= 0 {
		return pathSub{}, false
	}
	if math.IsNaN(r) || r < 0 {
		r = 0
	}
	r = min(r, min(w/2, h/2))
	if r <= 0 {
		p0x, p0y := m.apply(x, y)
		p1x, p1y := m.apply(x+w, y)
		p2x, p2y := m.apply(x+w, y+h)
		p3x, p3y := m.apply(x, y+h)
		return pathSub{pts: []pathPt{{p0x, p0y}, {p1x, p1y}, {p2x, p2y}, {p3x, p3y}}, closed: true}, true
	}
	cornerSteps := max(6, min(32, int(math.Ceil(r*m.scale()/2))))
	pts := make([]pathPt, 0, 4*(cornerSteps+1))
	addCorner := func(cx, cy, a0, a1 float64) {
		for i := 0; i <= cornerSteps; i++ {
			a := a0 + (a1-a0)*float64(i)/float64(cornerSteps)
			px, py := m.apply(cx+r*math.Cos(a), cy+r*math.Sin(a))
			pts = append(pts, pathPt{x: px, y: py})
		}
	}
	addCorner(x+w-r, y+r, -math.Pi/2, 0)
	addCorner(x+w-r, y+h-r, 0, math.Pi/2)
	addCorner(x+r, y+h-r, math.Pi/2, math.Pi)
	addCorner(x+r, y+r, math.Pi, 1.5*math.Pi)
	return pathSub{pts: pts, closed: true}, true
}

func buildArcPoints(m affine, cx, cy, rx, ry, a0, a1 float64, ccw bool) []pathPt {
	if rx <= 0 || ry <= 0 {
		return nil
	}
	sweep := a1 - a0
	if ccw {
		if sweep > 0 {
			sweep -= 2 * math.Pi * math.Ceil(sweep/(2*math.Pi))
		}
	} else {
		if sweep < 0 {
			sweep += 2 * math.Pi * math.Ceil(-sweep/(2*math.Pi))
		}
	}
	if math.Abs(sweep) > 2*math.Pi {
		if ccw {
			sweep = -2 * math.Pi
		} else {
			sweep = 2 * math.Pi
		}
	}
	steps := max(12, min(64, int(math.Ceil(math.Abs(sweep)*max(rx, ry)*m.scale()/2))))
	pts := make([]pathPt, 0, steps+1)
	for i := 0; i <= steps; i++ {
		a := a0 + sweep*float64(i)/float64(steps)
		px, py := m.apply(cx+rx*math.Cos(a), cy+ry*math.Sin(a))
		pts = append(pts, pathPt{x: px, y: py})
	}
	return pts
}

func strokePolygonsDashed(dst *image.RGBA, clip *clipMask, subs []pathSub, lineWidth float64, dash []float64, sr, sg, sb, sa float64, composite core.CompositeOp) {
	if len(dash) == 0 || lineWidth <= 0 {
		strokePolygons(dst, clip, subs, lineWidth, sr, sg, sb, sa, composite)
		return
	}
	var dashedSubs []pathSub
	for _, sub := range subs {
		n := len(sub.pts)
		if n < 2 {
			continue
		}
		segCount := n - 1
		if sub.closed {
			segCount = n
		}
		dashIdx := 0
		rem := dash[0]
		drawing := true
		var active []pathPt

		flush := func() {
			if len(active) >= 2 {
				dashedSubs = append(dashedSubs, pathSub{pts: active})
			}
			active = nil
		}

		for i := range segCount {
			p0 := sub.pts[i]
			p1 := sub.pts[(i+1)%n]
			dx, dy := p1.x-p0.x, p1.y-p0.y
			segLen := math.Hypot(dx, dy)
			if segLen <= 1e-9 {
				continue
			}
			pos := 0.0
			for pos < segLen-1e-9 {
				step := min(rem, segLen-pos)
				t0 := pos / segLen
				t1 := (pos + step) / segLen
				a := pathPt{x: p0.x + dx*t0, y: p0.y + dy*t0}
				b := pathPt{x: p0.x + dx*t1, y: p0.y + dy*t1}
				if drawing {
					if len(active) == 0 {
						active = append(active, a)
					}
					active = append(active, b)
				}
				pos += step
				rem -= step
				if rem <= 1e-9 {
					if drawing {
						flush()
					}
					dashIdx = (dashIdx + 1) % len(dash)
					rem = dash[dashIdx]
					drawing = !drawing
				}
			}
		}
		flush()
	}
	strokePolygons(dst, clip, dashedSubs, lineWidth, sr, sg, sb, sa, composite)
}

var bitmapGlyph5x7 = map[rune][7]uint8{
	' ': {0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00},
	'!': {0x04, 0x04, 0x04, 0x04, 0x04, 0x00, 0x04},
	'"': {0x0A, 0x0A, 0x00, 0x00, 0x00, 0x00, 0x00},
	'+': {0x00, 0x04, 0x04, 0x1F, 0x04, 0x04, 0x00},
	'-': {0x00, 0x00, 0x00, 0x1F, 0x00, 0x00, 0x00},
	'.': {0x00, 0x00, 0x00, 0x00, 0x00, 0x0C, 0x0C},
	'/': {0x01, 0x01, 0x02, 0x04, 0x08, 0x10, 0x10},
	'0': {0x0E, 0x11, 0x13, 0x15, 0x19, 0x11, 0x0E},
	'1': {0x04, 0x0C, 0x04, 0x04, 0x04, 0x04, 0x0E},
	'2': {0x0E, 0x11, 0x01, 0x02, 0x04, 0x08, 0x1F},
	'3': {0x1F, 0x02, 0x04, 0x02, 0x01, 0x11, 0x0E},
	'4': {0x02, 0x06, 0x0A, 0x12, 0x1F, 0x02, 0x02},
	'5': {0x1F, 0x10, 0x1E, 0x01, 0x01, 0x11, 0x0E},
	'6': {0x06, 0x08, 0x10, 0x1E, 0x11, 0x11, 0x0E},
	'7': {0x1F, 0x01, 0x02, 0x04, 0x08, 0x08, 0x08},
	'8': {0x0E, 0x11, 0x11, 0x0E, 0x11, 0x11, 0x0E},
	'9': {0x0E, 0x11, 0x11, 0x0F, 0x01, 0x02, 0x0C},
	':': {0x00, 0x04, 0x04, 0x00, 0x04, 0x04, 0x00},
	'(': {0x02, 0x04, 0x08, 0x08, 0x08, 0x04, 0x02},
	')': {0x08, 0x04, 0x02, 0x02, 0x02, 0x04, 0x08},
	'_': {0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x1F},
	'A': {0x0E, 0x11, 0x11, 0x1F, 0x11, 0x11, 0x11},
	'B': {0x1E, 0x11, 0x11, 0x1E, 0x11, 0x11, 0x1E},
	'C': {0x0E, 0x11, 0x10, 0x10, 0x10, 0x11, 0x0E},
	'D': {0x1E, 0x11, 0x11, 0x11, 0x11, 0x11, 0x1E},
	'E': {0x1F, 0x10, 0x10, 0x1E, 0x10, 0x10, 0x1F},
	'F': {0x1F, 0x10, 0x10, 0x1E, 0x10, 0x10, 0x10},
	'G': {0x0E, 0x11, 0x10, 0x17, 0x11, 0x11, 0x0F},
	'H': {0x11, 0x11, 0x11, 0x1F, 0x11, 0x11, 0x11},
	'I': {0x0E, 0x04, 0x04, 0x04, 0x04, 0x04, 0x0E},
	'J': {0x07, 0x02, 0x02, 0x02, 0x02, 0x12, 0x0C},
	'K': {0x11, 0x12, 0x14, 0x18, 0x14, 0x12, 0x11},
	'L': {0x10, 0x10, 0x10, 0x10, 0x10, 0x10, 0x1F},
	'M': {0x11, 0x1B, 0x15, 0x15, 0x11, 0x11, 0x11},
	'N': {0x11, 0x19, 0x15, 0x13, 0x11, 0x11, 0x11},
	'O': {0x0E, 0x11, 0x11, 0x11, 0x11, 0x11, 0x0E},
	'P': {0x1E, 0x11, 0x11, 0x1E, 0x10, 0x10, 0x10},
	'Q': {0x0E, 0x11, 0x11, 0x11, 0x15, 0x12, 0x0D},
	'R': {0x1E, 0x11, 0x11, 0x1E, 0x14, 0x12, 0x11},
	'S': {0x0F, 0x10, 0x10, 0x0E, 0x01, 0x01, 0x1E},
	'T': {0x1F, 0x04, 0x04, 0x04, 0x04, 0x04, 0x04},
	'U': {0x11, 0x11, 0x11, 0x11, 0x11, 0x11, 0x0E},
	'V': {0x11, 0x11, 0x11, 0x11, 0x11, 0x0A, 0x04},
	'W': {0x11, 0x11, 0x11, 0x15, 0x15, 0x1B, 0x11},
	'X': {0x11, 0x11, 0x0A, 0x04, 0x0A, 0x11, 0x11},
	'Y': {0x11, 0x11, 0x0A, 0x04, 0x04, 0x04, 0x04},
	'Z': {0x1F, 0x01, 0x02, 0x04, 0x08, 0x10, 0x1F},
	'a': {0x00, 0x00, 0x0E, 0x01, 0x0F, 0x11, 0x0F},
	'b': {0x10, 0x10, 0x1E, 0x11, 0x11, 0x11, 0x1E},
	'c': {0x00, 0x00, 0x0E, 0x10, 0x10, 0x11, 0x0E},
	'd': {0x01, 0x01, 0x0F, 0x11, 0x11, 0x11, 0x0F},
	'e': {0x00, 0x00, 0x0E, 0x11, 0x1F, 0x10, 0x0E},
	'f': {0x06, 0x08, 0x1E, 0x08, 0x08, 0x08, 0x08},
	'g': {0x00, 0x00, 0x0F, 0x11, 0x0F, 0x01, 0x0E},
	'h': {0x10, 0x10, 0x1E, 0x11, 0x11, 0x11, 0x11},
	'i': {0x04, 0x00, 0x0C, 0x04, 0x04, 0x04, 0x0E},
	'j': {0x02, 0x00, 0x06, 0x02, 0x02, 0x12, 0x0C},
	'k': {0x10, 0x10, 0x12, 0x14, 0x18, 0x14, 0x12},
	'l': {0x0C, 0x04, 0x04, 0x04, 0x04, 0x04, 0x0E},
	'm': {0x00, 0x00, 0x1A, 0x15, 0x15, 0x15, 0x15},
	'n': {0x00, 0x00, 0x1E, 0x11, 0x11, 0x11, 0x11},
	'o': {0x00, 0x00, 0x0E, 0x11, 0x11, 0x11, 0x0E},
	'p': {0x00, 0x00, 0x1E, 0x11, 0x1E, 0x10, 0x10},
	'q': {0x00, 0x00, 0x0F, 0x11, 0x0F, 0x01, 0x01},
	'r': {0x00, 0x00, 0x16, 0x19, 0x10, 0x10, 0x10},
	's': {0x00, 0x00, 0x0F, 0x10, 0x0E, 0x01, 0x1E},
	't': {0x08, 0x08, 0x1E, 0x08, 0x08, 0x09, 0x06},
	'u': {0x00, 0x00, 0x11, 0x11, 0x11, 0x13, 0x0D},
	'v': {0x00, 0x00, 0x11, 0x11, 0x11, 0x0A, 0x04},
	'w': {0x00, 0x00, 0x11, 0x11, 0x15, 0x15, 0x0A},
	'x': {0x00, 0x00, 0x11, 0x0A, 0x04, 0x0A, 0x11},
	'y': {0x00, 0x00, 0x11, 0x11, 0x0F, 0x01, 0x0E},
	'z': {0x00, 0x00, 0x1F, 0x02, 0x04, 0x08, 0x1F},
	'→': {0x00, 0x04, 0x02, 0x1F, 0x02, 0x04, 0x00},
	'×': {0x00, 0x11, 0x0A, 0x04, 0x0A, 0x11, 0x00},
	'·': {0x00, 0x00, 0x00, 0x04, 0x00, 0x00, 0x00},
}

var bitmapTofu5x7 = [7]uint8{0x1F, 0x11, 0x15, 0x15, 0x15, 0x11, 0x1F}

func drawBitmapText(dst *image.RGBA, clip *clipMask, x, y int, text string, sr, sg, sb, sa float64, scale int, composite core.CompositeOp) {
	b := dst.Bounds()
	w, h := b.Dx(), b.Dy()
	cx := x
	for _, ch := range text {
		glyph, ok := bitmapGlyph5x7[ch]
		if !ok {
			if ch >= 'a' && ch <= 'z' {
				glyph = bitmapGlyph5x7[ch-'a'+'A']
			} else {
				glyph = bitmapTofu5x7
			}
		}
		for row := range 7 {
			bits := glyph[row]
			for col := range 5 {
				if bits&(1<<(4-col)) == 0 {
					continue
				}
				for dy := range scale {
					py := y + row*scale + dy
					if py < 0 || py >= h {
						continue
					}
					for dx := range scale {
						px := cx + col*scale + dx
						if px < 0 || px >= w {
							continue
						}
						blend(dst, clip, px, py, sr, sg, sb, sa, composite)
					}
				}
			}
		}
		cx += 6 * scale
	}
}

func drawBitmapTextStyled(dst *image.RGBA, clip *clipMask, x, y int, text string, sr, sg, sb, sa float64, scale, strokeRadius int, blur float64, composite core.CompositeOp) {
	if strokeRadius <= 0 && blur <= 0 {
		drawBitmapText(dst, clip, x, y, text, sr, sg, sb, sa, scale, composite)
		return
	}
	runes := utf8.RuneCountInString(text)
	if runes == 0 {
		return
	}
	blurRadius := 0
	if blur > 0 {
		blurRadius = max(1, int(math.Ceil(blur*1.5)))
	}
	pad := max(0, strokeRadius) + blurRadius
	baseW := runes*6*scale - scale
	baseH := 7 * scale
	mw := baseW + 2*pad
	mh := baseH + 2*pad
	mask := make([]float64, mw*mh)

	cx := pad
	for _, ch := range text {
		glyph, ok := bitmapGlyph5x7[ch]
		if !ok {
			if ch >= 'a' && ch <= 'z' {
				glyph = bitmapGlyph5x7[ch-'a'+'A']
			} else {
				glyph = bitmapTofu5x7
			}
		}
		for row := range 7 {
			bits := glyph[row]
			for col := range 5 {
				if bits&(1<<(4-col)) == 0 {
					continue
				}
				for dy := range scale {
					py := pad + row*scale + dy
					for dx := range scale {
						px := cx + col*scale + dx
						mask[py*mw+px] = 1
					}
				}
			}
		}
		cx += 6 * scale
	}

	if strokeRadius > 0 {
		dilated := make([]float64, len(mask))
		r2 := (float64(strokeRadius) + 0.42) * (float64(strokeRadius) + 0.42)
		for my := range mh {
			for mx := range mw {
				if mask[my*mw+mx] == 0 {
					continue
				}
				for oy := -strokeRadius; oy <= strokeRadius; oy++ {
					ny := my + oy
					if ny < 0 || ny >= mh {
						continue
					}
					for ox := -strokeRadius; ox <= strokeRadius; ox++ {
						if float64(ox*ox+oy*oy) > r2 {
							continue
						}
						nx := mx + ox
						if nx < 0 || nx >= mw {
							continue
						}
						dilated[ny*mw+nx] = 1
					}
				}
			}
		}
		mask = dilated
	}

	if blurRadius > 0 {
		sigma := max(0.5, blur/2)
		kernel := make([]float64, 2*blurRadius+1)
		var sum float64
		for k := -blurRadius; k <= blurRadius; k++ {
			w := math.Exp(-float64(k*k) / (2 * sigma * sigma))
			kernel[k+blurRadius] = w
			sum += w
		}
		for i := range kernel {
			kernel[i] /= sum
		}
		tmp := make([]float64, len(mask))
		for my := range mh {
			rowOff := my * mw
			for mx := range mw {
				var acc float64
				for k := -blurRadius; k <= blurRadius; k++ {
					nx := mx + k
					if nx >= 0 && nx < mw {
						acc += mask[rowOff+nx] * kernel[k+blurRadius]
					}
				}
				tmp[rowOff+mx] = acc
			}
		}
		blurred := make([]float64, len(mask))
		for my := range mh {
			for mx := range mw {
				var acc float64
				for k := -blurRadius; k <= blurRadius; k++ {
					ny := my + k
					if ny >= 0 && ny < mh {
						acc += tmp[ny*mw+mx] * kernel[k+blurRadius]
					}
				}
				blurred[my*mw+mx] = acc
			}
		}
		mask = blurred
	}

	b := dst.Bounds()
	w, h := b.Dx(), b.Dy()
	ox, oy := x-pad, y-pad
	for my := range mh {
		py := oy + my
		if py < 0 || py >= h {
			continue
		}
		for mx := range mw {
			cov := mask[my*mw+mx]
			if cov <= 0 {
				continue
			}
			px := ox + mx
			if px < 0 || px >= w {
				continue
			}
			blend(dst, clip, px, py, sr*cov, sg*cov, sb*cov, sa*cov, composite)
		}
	}
}

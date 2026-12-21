package postfx

import (
	"bytes"
	"fmt"
	"image"
	"image/draw"
	_ "image/png"
	"maps"
	"math"
	"reflect"
	"slices"
	"sync"

	"github.com/nsgo-dev/nsgo/core"
)

var (
	refTablesOnce  sync.Once
	inv255LUT      [256]float64
	builtinRefPrep map[uintptr]func(in Input, u core.Uniforms) func(x, y float64) [4]float64
	bloomRefPtr    uintptr
)

func ensureRefTables() {
	refTablesOnce.Do(func() {
		for i := range 256 {
			inv255LUT[i] = float64(i) / 255
		}
		bloomRefPtr = reflect.ValueOf(bloomReference).Pointer()
		builtinRefPrep = map[uintptr]func(in Input, u core.Uniforms) func(x, y float64) [4]float64{
			bloomRefPtr:                                             prepareBloomRef,
			reflect.ValueOf(crtReference).Pointer():                 prepareCRTRef,
			reflect.ValueOf(shakeReference).Pointer():               prepareShakeRef,
			reflect.ValueOf(vignetteReference).Pointer():            prepareVignetteRef,
			reflect.ValueOf(flashReference).Pointer():               prepareFlashRef,
			reflect.ValueOf(chromaticAberrationReference).Pointer(): prepareChromaticRef,
			reflect.ValueOf(lensDistortionReference).Pointer():      prepareLensDistortionRef,
			reflect.ValueOf(filmGrainReference).Pointer():           prepareFilmGrainRef,
			reflect.ValueOf(paletteSwapReference).Pointer():         preparePaletteSwapRef,
			reflect.ValueOf(paletteRampReference).Pointer():         preparePaletteRampRef,
		}
	})
}

// Input is what an effect's Reference reads: the pass before it, or the frame for the first, as Input and InputSize read them in its source, plus the effect's extra texture as Texture and TextureSize read it.
type Input struct {
	at     func(x, y float64) [4]float64
	w, h   float64
	texAt  func(x, y float64) [4]float64
	tw, th float64
}

// At returns the premultiplied color of the input at (x, y), in the frame's pixels: for the frame, the pixel under the point, transparent outside it.
func (in Input) At(x, y float64) [4]float64 { return in.at(x, y) }

// Size returns the frame's size in pixels.
func (in Input) Size() (w, h float64) { return in.w, in.h }

// TextureAt returns the premultiplied color of the effect's extra texture at (x, y), in its pixels: the pixel under the point, transparent outside it, as Texture(pos) reads it in its source.
func (in Input) TextureAt(x, y float64) [4]float64 {
	if in.texAt == nil {
		return [4]float64{}
	}
	return in.texAt(x, y)
}

// TextureSize returns the size of the effect's extra texture in pixels, as TextureSize() reads it in its source.
func (in Input) TextureSize() (w, h float64) { return in.tw, in.th }

// Reference draws frame through the chain on the CPU into a picture of width by height pixels, with each effect's Reference, as View draws it on the GPU into a box of that many pixels with the same uniforms: each pixel's center is mapped onto the frame and drawn by the last effect. perEffect[i] is effect i's uniforms, as Chain.Uniforms and View.Uniforms take them. It is the picture a test compares a chain's output with, and a screenshot of it where no GPU draws. Colors are clamped to 0 to 1 and rounded to 8 bits.
//
// It returns an error when an effect has no Reference, when perEffect names a uniform an effect does not declare or has more entries than the chain has effects, when a textured effect's Texture has neither Pixels nor Data, and for a uniform set to an AnimatedNode other than a core.Constant, whose value only the platform knows.
func (c *Chain) Reference(frame *image.RGBA, width, height int, perEffect []core.Uniforms) (*image.RGBA, error) {
	return c.ReferenceWithTextures(frame, width, height, perEffect, nil)
}

// ReferenceWithTextures is Reference with per-effect texture overrides, as View.Textures and Chain.Images take them: a non-zero entry in textures[i] replaces effect i's own Texture.
func (c *Chain) ReferenceWithTextures(frame *image.RGBA, width, height int, perEffect []core.Uniforms, textures []core.ImageSource) (*image.RGBA, error) {
	for i, e := range c.effects {
		if e.Reference == nil {
			return nil, fmt.Errorf("postfx: %s has no Reference", e.label(i))
		}
	}
	if len(perEffect) > len(c.effects) {
		return nil, fmt.Errorf("postfx: uniforms for %d effects, but the chain has %d", len(perEffect), len(c.effects))
	}
	if len(textures) > len(c.effects) {
		return nil, fmt.Errorf("postfx: textures for %d effects, but the chain has %d", len(textures), len(c.effects))
	}
	for i, u := range perEffect {
		allowed := c.uniforms[i]
		bad := false
		for name, val := range u {
			if !allowed[name] || animated(val) {
				bad = true
				break
			}
		}
		if bad {
			for _, name := range slices.Sorted(maps.Keys(u)) {
				if !allowed[name] {
					return nil, fmt.Errorf("postfx: %s has no uniform %s", c.effects[i].label(i), name)
				}
				if animated(u[name]) {
					return nil, fmt.Errorf("postfx: %s: uniform %s follows an animated node, whose value only the platform knows", c.effects[i].label(i), name)
				}
			}
		}
	}
	if len(c.stages) > 0 {
		for i, e := range c.effects {
			if i < len(textures) && !isZeroImageSource(textures[i]) && c.texSlots[i] == 0 {
				return nil, fmt.Errorf("postfx: %s reads no texture", e.label(i))
			}
		}
		if width <= 0 || height <= 0 {
			return image.NewRGBA(image.Rect(0, 0, max(width, 0), max(height, 0))), nil
		}
		return c.referenceMultiPass(frame, width, height, perEffect, textures)
	}
	var resolvedTex []*image.RGBA
	if c.texCount > 0 || len(textures) > 0 {
		resolvedTex = make([]*image.RGBA, len(c.effects))
		for i, e := range c.effects {
			var override core.ImageSource
			if i < len(textures) {
				override = textures[i]
			}
			if !isZeroImageSource(override) && c.texSlots[i] == 0 {
				return nil, fmt.Errorf("postfx: %s reads no texture", e.label(i))
			}
			if c.texSlots[i] == 0 {
				continue
			}
			src := e.Texture
			if !isZeroImageSource(override) {
				src = override
			}
			tex, err := resolveTexture(src)
			if err != nil {
				return nil, fmt.Errorf("postfx: %s: %w", e.label(i), err)
			}
			resolvedTex[i] = tex
		}
	}
	out := image.NewRGBA(image.Rect(0, 0, max(width, 0), max(height, 0)))
	if width <= 0 || height <= 0 {
		return out, nil
	}
	var fw, fh float64
	if frame != nil {
		fw, fh = float64(frame.Rect.Dx()), float64(frame.Rect.Dy())
	}

	ensureRefTables()
	// Fast whole-frame path for a single Bloom pass directly over frame.
	if len(c.effects) == 1 && reflect.ValueOf(c.effects[0].Reference).Pointer() == bloomRefPtr {
		var u core.Uniforms
		if len(perEffect) > 0 {
			u = perEffect[0]
		}
		renderBloomFrame(frame, out, u, width, height, fw, fh)
		return out, nil
	}

	in := Input{at: framePixel(frame), w: fw, h: fh}
	for i, e := range c.effects {
		var u core.Uniforms
		if i < len(perEffect) {
			u = perEffect[i]
		}
		prev, ref := in, e.Reference
		if resolvedTex != nil && resolvedTex[i] != nil {
			tex := resolvedTex[i]
			prev.texAt = framePixel(tex)
			prev.tw = float64(tex.Rect.Dx())
			prev.th = float64(tex.Rect.Dy())
		} else {
			prev.texAt, prev.tw, prev.th = nil, 0, 0
		}
		if prep, ok := builtinRefPrep[reflect.ValueOf(ref).Pointer()]; ok {
			in = Input{at: prep(prev, u), w: fw, h: fh}
		} else {
			in = Input{at: func(x, y float64) [4]float64 { return ref(prev, u, x, y) }, w: fw, h: fh}
		}
	}
	sx, sy := fw/float64(width), fh/float64(height)
	at := in.at
	outPix := out.Pix
	outStride := out.Stride
	for py := range height {
		row := outPix[py*outStride : py*outStride+width*4]
		fy := (float64(py) + 0.5) * sy
		for px := range width {
			c := at((float64(px)+0.5)*sx, fy)
			off := px * 4
			row[off+0] = to8(c[0])
			row[off+1] = to8(c[1])
			row[off+2] = to8(c[2])
			row[off+3] = to8(c[3])
		}
	}
	return out, nil
}

// resolveTexture returns the premultiplied RGBA pixels of src for Reference, decoding embedded image bytes when Pixels is nil.
func resolveTexture(src core.ImageSource) (*image.RGBA, error) {
	if src.Pixels != nil {
		return src.Pixels, nil
	}
	if len(src.Data) > 0 {
		img, _, err := image.Decode(bytes.NewReader(src.Data))
		if err != nil {
			return nil, fmt.Errorf("decode texture: %w", err)
		}
		if rgba, ok := img.(*image.RGBA); ok {
			return rgba, nil
		}
		b := img.Bounds()
		rgba := image.NewRGBA(image.Rect(0, 0, b.Dx(), b.Dy()))
		draw.Draw(rgba, rgba.Rect, img, b.Min, draw.Src)
		return rgba, nil
	}
	if isZeroImageSource(src) {
		return nil, nil
	}
	return nil, fmt.Errorf("texture %q has no Pixels or Data for Reference", src.URI)
}

// framePixel reads frame's pixel under a point, premultiplied from 0 to 1, transparent outside it, as image0At reads the frame's texture.
func framePixel(frame *image.RGBA) func(x, y float64) [4]float64 {
	if frame == nil {
		return func(_, _ float64) [4]float64 { return [4]float64{} }
	}
	pix := frame.Pix
	stride := frame.Stride
	dx := frame.Rect.Dx()
	dy := frame.Rect.Dy()
	fdx, fdy := float64(dx), float64(dy)
	return func(x, y float64) [4]float64 {
		// Reject NaN, negative, and out-of-bounds in one check; for x,y >= 0, int truncation equals math.Floor.
		if !(x >= 0 && x < fdx && y >= 0 && y < fdy) {
			return [4]float64{}
		}
		i := int(y)*stride + int(x)*4
		return [4]float64{
			inv255LUT[pix[i+0]],
			inv255LUT[pix[i+1]],
			inv255LUT[pix[i+2]],
			inv255LUT[pix[i+3]],
		}
	}
}

// to8 clamps v to 0 to 1 and rounds it to 8 bits.
func to8(v float64) uint8 {
	if !(v > 0) {
		return 0
	}
	if v >= 1 {
		return 255
	}
	return uint8(v*255 + 0.5)
}

func renderBloomFrame(frame, out *image.RGBA, u core.Uniforms, width, height int, fw, fh float64) {
	threshold, intensity, radius := Float(u, "Threshold"), Float(u, "Intensity"), Float(u, "Radius")
	if frame == nil {
		return
	}
	srcPix := frame.Pix
	srcStride := frame.Stride
	srcW := frame.Rect.Dx()
	srcH := frame.Rect.Dy()
	outPix := out.Pix
	outStride := out.Stride

	sx, sy := fw/float64(width), fh/float64(height)
	oneToOne := width == srcW && height == srcH

	if !(intensity > 0) {
		if oneToOne {
			for py := range height {
				copy(outPix[py*outStride:py*outStride+width*4], srcPix[py*srcStride:py*srcStride+width*4])
			}
			return
		}
		for py := range height {
			fy := (float64(py) + 0.5) * sy
			if !(fy >= 0 && fy < fh) {
				continue
			}
			sRow := int(fy) * srcStride
			oRow := py * outStride
			for px := range width {
				fx := (float64(px) + 0.5) * sx
				if !(fx >= 0 && fx < fw) {
					continue
				}
				si := sRow + int(fx)*4
				oi := oRow + px*4
				outPix[oi+0] = srcPix[si+0]
				outPix[oi+1] = srcPix[si+1]
				outPix[oi+2] = srcPix[si+2]
				outPix[oi+3] = srcPix[si+3]
			}
		}
		return
	}

	if !(threshold > 0) {
		threshold = 0
	}
	if threshold > 1 {
		threshold = 1
	}
	invRange := 1.0 / math.Max(1-threshold, 0.0001)
	scale := math.Min(intensity, 1000) / bloomWeights

	var tapDX, tapDY, tapW [16]float64
	var tapIX, tapIY [16]int
	finiteRadius := !math.IsNaN(radius) && !math.IsInf(radius, 0)
	for i, t := range bloomTaps {
		tapDX[i] = t.dx * radius
		tapDY[i] = t.dy * radius
		tapW[i] = t.weight
		if oneToOne && finiteRadius {
			tapIX[i] = int(math.Floor(0.5 + tapDX[i]))
			tapIY[i] = int(math.Floor(0.5 + tapDY[i]))
		}
	}

	if oneToOne && finiteRadius {
		for py := range height {
			sRow := py * srcStride
			oRow := py * outStride
			for px := range width {
				si := sRow + px*4
				r0, g0, b0, a0 := srcPix[si+0], srcPix[si+1], srcPix[si+2], srcPix[si+3]
				c0 := inv255LUT[r0]
				c1 := inv255LUT[g0]
				c2 := inv255LUT[b0]
				c3 := inv255LUT[a0]

				var glow0, glow1, glow2, glow3 float64
				if (r0 | g0 | b0) != 0 {
					l := 0.2126*c0 + 0.7152*c1 + 0.0722*c2
					if l > threshold {
						k := (l - threshold) * invRange
						if k > 1 {
							k = 1
						}
						kw := k * bloomCenterWeight
						glow0 = c0 * kw
						glow1 = c1 * kw
						glow2 = c2 * kw
						glow3 = c3 * kw
					}
				}
				for t := range 16 {
					tx := px + tapIX[t]
					ty := py + tapIY[t]
					if uint(tx) >= uint(srcW) || uint(ty) >= uint(srcH) {
						continue
					}
					ti := ty*srcStride + tx*4
					tr, tg, tb := srcPix[ti+0], srcPix[ti+1], srcPix[ti+2]
					if (tr | tg | tb) == 0 {
						continue
					}
					fc0, fc1, fc2 := inv255LUT[tr], inv255LUT[tg], inv255LUT[tb]
					l := 0.2126*fc0 + 0.7152*fc1 + 0.0722*fc2
					if l <= threshold {
						continue
					}
					k := (l - threshold) * invRange
					if k > 1 {
						k = 1
					}
					kw := k * tapW[t]
					glow0 += fc0 * kw
					glow1 += fc1 * kw
					glow2 += fc2 * kw
					glow3 += inv255LUT[srcPix[ti+3]] * kw
				}
				oi := oRow + px*4
				if glow0 == 0 && glow1 == 0 && glow2 == 0 && glow3 == 0 {
					outPix[oi+0] = r0
					outPix[oi+1] = g0
					outPix[oi+2] = b0
					outPix[oi+3] = a0
					continue
				}
				alpha := clamp01(c3 + glow3*scale)
				outPix[oi+0] = to8(math.Min(c0+glow0*scale, alpha))
				outPix[oi+1] = to8(math.Min(c1+glow1*scale, alpha))
				outPix[oi+2] = to8(math.Min(c2+glow2*scale, alpha))
				outPix[oi+3] = to8(alpha)
			}
		}
		return
	}

	at := prepareBloomRef(Input{at: framePixel(frame), w: fw, h: fh}, u)
	for py := range height {
		row := outPix[py*outStride : py*outStride+width*4]
		fy := (float64(py) + 0.5) * sy
		for px := range width {
			c := at((float64(px)+0.5)*sx, fy)
			off := px * 4
			row[off+0] = to8(c[0])
			row[off+1] = to8(c[1])
			row[off+2] = to8(c[2])
			row[off+3] = to8(c[3])
		}
	}
}

func prepareBloomRef(in Input, u core.Uniforms) func(x, y float64) [4]float64 {
	threshold, intensity, radius := Float(u, "Threshold"), Float(u, "Intensity"), Float(u, "Radius")
	at := in.at
	if !(intensity > 0) {
		return at
	}
	if !(threshold > 0) {
		threshold = 0
	}
	threshold = math.Min(threshold, 1)
	invRange := 1.0 / math.Max(1-threshold, 0.0001)
	scale := math.Min(intensity, 1000) / bloomWeights
	var tapDX, tapDY, tapW [16]float64
	for i, t := range bloomTaps {
		tapDX[i] = t.dx * radius
		tapDY[i] = t.dy * radius
		tapW[i] = t.weight
	}
	return func(x, y float64) [4]float64 {
		c := at(x, y)
		var g0, g1, g2, g3 float64
		if l := 0.2126*c[0] + 0.7152*c[1] + 0.0722*c[2]; l > threshold {
			k := clamp01((l-threshold)*invRange) * bloomCenterWeight
			g0, g1, g2, g3 = c[0]*k, c[1]*k, c[2]*k, c[3]*k
		}
		for i := range 16 {
			s := at(x+tapDX[i], y+tapDY[i])
			l := 0.2126*s[0] + 0.7152*s[1] + 0.0722*s[2]
			if l > threshold {
				k := clamp01((l-threshold)*invRange) * tapW[i]
				g0 += s[0] * k
				g1 += s[1] * k
				g2 += s[2] * k
				g3 += s[3] * k
			}
		}
		alpha := clamp01(c[3] + g3*scale)
		return [4]float64{
			math.Min(c[0]+g0*scale, alpha),
			math.Min(c[1]+g1*scale, alpha),
			math.Min(c[2]+g2*scale, alpha),
			alpha,
		}
	}
}

func prepareCRTRef(in Input, u core.Uniforms) func(x, y float64) [4]float64 {
	k := Float(u, "Curvature")
	if !(k > 0) {
		k = 0
	}
	if k > crtMaxCurvature {
		k = crtMaxCurvature
	}
	s := Float(u, "Scanlines")
	if !(s > 0) {
		s = 0
	}
	if s > 1 {
		s = 1
	}
	w, h := in.w, in.h
	if !(w > 0 && h > 0) {
		return in.at
	}
	at := in.at
	if k == 0 && s == 0 {
		return at
	}
	lines := Float(u, "Lines")
	if !(lines > 0) {
		lines = h
	}
	if lines > crtMaxLines {
		lines = crtMaxLines
	}
	invW, invH := 1.0/w, 1.0/h
	twoPiLines := 2 * math.Pi * lines
	return func(x, y float64) [4]float64 {
		sx, sy := x, y
		uvx, uvy := x*invW, y*invH
		if k > 0 {
			px, py := uvx*2-1, uvy*2-1
			wx, wy := px*(1+k*py*py), py*(1+k*px*px)
			uvx, uvy = wx*0.5+0.5, wy*0.5+0.5
			sx, sy = uvx*w, uvy*h
			if !(sx >= 0 && sx < w && sy >= 0 && sy < h) {
				return [4]float64{0, 0, 0, 1}
			}
		}
		c := at(sx, sy)
		if s > 0 {
			factor := 1 - s*(0.5-0.5*math.Sin(twoPiLines*uvy))
			c[0] *= factor
			c[1] *= factor
			c[2] *= factor
		}
		return c
	}
}

func prepareShakeRef(in Input, u core.Uniforms) func(x, y float64) [4]float64 {
	ox, oy := ShakeOffset(Float(u, "Amplitude"), Float(u, "Time"), Float(u, "Frequency"), vector(u, "Phase", 4))
	maxX, maxY := in.w-0.5, in.h-0.5
	at := in.at
	return func(x, y float64) [4]float64 {
		return at(math.Max(math.Min(x-ox, maxX), 0.5), math.Max(math.Min(y-oy, maxY), 0.5))
	}
}

func prepareVignetteRef(in Input, u core.Uniforms) func(x, y float64) [4]float64 {
	w, h := in.w, in.h
	hw, hh := w*0.5, h*0.5
	invHalfDiag := 1.0 / math.Max(math.Hypot(w, h)*0.5, 0.0001)
	radius := Float(u, "Radius")
	invSoft := 1.0 / math.Max(Float(u, "Softness"), 0.0001)
	strength := saturate(Float(u, "Strength"))
	color := vector(u, "Color", 3)
	cr, cg, cb := saturate(color[0]), saturate(color[1]), saturate(color[2])
	at := in.at
	if strength == 0 {
		return at
	}
	return func(x, y float64) [4]float64 {
		dx, dy := x-hw, y-hh
		d := math.Sqrt(dx*dx+dy*dy) * invHalfDiag
		t := saturate((d - radius) * invSoft)
		k := t * t * (3 - 2*t) * strength
		c := at(x, y)
		if k == 0 {
			return c
		}
		a := c[3]
		c[0] += (cr*a - c[0]) * k
		c[1] += (cg*a - c[1]) * k
		c[2] += (cb*a - c[2]) * k
		return c
	}
}

func prepareFlashRef(in Input, u core.Uniforms) func(x, y float64) [4]float64 {
	k := saturate(Float(u, "Amount"))
	at := in.at
	if k == 0 {
		return at
	}
	color := vector(u, "Color", 3)
	cr, cg, cb := saturate(color[0]), saturate(color[1]), saturate(color[2])
	return func(x, y float64) [4]float64 {
		c := at(x, y)
		c[0] += (cr - c[0]) * k
		c[1] += (cg - c[1]) * k
		c[2] += (cb - c[2]) * k
		c[3] += (1 - c[3]) * k
		return c
	}
}

func prepareChromaticRef(in Input, u core.Uniforms) func(x, y float64) [4]float64 {
	amt := Float(u, "Amount")
	w, h := in.w, in.h
	at := in.at
	if !(math.Abs(amt) < 1e30) || amt == 0 || !(w > 0 && h > 0) {
		return at
	}
	cv := vector(u, "Center", 2)
	cux, cuy := cv[0], cv[1]
	if !(math.Abs(cux) < 1e6 && math.Abs(cuy) < 1e6) || (cux == 0 && cuy == 0) {
		cux, cuy = 0.5, 0.5
	}
	cx, cy := cux*w, cuy*h
	halfDiag := math.Max(math.Hypot(w, h)*0.5, 0.0001)
	amtInvDiagSq := amt / (halfDiag * halfDiag)
	return func(x, y float64) [4]float64 {
		cg := at(x, y)
		dx, dy := x-cx, y-cy
		shift := clampRange((dx*dx+dy*dy)*amtInvDiagSq, -1e6, 1e6)
		cr := at(x+dx*shift, y+dy*shift)
		cb := at(x-dx*shift, y-dy*shift)
		a := saturate(cg[3])
		return [4]float64{
			clampRange(cr[0], 0, a),
			clampRange(cg[1], 0, a),
			clampRange(cb[2], 0, a),
			a,
		}
	}
}

func prepareLensDistortionRef(in Input, u core.Uniforms) func(x, y float64) [4]float64 {
	k1 := lensCoefficient(Float(u, "K1"))
	k2 := lensCoefficient(Float(u, "K2"))
	scale := Float(u, "Scale")
	if !(scale > 0) {
		scale = 1
	}
	scale = math.Min(math.Max(scale, lensMinScale), lensMaxScale)
	invScale := 1.0 / scale
	w, h := in.w, in.h
	cx, cy := w*0.5, h*0.5
	halfDiag := math.Max(math.Hypot(w, h)*0.5, 0.0001)
	invHalfDiagSq := 1.0 / (halfDiag * halfDiag)
	at := in.at
	return func(x, y float64) [4]float64 {
		dx, dy := x-cx, y-cy
		r2 := (dx*dx + dy*dy) * invHalfDiagSq
		factor := (1 + k1*r2 + k2*r2*r2) * invScale
		return at(cx+dx*factor, cy+dy*factor)
	}
}

func prepareFilmGrainRef(in Input, u core.Uniforms) func(x, y float64) [4]float64 {
	s := Float(u, "Strength")
	at := in.at
	if !(s > 0) {
		return at
	}
	if s > 1 {
		s = 1
	}
	cell := float32(Float(u, "Size"))
	if !(float64(cell) > 0 && float64(cell) < 1e30) {
		cell = 1
	}
	if cell < 0.001 {
		cell = 0.001
	}
	seed := float64(float32(Float(u, "Seed")))
	if !(math.Abs(seed) < 16777216) {
		seed = 0
	}
	frame := float64(float32(Float(u, "Frame")))
	if !(math.Abs(frame) < 16777216) {
		frame = 0
	}
	s0 := floorMod(math.Floor(seed), 4096)
	s1 := floorMod(math.Floor(seed/4096), 4096)
	f0 := floorMod(math.Floor(frame), 4096)
	f1 := floorMod(math.Floor(frame/4096), 4096)
	hasHigh := s1 != 0 || f1 != 0
	return func(x, y float64) [4]float64 {
		c := at(x, y)
		if !(c[3] > 0) {
			return c
		}
		qx := math.Floor(float64(float32(x) / cell))
		if !(math.Abs(qx) < 16777216) {
			qx = 0
		}
		qy := math.Floor(float64(float32(y) / cell))
		if !(math.Abs(qy) < 16777216) {
			qy = 0
		}
		cx := floorMod(qx, 4096)
		cy := floorMod(qy, 4096)
		h := grainMixCPU(cx)
		h = grainMixCPU(floorMod(h+cy, 4096))
		h = grainMixCPU(floorMod(h+s0, 4096))
		h = grainMixCPU(floorMod(h+f0, 4096))
		if hasHigh {
			h = grainMixCPU(floorMod(h+s1, 4096))
			h = grainMixCPU(floorMod(h+f1, 4096))
		}
		n := (h+0.5)/2048 - 1
		a := saturate(c[3])
		invA := 1.0 / c[3]
		delta := n * s
		return [4]float64{
			saturate(saturate(c[0]*invA)+delta) * a,
			saturate(saturate(c[1]*invA)+delta) * a,
			saturate(saturate(c[2]*invA)+delta) * a,
			a,
		}
	}
}

func preparePaletteSwapRef(in Input, u core.Uniforms) func(x, y float64) [4]float64 {
	amount := Float(u, "Amount")
	at := in.at
	if !(amount > 0) || !(in.tw >= 1 && in.th >= 1) {
		return at
	}
	n := min(int(in.tw), maxPaletteColors)
	maxRow := in.th - 1
	row := Float(u, "Row")
	if !(row > 0) {
		row = 0
	}
	if row > maxRow {
		row = maxRow
	}
	r0 := math.Floor(row)
	r1 := math.Min(r0+1, maxRow)
	frac := row - r0
	k := math.Min(amount, 1)
	uTol := Float(u, "Tolerance")

	type palKey struct {
		r, g, b float64
		dst     [4]float64
	}
	var keysBuf [64]palKey
	keys := keysBuf[:0]
	for i := range n {
		col := float64(i) + 0.5
		key := in.TextureAt(col, 0.5)
		if !(key[3] > 0) {
			continue
		}
		dst0 := in.TextureAt(col, r0+0.5)
		dst1 := in.TextureAt(col, r1+0.5)
		var dst [4]float64
		for ch := range 4 {
			dst[ch] = dst0[ch] + (dst1[ch]-dst0[ch])*frac
		}
		keys = append(keys, palKey{
			r:   clamp01(key[0] / key[3]),
			g:   clamp01(key[1] / key[3]),
			b:   clamp01(key[2] / key[3]),
			dst: dst,
		})
	}
	if len(keys) == 0 {
		return at
	}
	return func(x, y float64) [4]float64 {
		c := at(x, y)
		if !(c[3] > 0) {
			return c
		}
		ca := math.Min(c[3], 1)
		invA := 1.0 / c[3]
		r, g, b := clamp01(c[0]*invA), clamp01(c[1]*invA), clamp01(c[2]*invA)
		minTol := defaultPaletteTolerance / ca
		tol := uTol
		if !(tol > minTol) {
			tol = minTol
		}
		bestIdx := -1
		bestDist := 4.0
		for i := range keys {
			pk := &keys[i]
			dr := math.Abs(r - pk.r)
			if dr > tol {
				continue
			}
			dg := math.Abs(g - pk.g)
			if dg > tol {
				continue
			}
			db := math.Abs(b - pk.b)
			if db > tol {
				continue
			}
			d2 := dr*dr + dg*dg + db*db
			if d2 < bestDist {
				bestDist = d2
				bestIdx = i
				if d2 < 1e-9 {
					break
				}
			}
		}
		if bestIdx < 0 {
			return c
		}
		dst := keys[bestIdx].dst
		c[0] += (dst[0]*ca - c[0]) * k
		c[1] += (dst[1]*ca - c[1]) * k
		c[2] += (dst[2]*ca - c[2]) * k
		c[3] += (dst[3]*ca - c[3]) * k
		return c
	}
}

func preparePaletteRampRef(in Input, u core.Uniforms) func(x, y float64) [4]float64 {
	amount := Float(u, "Amount")
	at := in.at
	if !(amount > 0) || !(in.tw >= 1 && in.th >= 1) {
		return at
	}
	tw, th := in.tw, in.th
	maxRow := th - 1
	row := Float(u, "Row")
	if !(row > 0) {
		row = 0
	}
	if row > maxRow {
		row = maxRow
	}
	r0 := math.Floor(row)
	r1 := math.Min(r0+1, maxRow)
	frac := row - r0
	k := math.Min(amount, 1)
	n := int(tw)
	var rampBuf [64][4]float64
	var ramp [][4]float64
	if n <= len(rampBuf) {
		ramp = rampBuf[:n]
	} else {
		ramp = make([][4]float64, n)
	}
	for i := range n {
		col := float64(i) + 0.5
		dst0 := in.TextureAt(col, r0+0.5)
		dst1 := in.TextureAt(col, r1+0.5)
		for ch := range 4 {
			ramp[i][ch] = dst0[ch] + (dst1[ch]-dst0[ch])*frac
		}
	}
	twm1 := tw - 1
	return func(x, y float64) [4]float64 {
		c := at(x, y)
		if !(c[3] > 0) {
			return c
		}
		ca := math.Min(c[3], 1)
		invA := 1.0 / c[3]
		r, g, b := saturate(c[0]*invA), saturate(c[1]*invA), saturate(c[2]*invA)
		l := saturate(0.2126*r + 0.7152*g + 0.0722*b)
		idx := int(l*twm1 + 0.5)
		if idx >= n {
			idx = n - 1
		}
		dst := ramp[idx]
		c[0] += (dst[0]*ca - c[0]) * k
		c[1] += (dst[1]*ca - c[1]) * k
		c[2] += (dst[2]*ca - c[2]) * k
		c[3] += (dst[3]*ca - c[3]) * k
		return c
	}
}

// animated reports whether a uniform's value holds an AnimatedNode other than a core.Constant.
func animated(v any) bool {
	switch x := v.(type) {
	case core.Constant:
		return false
	case core.AnimatedNode:
		return true
	case []core.AnimatedNode:
		return slices.ContainsFunc(x, func(n core.AnimatedNode) bool { return animated(n) })
	case []any:
		return slices.ContainsFunc(x, animated)
	}
	return false
}

// Float returns the number uniform u sets name to, for an effect's Reference: any of Go's integer or float kinds, a bool as 0 or 1, or a core.Constant. It is 0 when u leaves name out or sets it to anything else, such as a vector, which a Reference reads from u itself.
func Float(u core.Uniforms, name string) float64 {
	switch x := u[name].(type) {
	case float64:
		return x
	case float32:
		return float64(x)
	case int:
		return float64(x)
	case int32:
		return float64(x)
	case int64:
		return float64(x)
	case uint:
		return float64(x)
	case uint32:
		return float64(x)
	case uint64:
		return float64(x)
	case bool:
		if x {
			return 1
		}
	case core.Constant:
		return float64(x)
	}
	return 0
}

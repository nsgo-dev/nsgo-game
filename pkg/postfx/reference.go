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
			reflect.ValueOf(gaussianBlurReference).Pointer():        prepareGaussianBlurRef,
			reflect.ValueOf(kawaseDownReference).Pointer():          prepareKawaseDownRef,
			reflect.ValueOf(kawaseUpReference).Pointer():            prepareKawaseUpRef,
			reflect.ValueOf(colorLUTReference).Pointer():            prepareColorLUTRef,
			reflect.ValueOf(colorMatrixReference).Pointer():         prepareColorMatrixRef,
			reflect.ValueOf(bloomExtractReference).Pointer():        prepareBloomExtractRef,
			reflect.ValueOf(bloomUpsampleReference).Pointer():       prepareBloomUpsampleRef,
			reflect.ValueOf(bloomCompositeReference).Pointer():      prepareBloomCompositeRef,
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
		_ = pix[i+3]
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

func prepareGaussianBlurRef(in Input, u core.Uniforms) func(x, y float64) [4]float64 {
	at := in.at
	r := Float(u, "Radius")
	w, h := in.w, in.h
	if !(r > 0) || !(r < 1e30) || !(w > 0 && h > 0) {
		return at
	}
	if r > blurMaxRadius {
		r = blurMaxRadius
	}
	dir := vector(u, "Direction", 2)
	dx, dy := dir[0], dir[1]
	if !(math.Abs(dx) < 1e30 && math.Abs(dy) < 1e30) || (dx == 0 && dy == 0) {
		dx, dy = 1, 0
	}
	maxD := math.Max(math.Abs(dx), math.Abs(dy))
	if !(maxD > 0.00001) {
		dx, dy = 1, 0
	} else {
		dx /= maxD
		dy /= maxD
		dLen := math.Sqrt(dx*dx + dy*dy)
		dx /= dLen
		dy /= dLen
	}
	step := 1.0
	if r > float64(blurTapHalf) {
		step = r / float64(blurTapHalf)
	}
	sigma := math.Max(r*0.5, 0.25)
	invTwoSigma2 := 0.5 / (sigma * sigma)
	maxX, maxY := math.Max(w-0.5, 0.5), math.Max(h-0.5, 0.5)

	const numTaps = blurTapHalf*2 + 1
	var tapDX, tapDY, tapW [numTaps]float64
	weightSum := 0.0
	for i := range numTaps {
		d := float64(i-blurTapHalf) * step
		wt := math.Exp(-d * d * invTwoSigma2)
		tapDX[i] = dx * d
		tapDY[i] = dy * d
		tapW[i] = wt
		weightSum += wt
	}
	if !(weightSum > 0) {
		return at
	}
	invW := 1.0 / weightSum
	return func(x, y float64) [4]float64 {
		var a0, a1, a2, a3 float64
		for i := range numTaps {
			s := at(clampRange(x+tapDX[i], 0.5, maxX), clampRange(y+tapDY[i], 0.5, maxY))
			wt := tapW[i]
			a0 += s[0] * wt
			a1 += s[1] * wt
			a2 += s[2] * wt
			a3 += s[3] * wt
		}
		alpha := clamp01(a3 * invW)
		return [4]float64{
			clampRange(a0*invW, 0, alpha),
			clampRange(a1*invW, 0, alpha),
			clampRange(a2*invW, 0, alpha),
			alpha,
		}
	}
}

func prepareKawaseDownRef(in Input, u core.Uniforms) func(x, y float64) [4]float64 {
	at := in.at
	off := Float(u, "Offset")
	w, h := in.w, in.h
	if !(off > 0) || !(off < 1e30) || !(w > 0 && h > 0) {
		return at
	}
	if off > blurMaxRadius {
		off = blurMaxRadius
	}
	maxX, maxY := math.Max(w-0.5, 0.5), math.Max(h-0.5, 0.5)
	b := math.Floor(off+0.5) + 0.5
	return func(x, y float64) [4]float64 {
		xm := clampRange(x-0.5, 0.5, maxX)
		xp := clampRange(x+0.5, 0.5, maxX)
		ym := clampRange(y-0.5, 0.5, maxY)
		yp := clampRange(y+0.5, 0.5, maxY)
		xbm := clampRange(x-b, 0.5, maxX)
		xbp := clampRange(x+b, 0.5, maxX)
		ybm := clampRange(y-b, 0.5, maxY)
		ybp := clampRange(y+b, 0.5, maxY)

		i0, i1, i2, i3 := at(xm, ym), at(xp, ym), at(xm, yp), at(xp, yp)
		s0, s1, s2, s3 := at(xbm, ym), at(xbp, ym), at(xbm, yp), at(xbp, yp)
		s4, s5, s6, s7 := at(xm, ybm), at(xp, ybm), at(xm, ybp), at(xp, ybp)
		c0, c1, c2, c3 := at(xbm, ybm), at(xbp, ybm), at(xbm, ybp), at(xbp, ybp)

		o3 := ((i0[3]+i1[3]+i2[3]+i3[3])*9 + (s0[3]+s1[3]+s2[3]+s3[3]+s4[3]+s5[3]+s6[3]+s7[3])*3 + c0[3] + c1[3] + c2[3] + c3[3]) * 0.015625
		alpha := clamp01(o3)
		o0 := ((i0[0]+i1[0]+i2[0]+i3[0])*9 + (s0[0]+s1[0]+s2[0]+s3[0]+s4[0]+s5[0]+s6[0]+s7[0])*3 + c0[0] + c1[0] + c2[0] + c3[0]) * 0.015625
		o1 := ((i0[1]+i1[1]+i2[1]+i3[1])*9 + (s0[1]+s1[1]+s2[1]+s3[1]+s4[1]+s5[1]+s6[1]+s7[1])*3 + c0[1] + c1[1] + c2[1] + c3[1]) * 0.015625
		o2 := ((i0[2]+i1[2]+i2[2]+i3[2])*9 + (s0[2]+s1[2]+s2[2]+s3[2]+s4[2]+s5[2]+s6[2]+s7[2])*3 + c0[2] + c1[2] + c2[2] + c3[2]) * 0.015625
		return [4]float64{
			clampRange(o0, 0, alpha),
			clampRange(o1, 0, alpha),
			clampRange(o2, 0, alpha),
			alpha,
		}
	}
}

func prepareKawaseUpRef(in Input, u core.Uniforms) func(x, y float64) [4]float64 {
	at := in.at
	off := Float(u, "Offset")
	w, h := in.w, in.h
	if !(off > 0) || !(off < 1e30) || !(w > 0 && h > 0) {
		return at
	}
	if off > blurMaxRadius {
		off = blurMaxRadius
	}
	maxX, maxY := math.Max(w-0.5, 0.5), math.Max(h-0.5, 0.5)
	return func(x, y float64) [4]float64 {
		xc := clampRange(x, 0.5, maxX)
		yc := clampRange(y, 0.5, maxY)
		xm := clampRange(x-off, 0.5, maxX)
		xp := clampRange(x+off, 0.5, maxX)
		ym := clampRange(y-off, 0.5, maxY)
		yp := clampRange(y+off, 0.5, maxY)

		c0 := at(xc, yc)
		a0, a1, a2, a3 := at(xm, yc), at(xp, yc), at(xc, ym), at(xc, yp)
		d0, d1, d2, d3 := at(xm, ym), at(xp, ym), at(xm, yp), at(xp, yp)

		o3 := (c0[3]*4 + (a0[3]+a1[3]+a2[3]+a3[3])*2 + d0[3] + d1[3] + d2[3] + d3[3]) * 0.0625
		alpha := clamp01(o3)
		o0 := (c0[0]*4 + (a0[0]+a1[0]+a2[0]+a3[0])*2 + d0[0] + d1[0] + d2[0] + d3[0]) * 0.0625
		o1 := (c0[1]*4 + (a0[1]+a1[1]+a2[1]+a3[1])*2 + d0[1] + d1[1] + d2[1] + d3[1]) * 0.0625
		o2 := (c0[2]*4 + (a0[2]+a1[2]+a2[2]+a3[2])*2 + d0[2] + d1[2] + d2[2] + d3[2]) * 0.0625
		return [4]float64{
			clampRange(o0, 0, alpha),
			clampRange(o1, 0, alpha),
			clampRange(o2, 0, alpha),
			alpha,
		}
	}
}

func prepareColorLUTRef(in Input, u core.Uniforms) func(x, y float64) [4]float64 {
	at := in.at
	intensity := Float(u, "Intensity")
	if !(intensity > 0) || !(in.tw >= 4 && in.th >= 2) || in.texAt == nil {
		return at
	}
	if intensity > 1 {
		intensity = 1
	}
	tw, th := in.tw, in.th
	var n, haldLevel float64
	if th >= lutMinStripSize && th <= lutMaxStripSize && math.Abs(tw-th*th) < 0.5 {
		n = math.Floor(th + 0.5)
	} else if math.Abs(tw-th) < 0.5 {
		for lv := lutMinHaldLevel; lv <= lutMaxHaldLevel; lv++ {
			fl := float64(lv)
			if math.Abs(fl*fl*fl-tw) < 0.5 {
				haldLevel = fl
				n = fl * fl
				break
			}
		}
	}
	if !(n >= 2) {
		return at
	}
	maxIdx := n - 1
	texAt := in.texAt
	isHald := haldLevel > 0.5
	invHald := 0.0
	if isHald {
		invHald = 1.0 / haldLevel
	}
	texel := func(ri, gi, bi float64) [3]float64 {
		var tx, ty float64
		if isHald {
			gSlice := math.Floor((gi + 0.5) * invHald)
			gCol := gi - gSlice*haldLevel
			tx = gCol*n + ri
			ty = bi*haldLevel + gSlice
		} else {
			tx = bi*n + ri
			ty = gi
		}
		t := texAt(tx+0.5, ty+0.5)
		if t[3] > 0.00001 {
			invA := 1.0 / t[3]
			return [3]float64{
				clamp01(t[0] * invA),
				clamp01(t[1] * invA),
				clamp01(t[2] * invA),
			}
		}
		return [3]float64{}
	}
	return func(x, y float64) [4]float64 {
		c := at(x, y)
		if !(c[3] > 0) {
			return c
		}
		ca := clamp01(c[3])
		invA := 1.0 / c[3]
		rf := clamp01(c[0]*invA) * maxIdx
		gf := clamp01(c[1]*invA) * maxIdx
		bf := clamp01(c[2]*invA) * maxIdx

		r0, g0, b0 := math.Floor(rf), math.Floor(gf), math.Floor(bf)
		r1, g1, b1 := math.Min(r0+1, maxIdx), math.Min(g0+1, maxIdx), math.Min(b0+1, maxIdx)
		fr, fg, fb := rf-r0, gf-g0, bf-b0

		c000 := texel(r0, g0, b0)
		c100 := texel(r1, g0, b0)
		c010 := texel(r0, g1, b0)
		c110 := texel(r1, g1, b0)
		c001 := texel(r0, g0, b1)
		c101 := texel(r1, g0, b1)
		c011 := texel(r0, g1, b1)
		c111 := texel(r1, g1, b1)

		var out [4]float64
		for ch := range 3 {
			c00 := c000[ch] + (c100[ch]-c000[ch])*fr
			c10 := c010[ch] + (c110[ch]-c010[ch])*fr
			c01 := c001[ch] + (c101[ch]-c001[ch])*fr
			c11 := c011[ch] + (c111[ch]-c011[ch])*fr
			v0 := c00 + (c10-c00)*fg
			v1 := c01 + (c11-c01)*fg
			graded := clamp01(v0+(v1-v0)*fb) * ca
			out[ch] = clampRange(c[ch]+(graded-c[ch])*intensity, 0, ca)
		}
		out[3] = ca
		return out
	}
}

func prepareColorMatrixRef(in Input, u core.Uniforms) func(x, y float64) [4]float64 {
	at := in.at
	amt := Float(u, "Amount")
	if !(amt > 0) {
		return at
	}
	if amt > 1 {
		amt = 1
	}
	r0 := finiteVec4CPU(vector(u, "Row0", 4))
	r1 := finiteVec4CPU(vector(u, "Row1", 4))
	r2 := finiteVec4CPU(vector(u, "Row2", 4))
	r3 := finiteVec4CPU(vector(u, "Row3", 4))
	off := finiteVec4CPU(vector(u, "Offset", 4))
	return func(x, y float64) [4]float64 {
		c := at(x, y)
		a := clamp01(c[3])
		var sr, sg, sb float64
		if a > 0.00001 {
			invA := 1.0 / a
			sr = clamp01(c[0] * invA)
			sg = clamp01(c[1] * invA)
			sb = clamp01(c[2] * invA)
		}
		outR := clamp01(r0[0]*sr + r0[1]*sg + r0[2]*sb + r0[3]*a + off[0])
		outG := clamp01(r1[0]*sr + r1[1]*sg + r1[2]*sb + r1[3]*a + off[1])
		outB := clamp01(r2[0]*sr + r2[1]*sg + r2[2]*sb + r2[3]*a + off[2])
		outA := clamp01(r3[0]*sr + r3[1]*sg + r3[2]*sb + r3[3]*a + off[3])
		return [4]float64{
			c[0] + (outR*outA-c[0])*amt,
			c[1] + (outG*outA-c[1])*amt,
			c[2] + (outB*outA-c[2])*amt,
			c[3] + (outA-c[3])*amt,
		}
	}
}

func prepareBloomExtractRef(in Input, u core.Uniforms) func(x, y float64) [4]float64 {
	w, h := in.w, in.h
	if !(w > 0 && h > 0) {
		return func(_, _ float64) [4]float64 { return [4]float64{} }
	}
	at := in.at
	t := clampRange(Float(u, "Threshold"), 0, 1)
	sk := clampRange(Float(u, "SoftKnee"), 0, 1)
	knee := sk * t
	maxX, maxY := math.Max(w-0.5, 0.5), math.Max(h-0.5, 0.5)
	return func(x, y float64) [4]float64 {
		xm := clampRange(x-0.5, 0.5, maxX)
		xp := clampRange(x+0.5, 0.5, maxX)
		ym := clampRange(y-0.5, 0.5, maxY)
		yp := clampRange(y+0.5, 0.5, maxY)
		s1 := extractBrightCPU(at(xm, ym), t, knee)
		s2 := extractBrightCPU(at(xp, ym), t, knee)
		s3 := extractBrightCPU(at(xm, yp), t, knee)
		s4 := extractBrightCPU(at(xp, yp), t, knee)
		alpha := clamp01((s1[3] + s2[3] + s3[3] + s4[3]) * 0.25)
		return [4]float64{
			clampRange((s1[0]+s2[0]+s3[0]+s4[0])*0.25, 0, alpha),
			clampRange((s1[1]+s2[1]+s3[1]+s4[1])*0.25, 0, alpha),
			clampRange((s1[2]+s2[2]+s3[2]+s4[2])*0.25, 0, alpha),
			alpha,
		}
	}
}

func prepareBloomUpsampleRef(in Input, u core.Uniforms) func(x, y float64) [4]float64 {
	w, h := in.w, in.h
	if !(w > 0 && h > 0) {
		return func(_, _ float64) [4]float64 { return [4]float64{} }
	}
	at := in.at
	off := Float(u, "Offset")
	if !(off > 0) || !(off < 1e30) {
		off = 1
	}
	if off > bloomMaxRadius {
		off = bloomMaxRadius
	}
	sc := Float(u, "Scatter")
	if !(sc > 0) || !(sc < 1e30) {
		sc = 0.65
	}
	if sc > 1 {
		sc = 1
	}
	maxX, maxY := math.Max(w-0.5, 0.5), math.Max(h-0.5, 0.5)
	tw, th := in.tw, in.th
	hasTex := tw > 0 && th > 0 && in.texAt != nil
	texAt := in.texAt
	tmaxX, tmaxY := math.Max(tw-0.5, 0.5), math.Max(th-0.5, 0.5)
	scaleX, scaleY := tw/w, th/h
	return func(x, y float64) [4]float64 {
		xc := clampRange(x, 0.5, maxX)
		yc := clampRange(y, 0.5, maxY)
		xm := clampRange(x-off, 0.5, maxX)
		xp := clampRange(x+off, 0.5, maxX)
		ym := clampRange(y-off, 0.5, maxY)
		yp := clampRange(y+off, 0.5, maxY)

		c0 := at(xc, yc)
		a0, a1, a2, a3 := at(xm, yc), at(xp, yc), at(xc, ym), at(xc, yp)
		d0, d1, d2, d3 := at(xm, ym), at(xp, ym), at(xm, yp), at(xp, yp)

		up0 := (c0[0]*4 + (a0[0]+a1[0]+a2[0]+a3[0])*2 + d0[0] + d1[0] + d2[0] + d3[0]) * 0.0625
		up1 := (c0[1]*4 + (a0[1]+a1[1]+a2[1]+a3[1])*2 + d0[1] + d1[1] + d2[1] + d3[1]) * 0.0625
		up2 := (c0[2]*4 + (a0[2]+a1[2]+a2[2]+a3[2])*2 + d0[2] + d1[2] + d2[2] + d3[2]) * 0.0625
		up3 := (c0[3]*4 + (a0[3]+a1[3]+a2[3]+a3[3])*2 + d0[3] + d1[3] + d2[3] + d3[3]) * 0.0625

		var base [4]float64
		if hasTex {
			base = texAt(clampRange(x*scaleX, 0.5, tmaxX), clampRange(y*scaleY, 0.5, tmaxY))
		}
		alpha := clamp01(base[3] + up3*sc)
		return [4]float64{
			clampRange(base[0]+up0*sc, 0, alpha),
			clampRange(base[1]+up1*sc, 0, alpha),
			clampRange(base[2]+up2*sc, 0, alpha),
			alpha,
		}
	}
}

func prepareBloomCompositeRef(in Input, u core.Uniforms) func(x, y float64) [4]float64 {
	at := in.at
	intensity := Float(u, "Intensity")
	w, h := in.w, in.h
	tw, th := in.tw, in.th
	if !(intensity > 0) || !(w > 0 && h > 0) || !(tw > 0 && th > 0) || in.texAt == nil {
		return at
	}
	if intensity > bloomMaxIntensity {
		intensity = bloomMaxIntensity
	}
	texAt := in.texAt
	tmaxX, tmaxY := math.Max(tw-0.5, 0.5), math.Max(th-0.5, 0.5)
	scaleX, scaleY := tw/w, th/h
	return func(x, y float64) [4]float64 {
		c := at(x, y)
		sx, sy := x*scaleX-0.5, y*scaleY-0.5
		x0, y0 := math.Floor(sx), math.Floor(sy)
		fx, fy := sx-x0, sy-y0
		x0c, x1c := clampRange(x0+0.5, 0.5, tmaxX), clampRange(x0+1.5, 0.5, tmaxX)
		y0c, y1c := clampRange(y0+0.5, 0.5, tmaxY), clampRange(y0+1.5, 0.5, tmaxY)
		c00 := texAt(x0c, y0c)
		c10 := texAt(x1c, y0c)
		c01 := texAt(x0c, y1c)
		c11 := texAt(x1c, y1c)
		g0 := (c00[0] + (c10[0]-c00[0])*fx + ((c01[0]+(c11[0]-c01[0])*fx)-(c00[0]+(c10[0]-c00[0])*fx))*fy) * intensity
		g1 := (c00[1] + (c10[1]-c00[1])*fx + ((c01[1]+(c11[1]-c01[1])*fx)-(c00[1]+(c10[1]-c00[1])*fx))*fy) * intensity
		g2 := (c00[2] + (c10[2]-c00[2])*fx + ((c01[2]+(c11[2]-c01[2])*fx)-(c00[2]+(c10[2]-c00[2])*fx))*fy) * intensity
		g3 := (c00[3] + (c10[3]-c00[3])*fx + ((c01[3]+(c11[3]-c01[3])*fx)-(c00[3]+(c10[3]-c00[3])*fx))*fy) * intensity
		alpha := clamp01(c[3] + g3)
		return [4]float64{
			math.Min(c[0]+g0, alpha),
			math.Min(c[1]+g1, alpha),
			math.Min(c[2]+g2, alpha),
			alpha,
		}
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

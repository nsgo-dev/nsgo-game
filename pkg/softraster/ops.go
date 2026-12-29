package softraster

import (
	"bytes"
	"cmp"
	"image"
	"image/color"
	"math"
	"slices"

	"github.com/nsgo-dev/nsgo/core"
)

// Options configures RenderOps.
type Options struct {
	// Background fills the output image before replaying ops.
	// The zero value leaves the canvas transparent.
	Background color.RGBA
	// Images resolves core.ImageSource.URI values referenced by DrawImage ops
	// when neither Pixels nor Data is set on the ImageSource.
	Images map[string]image.Image
}

// RenderOps deterministically rasterizes the operations a core.Drawing records into an RGBA image of size width by height pixels. It implements all 26 W3C Compositing and Blending Level 1 core.CompositeOp modes (Porter-Duff and separable/non-separable Photoshop blend modes), scanline NonZero and EvenOdd clipping (DrawClip / Drawing.ClipPath), bitmap FillText and StrokeText with recorded alignment and baseline offsets, and linear, radial and conic gradients for every fill, stroke and text. A size that is not positive gives an empty image.
//
// Supported operations include Save, Restore, Translate, Scale, Rotate, Transform, SetTransform, SetAlpha, SetFillColor, SetStrokeColor, SetFillGradient, SetStrokeGradient, SetLineWidth, SetLineDash, SetShadow, SetComposite, Clear, Clip / ClipEvenOdd / ClipPath, Rect + Fill/Stroke (including FillRect and StrokeRect), RoundRect, Arc, Ellipse, polygon and Bezier paths (MoveTo, LineTo, QuadTo, CubicTo, ClosePath + Fill/Stroke), DrawImage / DrawImageIn / DrawImageFrom (including offscreen drawings), DrawAtlas, and DrawVertices. Texts, dashes, images and atlas sprites resolve against the drawing's own buffers, which the operations index.
//
// An image, atlas or vertices op shaded by a program (Drawing.SetShader) draws as the program does when the program has a CPU reference: the ColorMatrix and Effect paints package sprite makes in a program that links softraster, drawn as sprite's CPU fallback (-tags nsgo_noshader) draws them. The reference shades each texel of the source image before it is sampled. Any other shaded op draws as a platform without canvas shading draws it, an image unshaded and a DrawShader not at all; RenderOpsReport counts those ops.
func RenderOps(width, height int, d *core.Drawing, opt Options) *image.RGBA {
	return renderOps(width, height, d, opt, 1, 0, nil)
}

// RenderOpsReport draws as RenderOps does and reports the shaded ops it could not draw as their program does.
func RenderOpsReport(width, height int, d *core.Drawing, opt Options) (*image.RGBA, Report) {
	var rep Report
	img := renderOps(width, height, d, opt, 1, 0, &rep)
	return img, rep
}

func renderOps(width, height int, d *core.Drawing, opt Options, initScale float64, offscreenDepth int, rep *Report) *image.RGBA {
	if width <= 0 || height <= 0 {
		return image.NewRGBA(image.Rectangle{})
	}
	if d == nil {
		d = &core.Drawing{}
	}

	dst := image.NewRGBA(image.Rect(0, 0, width, height))
	if opt.Background != (color.RGBA{}) {
		row0 := dst.Pix[:width*4]
		for x := range width {
			off := x * 4
			row0[off] = opt.Background.R
			row0[off+1] = opt.Background.G
			row0[off+2] = opt.Background.B
			row0[off+3] = opt.Background.A
		}
		for y := 1; y < height; y++ {
			copy(dst.Pix[y*dst.Stride:y*dst.Stride+width*4], row0)
		}
	}

	type state struct {
		m           affine
		alpha       float64
		fillColor   core.Color
		strokeColor core.Color
		fillGrad    *core.CanvasGradient
		strokeGrad  *core.CanvasGradient
		lineWidth   float64
		dash        []float64
		composite   core.CompositeOp
		shadowColor core.Color
		shadowDX    float64
		shadowDY    float64
		shadowBlur  float64
		clip        *clipMask
	}
	type pathRect struct {
		x, y, w, h float64
		m          affine
	}
	type offscreenKey struct {
		id  uint64
		ver uint64
		ptr *core.OffscreenCanvas
	}

	cur := state{
		m:           affine{a: initScale, d: initScale},
		alpha:       1,
		fillColor:   core.RGB(0x000000),
		strokeColor: core.RGB(0x000000),
		lineWidth:   1,
		composite:   core.CompositeSourceOver,
	}
	var stack []state
	var rects []pathRect
	var subs []pathSub
	var curSub []pathPt
	var closedPt pathPt
	hasClosedPt := false
	var decoded map[string]image.Image
	var offscreens map[offscreenKey]image.Image
	var shadedImages map[shadeKey]shaded

	// shade returns img as op's program draws it, the offset to add to a source coordinate in img's pixels to sample the result, and whether it shaded img. An op without a program, or with one that has no CPU reference, gets img unshifted; the latter is reported.
	shade := func(op *core.DrawOp, src *core.ImageSource, img image.Image) (image.Image, image.Point, bool) {
		if op.Shader == (core.ShaderPaint{}) || img == nil || img.Bounds().Empty() {
			return img, image.Point{}, false
		}
		key := shadeKey{paint: op.Shader, src: src}
		sh, ok := shadedImages[key]
		if !ok {
			if sh, ok = shadeImage(op.Shader, img); !ok {
				rep.unshaded(op.Kind)
				return img, image.Point{}, false
			}
			if shadedImages == nil {
				shadedImages = make(map[shadeKey]shaded)
			}
			shadedImages[key] = sh
		}
		return sh.img, sh.shift, true
	}

	resolveImage := func(src *core.ImageSource) image.Image {
		if src == nil {
			return nil
		}
		if src.Offscreen != nil {
			const maxOffscreenDepth = 8
			if offscreenDepth >= maxOffscreenDepth || src.Offscreen.Drawing == nil {
				return nil
			}
			key := offscreenKey{id: src.Offscreen.ID, ver: src.Offscreen.Version}
			if src.Offscreen.ID == 0 {
				key.ptr = src.Offscreen
			}
			if img, ok := offscreens[key]; ok {
				return img
			}
			pw, ph := src.Offscreen.PixelSize()
			if pw <= 0 || ph <= 0 {
				return nil
			}
			scale := float64(src.Offscreen.EffectiveScale())
			img := renderOps(pw, ph, src.Offscreen.Drawing, Options{Images: opt.Images}, scale, offscreenDepth+1, rep)
			if offscreens == nil {
				offscreens = make(map[offscreenKey]image.Image)
			}
			offscreens[key] = img
			return img
		}
		if src.Pixels != nil {
			return src.Pixels
		}
		if len(src.Data) > 0 {
			if img, ok := decoded[string(src.Data)]; ok {
				return img
			}
			img, _, err := image.Decode(bytes.NewReader(src.Data))
			if err != nil {
				return nil
			}
			if decoded == nil {
				decoded = make(map[string]image.Image)
			}
			decoded[string(src.Data)] = img
			return img
		}
		if src.URI != "" && opt.Images != nil {
			return opt.Images[src.URI]
		}
		return nil
	}

	for i := range d.Ops {
		op := d.Ops[i]
		switch op.Kind {
		case core.DrawSave:
			saved := cur
			if len(cur.dash) > 0 {
				saved.dash = slices.Clone(cur.dash)
			}
			stack = append(stack, saved)
		case core.DrawRestore:
			if n := len(stack); n > 0 {
				cur = stack[n-1]
				stack = stack[:n-1]
			}
		case core.DrawTranslate:
			cur.m = cur.m.mul(affine{a: 1, d: 1, e: float64(op.X), f: float64(op.Y)})
		case core.DrawScale:
			cur.m = cur.m.mul(affine{a: float64(op.X), d: float64(op.Y)})
		case core.DrawRotate:
			sin, cos := math.Sincos(float64(op.A()))
			cur.m = cur.m.mul(affine{a: cos, b: sin, c: -sin, d: cos})
		case core.DrawTransform:
			cur.m = cur.m.mul(affine{
				a: float64(op.X1), b: float64(op.Y1),
				c: float64(op.X2), d: float64(op.Y2),
				e: float64(op.X), f: float64(op.Y),
			})
		case core.DrawSetTransform:
			cur.m = affine{a: initScale, d: initScale}.mul(affine{
				a: float64(op.X1), b: float64(op.Y1),
				c: float64(op.X2), d: float64(op.Y2),
				e: float64(op.X), f: float64(op.Y),
			})
		case core.DrawAlpha:
			cur.alpha = clamp01(float64(op.A()))
		case core.DrawFillColor:
			cur.fillColor, cur.fillGrad = op.Color, nil
		case core.DrawStrokeColor:
			cur.strokeColor, cur.strokeGrad = op.Color, nil
		case core.DrawFillGradient:
			cur.fillGrad = d.OpGradient(&op)
		case core.DrawStrokeGradient:
			cur.strokeGrad = d.OpGradient(&op)
		case core.DrawLineWidth:
			if op.W > 0 {
				cur.lineWidth = float64(op.W)
			}
		case core.DrawLineDash:
			cur.dash = nil
			if lengths := d.OpDash(&op); lengths != nil && len(*lengths) > 0 {
				dash := make([]float64, 0, len(*lengths))
				for _, v := range *lengths {
					if v > 0 {
						dash = append(dash, float64(v))
					}
				}
				if len(dash) > 0 {
					if len(dash)%2 == 1 {
						dash = append(dash, dash...)
					}
					cur.dash = dash
				}
			}
		case core.DrawComposite:
			cur.composite = op.Composite()
		case core.DrawShadow:
			cur.shadowColor = op.Color
			cur.shadowDX = float64(op.X)
			cur.shadowDY = float64(op.Y)
			if r := float64(op.R()); r > 0 && !math.IsInf(r, 0) {
				cur.shadowBlur = min(r, 64)
			} else {
				cur.shadowBlur = 0
			}
		case core.DrawBeginPath:
			rects = rects[:0]
			subs = subs[:0]
			curSub = nil
			hasClosedPt = false
		case core.DrawRect:
			rects = append(rects, pathRect{
				x: float64(op.X), y: float64(op.Y),
				w: float64(op.W), h: float64(op.H),
				m: cur.m,
			})
		case core.DrawRoundRect:
			if sub, ok := buildRoundRectSub(cur.m, float64(op.X), float64(op.Y), float64(op.W), float64(op.H), float64(op.R())); ok {
				subs = append(subs, sub)
			}
		case core.DrawArc:
			if pts := buildArcPoints(cur.m, float64(op.X), float64(op.Y), float64(op.R()), float64(op.R()), float64(op.A0()), float64(op.A1()), op.CCW()); len(pts) > 0 {
				if len(curSub) == 0 && hasClosedPt {
					curSub = []pathPt{closedPt}
					hasClosedPt = false
				}
				curSub = append(curSub, pts...)
			}
		case core.DrawEllipse:
			rx, ry := float64(op.R()), float64(op.RY())
			if ry == 0 {
				ry = rx
			}
			if pts := buildArcPoints(cur.m, float64(op.X), float64(op.Y), rx, ry, 0, 2*math.Pi, false); len(pts) > 0 {
				subs = append(subs, pathSub{pts: pts, closed: true})
			}
		case core.DrawMoveTo:
			if len(curSub) > 0 {
				subs = append(subs, pathSub{pts: curSub})
			}
			px, py := cur.m.apply(float64(op.X), float64(op.Y))
			curSub = []pathPt{{x: px, y: py}}
			hasClosedPt = false
		case core.DrawLineTo:
			if len(curSub) == 0 && hasClosedPt {
				curSub = []pathPt{closedPt}
				hasClosedPt = false
			}
			px, py := cur.m.apply(float64(op.X), float64(op.Y))
			curSub = append(curSub, pathPt{x: px, y: py})
		case core.DrawQuadTo, core.DrawCubicTo:
			if len(curSub) == 0 && hasClosedPt {
				curSub = []pathPt{closedPt}
				hasClosedPt = false
			}
			c1x, c1y := cur.m.apply(float64(op.X1), float64(op.Y1))
			c2x, c2y := c1x, c1y
			if op.Kind == core.DrawCubicTo {
				c2x, c2y = cur.m.apply(float64(op.X2), float64(op.Y2))
			}
			ex, ey := cur.m.apply(float64(op.X), float64(op.Y))
			if len(curSub) == 0 {
				curSub = []pathPt{{x: c1x, y: c1y}}
			}
			p0 := curSub[len(curSub)-1]
			length := math.Hypot(c1x-p0.x, c1y-p0.y) + math.Hypot(c2x-c1x, c2y-c1y) + math.Hypot(ex-c2x, ey-c2y)
			steps := min(256, max(8, int(math.Ceil(length/2))))
			for k := 1; k <= steps; k++ {
				t := float64(k) / float64(steps)
				u := 1 - t
				var px, py float64
				if op.Kind == core.DrawQuadTo {
					px = u*u*p0.x + 2*u*t*c1x + t*t*ex
					py = u*u*p0.y + 2*u*t*c1y + t*t*ey
				} else {
					px = u*u*u*p0.x + 3*u*u*t*c1x + 3*u*t*t*c2x + t*t*t*ex
					py = u*u*u*p0.y + 3*u*u*t*c1y + 3*u*t*t*c2y + t*t*t*ey
				}
				curSub = append(curSub, pathPt{x: px, y: py})
			}
		case core.DrawClosePath:
			if len(curSub) > 0 {
				closedPt = curSub[0]
				hasClosedPt = true
				subs = append(subs, pathSub{pts: curSub, closed: true})
				curSub = nil
			}
		case core.DrawClip:
			if cur.clip.empty() {
				continue
			}
			full := dst.Bounds()
			if len(rects) == 1 && len(subs) == 0 && len(curSub) < 3 && rects[0].m.b == 0 && rects[0].m.c == 0 {
				rx, ry, rw, rh := normalizeRect(rects[0].x, rects[0].y, rects[0].w, rects[0].h)
				if rw <= 0 || rh <= 0 {
					cur.clip = &clipMask{}
					continue
				}
				x0, y0 := rects[0].m.apply(rx, ry)
				x1, y1 := rects[0].m.apply(rx+rw, ry+rh)
				if x0 > x1 {
					x0, x1 = x1, x0
				}
				if y0 > y1 {
					y0, y1 = y1, y0
				}
				if math.IsNaN(x0) || math.IsNaN(y0) || math.IsNaN(x1) || math.IsNaN(y1) {
					cur.clip = &clipMask{}
					continue
				}
				clipRect := image.Rect(
					clampIntRange(math.Ceil(x0-0.5), full.Min.X, full.Max.X),
					clampIntRange(math.Ceil(y0-0.5), full.Min.Y, full.Max.Y),
					clampIntRange(math.Ceil(x1-0.5), full.Min.X, full.Max.X),
					clampIntRange(math.Ceil(y1-0.5), full.Min.Y, full.Max.Y),
				).Intersect(full)
				cur.clip = intersectClipRect(cur.clip, clipRect)
				continue
			}
			var clipSubs []pathSub
			for _, r := range rects {
				rx, ry, rw, rh := normalizeRect(r.x, r.y, r.w, r.h)
				if rw <= 0 || rh <= 0 {
					continue
				}
				p0x, p0y := r.m.apply(rx, ry)
				p1x, p1y := r.m.apply(rx+rw, ry)
				p2x, p2y := r.m.apply(rx+rw, ry+rh)
				p3x, p3y := r.m.apply(rx, ry+rh)
				clipSubs = append(clipSubs, pathSub{
					pts:    []pathPt{{p0x, p0y}, {p1x, p1y}, {p2x, p2y}, {p3x, p3y}},
					closed: true,
				})
			}
			clipSubs = append(clipSubs, subs...)
			if len(curSub) >= 3 {
				clipSubs = append(clipSubs, pathSub{pts: curSub, closed: true})
			}
			cur.clip = intersectClipPolygons(cur.clip, full, clipSubs, op.EvenOdd())
		case core.DrawFill:
			if cur.clip.empty() {
				continue
			}
			unbounded := isUnboundedComposite(cur.composite)
			singleRectFast := len(rects) == 1 && len(subs) == 0 && len(curSub) < 3
			buildFillSubs := func(shift affine) []pathSub {
				all := make([]pathSub, 0, len(rects)+len(subs)+1)
				for _, r := range rects {
					rx, ry, rw, rh := normalizeRect(r.x, r.y, r.w, r.h)
					if rw <= 0 || rh <= 0 {
						continue
					}
					rm := shift.mul(r.m)
					p0x, p0y := rm.apply(rx, ry)
					p1x, p1y := rm.apply(rx+rw, ry)
					p2x, p2y := rm.apply(rx+rw, ry+rh)
					p3x, p3y := rm.apply(rx, ry+rh)
					all = append(all, pathSub{
						pts:    []pathPt{{p0x, p0y}, {p1x, p1y}, {p2x, p2y}, {p3x, p3y}},
						closed: true,
					})
				}
				all = append(all, shiftPathSubs(subs, curSub, true, shift)...)
				return all
			}
			hasShadow := cur.shadowColor != 0 && cur.shadowColor != core.Transparent
			fill := newPaint(cur.fillColor, cur.fillGrad, cur.alpha, cur.m)
			if !fill.visible() && !unbounded && !hasShadow {
				continue
			}
			if unbounded {
				renderUnboundedOp(dst, cur.clip, cur.composite, func(tmp *image.RGBA, shift affine) {
					if hasShadow {
						shadow := solidPaint(cur.shadowColor, cur.alpha)
						if shadow.visible() {
							shShift := shift.mul(affine{a: 1, d: 1, e: cur.shadowDX, f: cur.shadowDY})
							for _, r := range rects {
								fillTransformedRect(tmp, nil, shShift.mul(r.m), r.x, r.y, r.w, r.h, shadow, core.CompositeSourceOver)
							}
						}
					}
					if !fill.visible() {
						return
					}
					fill := fill.shifted(shift)
					if singleRectFast {
						r := rects[0]
						fillTransformedRect(tmp, nil, shift.mul(r.m), r.x, r.y, r.w, r.h, fill, core.CompositeSourceOver)
						return
					}
					if all := buildFillSubs(shift); len(all) > 0 {
						fillPolygons(tmp, nil, all, op.EvenOdd(), fill, core.CompositeSourceOver)
					}
				})
				continue
			}
			if hasShadow {
				shadow := solidPaint(cur.shadowColor, cur.alpha)
				if shadow.visible() {
					shShift := affine{a: 1, d: 1, e: cur.shadowDX, f: cur.shadowDY}
					for _, r := range rects {
						fillTransformedRect(dst, cur.clip, shShift.mul(r.m), r.x, r.y, r.w, r.h, shadow, cur.composite)
					}
				}
			}
			if !fill.visible() {
				continue
			}
			if singleRectFast {
				r := rects[0]
				fillTransformedRect(dst, cur.clip, r.m, r.x, r.y, r.w, r.h, fill, cur.composite)
				continue
			}
			if all := buildFillSubs(identityAffine()); len(all) > 0 {
				fillPolygons(dst, cur.clip, all, op.EvenOdd(), fill, cur.composite)
			}
		case core.DrawStroke:
			if cur.clip.empty() {
				continue
			}
			unbounded := isUnboundedComposite(cur.composite)
			stroke := newPaint(cur.strokeColor, cur.strokeGrad, cur.alpha, cur.m)
			if (!stroke.visible() || cur.lineWidth <= 0) && !unbounded {
				continue
			}
			scale := cur.m.scale()
			lw := cur.lineWidth * scale
			scaledDash := scaleDashPattern(cur.dash, scale)
			drawStroke := func(target *image.RGBA, clip *clipMask, shift affine, comp core.CompositeOp) {
				if !stroke.visible() || cur.lineWidth <= 0 {
					return
				}
				stroke := stroke.shifted(shift)
				for _, r := range rects {
					rm := shift.mul(r.m)
					if len(scaledDash) > 0 {
						x, y, w, h := normalizeRect(r.x, r.y, r.w, r.h)
						p0x, p0y := rm.apply(x, y)
						p1x, p1y := rm.apply(x+w, y)
						p2x, p2y := rm.apply(x+w, y+h)
						p3x, p3y := rm.apply(x, y+h)
						rSub := []pathSub{{
							pts:    []pathPt{{p0x, p0y}, {p1x, p1y}, {p2x, p2y}, {p3x, p3y}},
							closed: true,
						}}
						strokePolygonsDashed(target, clip, rSub, lw, scaledDash, stroke, comp)
					} else {
						strokeTransformedRect(target, clip, rm, r.x, r.y, r.w, r.h, cur.lineWidth, stroke, comp)
					}
				}
				if len(subs) > 0 || len(curSub) >= 2 {
					all := shiftPathSubs(subs, curSub, false, shift)
					if len(scaledDash) > 0 {
						strokePolygonsDashed(target, clip, all, lw, scaledDash, stroke, comp)
					} else {
						strokePolygons(target, clip, all, lw, stroke, comp)
					}
				}
			}
			if unbounded {
				renderUnboundedOp(dst, cur.clip, cur.composite, func(tmp *image.RGBA, shift affine) {
					drawStroke(tmp, nil, shift, core.CompositeSourceOver)
				})
				continue
			}
			drawStroke(dst, cur.clip, identityAffine(), cur.composite)
		case core.DrawFillText, core.DrawStrokeText:
			text := d.OpText(&op)
			if text == "" || cur.clip.empty() {
				continue
			}
			textColor, textGrad := cur.fillColor, cur.fillGrad
			strokeRadius := 0
			if op.Kind == core.DrawStrokeText {
				textColor, textGrad = cur.strokeColor, cur.strokeGrad
				if r := math.Round(cur.lineWidth * cur.m.scale() / 2); r > 1 && !math.IsInf(r, 0) {
					strokeRadius = min(int(r), 64)
				} else {
					strokeRadius = 1
				}
			}
			px, py := cur.m.apply(float64(op.X+op.X1), float64(op.Y+op.Y1))
			scale := max(1, int(math.Round(cur.m.scale())))
			tx, ty := int(math.Round(px)), int(math.Round(py))-7*scale
			hasShadow := cur.shadowColor != 0 && cur.shadowColor != core.Transparent
			unbounded := isUnboundedComposite(cur.composite)
			fill := newPaint(textColor, textGrad, cur.alpha, cur.m)
			if !fill.visible() && !unbounded && !hasShadow {
				continue
			}
			if unbounded {
				renderUnboundedOp(dst, cur.clip, cur.composite, func(tmp *image.RGBA, shift affine) {
					if hasShadow {
						shadow := solidPaint(cur.shadowColor, cur.alpha)
						if shadow.visible() {
							sx := tx + int(shift.e) + int(math.Round(cur.shadowDX))
							sy := ty + int(shift.f) + int(math.Round(cur.shadowDY))
							drawBitmapTextStyled(tmp, nil, sx, sy, text, shadow, scale, strokeRadius, cur.shadowBlur, core.CompositeSourceOver)
						}
					}
					if !fill.visible() {
						return
					}
					drawBitmapTextStyled(tmp, nil, tx+int(shift.e), ty+int(shift.f), text, fill.shifted(shift), scale, strokeRadius, 0, core.CompositeSourceOver)
				})
				continue
			}
			if hasShadow {
				shadow := solidPaint(cur.shadowColor, cur.alpha)
				if shadow.visible() {
					sx := tx + int(math.Round(cur.shadowDX))
					sy := ty + int(math.Round(cur.shadowDY))
					drawBitmapTextStyled(dst, cur.clip, sx, sy, text, shadow, scale, strokeRadius, cur.shadowBlur, cur.composite)
				}
			}
			if !fill.visible() {
				continue
			}
			drawBitmapTextStyled(dst, cur.clip, tx, ty, text, fill, scale, strokeRadius, 0, cur.composite)
		case core.DrawClear:
			if cur.clip.empty() {
				continue
			}
			clearTransformedRect(dst, cur.clip, cur.m, float64(op.X), float64(op.Y), float64(op.W), float64(op.H))
		case core.DrawImage:
			if cur.clip.empty() {
				continue
			}
			unbounded := isUnboundedComposite(cur.composite)
			if cur.alpha <= 0 && !unbounded {
				continue
			}
			src := d.Image(&op)
			img := resolveImage(src)
			if (img == nil || img.Bounds().Empty()) && !unbounded {
				continue
			}
			var srcBounds image.Rectangle
			if img != nil {
				srcBounds = img.Bounds()
			}
			img, shadeShift, _ := shade(&op, src, img)
			if unbounded {
				renderUnboundedOp(dst, cur.clip, cur.composite, func(tmp *image.RGBA, shift affine) {
					if cur.alpha <= 0 || img == nil || img.Bounds().Empty() {
						return
					}
					b := srcBounds
					sx, sy, sw, sh := float64(op.X1), float64(op.Y1), float64(op.X2), float64(op.Y2)
					dx, dy, dw, dh := float64(op.X), float64(op.Y), float64(op.W), float64(op.H)
					if src != nil && src.Offscreen != nil {
						scale := float64(src.Offscreen.EffectiveScale())
						if sw == 0 && sh == 0 {
							sw, sh = float64(b.Dx()), float64(b.Dy())
							if dw == 0 && dh == 0 {
								dw, dh = float64(src.Offscreen.Size.Width), float64(src.Offscreen.Size.Height)
							}
						} else {
							if dw == 0 && dh == 0 {
								dw, dh = sw, sh
							}
							sx, sy, sw, sh = sx*scale, sy*scale, sw*scale, sh*scale
						}
					} else {
						if sw == 0 && sh == 0 {
							sw, sh = float64(b.Dx()), float64(b.Dy())
						}
						if dw == 0 && dh == 0 {
							dw, dh = sw, sh
						}
					}
					drawTransformedImage(tmp, nil, shift.mul(cur.m), img, sx+float64(shadeShift.X), sy+float64(shadeShift.Y), sw, sh, dx, dy, dw, dh, cur.alpha, op.Tinted(), op.Color, core.CompositeSourceOver)
				})
				continue
			}
			b := srcBounds
			sx, sy, sw, sh := float64(op.X1), float64(op.Y1), float64(op.X2), float64(op.Y2)
			dx, dy, dw, dh := float64(op.X), float64(op.Y), float64(op.W), float64(op.H)
			if src != nil && src.Offscreen != nil {
				scale := float64(src.Offscreen.EffectiveScale())
				if sw == 0 && sh == 0 {
					sw, sh = float64(b.Dx()), float64(b.Dy())
					if dw == 0 && dh == 0 {
						dw, dh = float64(src.Offscreen.Size.Width), float64(src.Offscreen.Size.Height)
					}
				} else {
					if dw == 0 && dh == 0 {
						dw, dh = sw, sh
					}
					sx, sy, sw, sh = sx*scale, sy*scale, sw*scale, sh*scale
				}
			} else {
				if sw == 0 && sh == 0 {
					sw, sh = float64(b.Dx()), float64(b.Dy())
				}
				if dw == 0 && dh == 0 {
					dw, dh = sw, sh
				}
			}
			drawTransformedImage(dst, cur.clip, cur.m, img, sx+float64(shadeShift.X), sy+float64(shadeShift.Y), sw, sh, dx, dy, dw, dh, cur.alpha, op.Tinted(), op.Color, cur.composite)
		case core.DrawAtlas:
			if cur.clip.empty() {
				continue
			}
			unbounded := isUnboundedComposite(cur.composite)
			if cur.alpha <= 0 && !unbounded {
				continue
			}
			src := d.Image(&op)
			var img image.Image
			if src != nil {
				img = resolveImage(src)
			}
			if (img == nil || img.Bounds().Empty()) && !unbounded {
				continue
			}
			img, shadeShift, _ := shade(&op, src, img)
			srcScale := 1.0
			if src != nil && src.Offscreen != nil {
				srcScale = float64(src.Offscreen.EffectiveScale())
			}
			drawAtlas := func(target *image.RGBA, clip *clipMask, shift affine, comp core.CompositeOp) {
				if cur.alpha <= 0 || img == nil || img.Bounds().Empty() {
					return
				}
				baseM := shift.mul(cur.m)
				for _, s := range d.AtlasSprites(&op) {
					// A sprite's zero Color is opaque white; any other Color multiplies the tile as DrawTintedImageFrom's does.
					c := s.Color
					if c == 0 {
						c = core.RGB(0xffffff)
					}
					if c&0xff == 0 {
						continue
					}
					t := s.Transform
					m := baseM.mul(affine{
						a: float64(t.A), b: float64(t.B),
						c: float64(t.C), d: float64(t.D),
						e: float64(t.TX), f: float64(t.TY),
					})
					sw, sh := float64(s.Rect.Size.Width), float64(s.Rect.Size.Height)
					drawTransformedImage(target, clip, m, img, float64(s.Rect.Origin.X)*srcScale+float64(shadeShift.X), float64(s.Rect.Origin.Y)*srcScale+float64(shadeShift.Y), sw*srcScale, sh*srcScale, 0, 0, sw, sh, cur.alpha, true, c, comp)
				}
			}
			if unbounded {
				renderUnboundedOp(dst, cur.clip, cur.composite, func(tmp *image.RGBA, shift affine) {
					drawAtlas(tmp, nil, shift, core.CompositeSourceOver)
				})
				continue
			}
			drawAtlas(dst, cur.clip, identityAffine(), cur.composite)
		case core.DrawVertices:
			if cur.clip.empty() {
				continue
			}
			unbounded := isUnboundedComposite(cur.composite)
			vertices := d.MeshVertices(&op)
			if (cur.alpha <= 0 || len(vertices) < 3) && !unbounded {
				continue
			}
			src := d.Image(&op)
			var img image.Image
			if src != nil {
				img = resolveImage(src)
			}
			if (img == nil || img.Bounds().Empty()) && !unbounded {
				continue
			}
			if sh, _, ok := shade(&op, src, img); ok {
				// The mesh samples by texture coordinates over the image's bounds, so the shaded image takes the source's bounds.
				img = cropRGBA(sh.(*image.RGBA), img.Bounds())
			}
			drawVerts := func(target *image.RGBA, clip *clipMask, shift affine, comp core.CompositeOp) {
				if cur.alpha <= 0 || len(vertices) < 3 || img == nil || img.Bounds().Empty() {
					return
				}
				b := img.Bounds()
				ptsW, ptsH := float64(b.Dx()), float64(b.Dy())
				if src.Offscreen != nil {
					if src.Offscreen.Size.Width > 0 && src.Offscreen.Size.Height > 0 {
						ptsW = float64(src.Offscreen.Size.Width)
						ptsH = float64(src.Offscreen.Size.Height)
					}
				} else if src.Size.Width > 0 && src.Size.Height > 0 {
					ptsW = float64(src.Size.Width)
					ptsH = float64(src.Size.Height)
				}
				if !(ptsW > 0) || !(ptsH > 0) || math.IsInf(ptsW, 0) || math.IsInf(ptsH, 0) {
					return
				}
				drawVerticesMesh(target, target.Bounds(), clip, shift.mul(cur.m), img, ptsW, ptsH, vertices, cur.alpha, op.Sampling() == core.ImageSamplingNearest, comp)
			}
			if unbounded {
				renderUnboundedOp(dst, cur.clip, cur.composite, func(tmp *image.RGBA, shift affine) {
					drawVerts(tmp, nil, shift, core.CompositeSourceOver)
				})
				continue
			}
			drawVerts(dst, cur.clip, identityAffine(), cur.composite)
		case core.DrawShader:
			rep.unshaded(op.Kind)
		}
	}

	return dst
}

// DiffImage compares got and want pixel by pixel and returns a visual diff
// image along with the count of mismatched pixels.
//
// Matching pixels are rendered as a dimmed grayscale context; mismatched pixels
// (including pixels outside either image's bounds when dimensions differ) are
// highlighted in solid magenta (#ff00ff).

type affine struct {
	a, b, c, d, e, f float64
}

func identityAffine() affine {
	return affine{a: 1, d: 1}
}

func (m affine) mul(n affine) affine {
	return affine{
		a: m.a*n.a + m.c*n.b,
		b: m.b*n.a + m.d*n.b,
		c: m.a*n.c + m.c*n.d,
		d: m.b*n.c + m.d*n.d,
		e: m.a*n.e + m.c*n.f + m.e,
		f: m.b*n.e + m.d*n.f + m.f,
	}
}

func (m affine) apply(x, y float64) (float64, float64) {
	return m.a*x + m.c*y + m.e, m.b*x + m.d*y + m.f
}

func (m affine) invert() (affine, bool) {
	det := m.a*m.d - m.b*m.c
	if math.Abs(det) < 1e-12 {
		return affine{}, false
	}
	invDet := 1 / det
	return affine{
		a: m.d * invDet,
		b: -m.b * invDet,
		c: -m.c * invDet,
		d: m.a * invDet,
		e: (m.c*m.f - m.d*m.e) * invDet,
		f: (m.b*m.e - m.a*m.f) * invDet,
	}, true
}

func transformedBounds(m affine, x, y, w, h float64, maxW, maxH int) (minX, minY, maxX, maxY int, ok bool) {
	x0, y0 := m.apply(x, y)
	x1, y1 := m.apply(x+w, y)
	x2, y2 := m.apply(x, y+h)
	x3, y3 := m.apply(x+w, y+h)

	loX := min(min(x0, x1), min(x2, x3))
	hiX := max(max(x0, x1), max(x2, x3))
	loY := min(min(y0, y1), min(y2, y3))
	hiY := max(max(y0, y1), max(y2, y3))

	minX = max(0, int(math.Floor(loX)))
	minY = max(0, int(math.Floor(loY)))
	maxX = min(maxW, int(math.Ceil(hiX)))
	maxY = min(maxH, int(math.Ceil(hiY)))
	return minX, minY, maxX, maxY, minX < maxX && minY < maxY
}

func normalizeRect(x, y, w, h float64) (float64, float64, float64, float64) {
	if w < 0 {
		x += w
		w = -w
	}
	if h < 0 {
		y += h
		h = -h
	}
	return x, y, w, h
}

func fillTransformedRect(dst *image.RGBA, clip *clipMask, m affine, x, y, w, h float64, src paint, composite core.CompositeOp) {
	x, y, w, h = normalizeRect(x, y, w, h)
	if w <= 0 || h <= 0 || clip.empty() {
		return
	}
	inv, ok := m.invert()
	if !ok {
		return
	}
	b := dst.Bounds()
	minX, minY, maxX, maxY, visible := transformedBounds(m, x, y, w, h, b.Dx(), b.Dy())
	if !visible {
		return
	}
	cb := clip.rect(b)
	minX = max(minX, cb.Min.X)
	minY = max(minY, cb.Min.Y)
	maxX = min(maxX, cb.Max.X)
	maxY = min(maxY, cb.Max.Y)
	if minX >= maxX || minY >= maxY {
		return
	}
	hasMaskBits := clip != nil && clip.bits != nil
	x1, y1 := x+w, y+h
	if src.grad == nil && composite == core.CompositeSourceOver {
		if src.a >= 1 {
			rb, gb, bb := toByte(src.r), toByte(src.g), toByte(src.b)
			for py := minY; py < maxY; py++ {
				cy := float64(py) + 0.5
				row := dst.Pix[(py-b.Min.Y)*dst.Stride:]
				for px := minX; px < maxX; px++ {
					if hasMaskBits && !clip.contains(px, py) {
						continue
					}
					lx, ly := inv.apply(float64(px)+0.5, cy)
					if lx >= x && lx < x1 && ly >= y && ly < y1 {
						off := (px - b.Min.X) * 4
						row[off] = rb
						row[off+1] = gb
						row[off+2] = bb
						row[off+3] = 255
					}
				}
			}
			return
		}
		if src.a <= 0 {
			return
		}
		invA := 1 - src.a
		sr, sg, sbVal, sa := src.r, src.g, src.b, src.a
		for py := minY; py < maxY; py++ {
			cy := float64(py) + 0.5
			row := dst.Pix[(py-b.Min.Y)*dst.Stride:]
			for px := minX; px < maxX; px++ {
				if hasMaskBits && !clip.contains(px, py) {
					continue
				}
				lx, ly := inv.apply(float64(px)+0.5, cy)
				if lx >= x && lx < x1 && ly >= y && ly < y1 {
					off := (px - b.Min.X) * 4
					row[off] = toByte(sr + (float64(row[off])/255)*invA)
					row[off+1] = toByte(sg + (float64(row[off+1])/255)*invA)
					row[off+2] = toByte(sbVal + (float64(row[off+2])/255)*invA)
					row[off+3] = toByte(sa + (float64(row[off+3])/255)*invA)
				}
			}
		}
		return
	}
	for py := minY; py < maxY; py++ {
		cy := float64(py) + 0.5
		for px := minX; px < maxX; px++ {
			if hasMaskBits && !clip.contains(px, py) {
				continue
			}
			lx, ly := inv.apply(float64(px)+0.5, cy)
			if lx >= x && lx < x1 && ly >= y && ly < y1 {
				src.blend(dst, nil, px, py, 1, composite)
			}
		}
	}
}

func strokeTransformedRect(dst *image.RGBA, clip *clipMask, m affine, x, y, w, h, lineWidth float64, src paint, composite core.CompositeOp) {
	x, y, w, h = normalizeRect(x, y, w, h)
	if (w <= 0 && h <= 0) || lineWidth <= 0 || clip.empty() {
		return
	}
	inv, ok := m.invert()
	if !ok {
		return
	}
	half := lineWidth / 2
	ox, oy, ow, oh := x-half, y-half, w+lineWidth, h+lineWidth
	ix0, iy0, ix1, iy1 := x+half, y+half, x+w-half, y+h-half
	hasHole := ix0 < ix1 && iy0 < iy1

	b := dst.Bounds()
	minX, minY, maxX, maxY, visible := transformedBounds(m, ox, oy, ow, oh, b.Dx(), b.Dy())
	if !visible {
		return
	}
	cb := clip.rect(b)
	minX = max(minX, cb.Min.X)
	minY = max(minY, cb.Min.Y)
	maxX = min(maxX, cb.Max.X)
	maxY = min(maxY, cb.Max.Y)
	for py := minY; py < maxY; py++ {
		cy := float64(py) + 0.5
		for px := minX; px < maxX; px++ {
			if clip != nil && !clip.contains(px, py) {
				continue
			}
			lx, ly := inv.apply(float64(px)+0.5, cy)
			if lx < ox || lx >= ox+ow || ly < oy || ly >= oy+oh {
				continue
			}
			if hasHole && lx > ix0 && lx < ix1 && ly > iy0 && ly < iy1 {
				continue
			}
			src.blend(dst, nil, px, py, 1, composite)
		}
	}
}

func clearTransformedRect(dst *image.RGBA, clip *clipMask, m affine, x, y, w, h float64) {
	x, y, w, h = normalizeRect(x, y, w, h)
	if w <= 0 || h <= 0 || clip.empty() {
		return
	}
	inv, ok := m.invert()
	if !ok {
		return
	}
	b := dst.Bounds()
	minX, minY, maxX, maxY, visible := transformedBounds(m, x, y, w, h, b.Dx(), b.Dy())
	if !visible {
		return
	}
	cb := clip.rect(b)
	minX = max(minX, cb.Min.X)
	minY = max(minY, cb.Min.Y)
	maxX = min(maxX, cb.Max.X)
	maxY = min(maxY, cb.Max.Y)
	for py := minY; py < maxY; py++ {
		cy := float64(py) + 0.5
		for px := minX; px < maxX; px++ {
			if clip != nil && !clip.contains(px, py) {
				continue
			}
			lx, ly := inv.apply(float64(px)+0.5, cy)
			if lx >= x && lx < x+w && ly >= y && ly < y+h {
				off := dst.PixOffset(px, py)
				dst.Pix[off] = 0
				dst.Pix[off+1] = 0
				dst.Pix[off+2] = 0
				dst.Pix[off+3] = 0
			}
		}
	}
}

func drawTransformedImage(dst *image.RGBA, clip *clipMask, m affine, src image.Image, sx, sy, sw, sh, dx, dy, dw, dh, alpha float64, tinted bool, tint core.Color, composite core.CompositeOp) {
	if sw == 0 || sh == 0 || dw == 0 || dh == 0 || clip.empty() {
		return
	}
	inv, ok := m.invert()
	if !ok {
		return
	}
	db := dst.Bounds()
	nx, ny, nw, nh := normalizeRect(dx, dy, dw, dh)
	minX, minY, maxX, maxY, visible := transformedBounds(m, nx, ny, nw, nh, db.Dx(), db.Dy())
	if !visible {
		return
	}
	cb := clip.rect(db)
	minX = max(minX, cb.Min.X)
	minY = max(minY, cb.Min.Y)
	maxX = min(maxX, cb.Max.X)
	maxY = min(maxY, cb.Max.Y)
	var tr, tg, tb, ta float64 = 1, 1, 1, 1
	if tinted && tint != core.RGB(0xffffff) {
		ta = float64(tint&0xff) / 255
		if ta <= 0 {
			return
		}
		tr = float64(tint>>24&0xff) / 255
		tg = float64(tint>>16&0xff) / 255
		tb = float64(tint>>8&0xff) / 255
	}
	sb := src.Bounds()
	effA := alpha * ta
	hasMaskBits := clip != nil && clip.bits != nil
	nx1, ny1 := nx+nw, ny+nh
	switch sImg := src.(type) {
	case *image.RGBA:
		for py := minY; py < maxY; py++ {
			cy := float64(py) + 0.5
			for px := minX; px < maxX; px++ {
				if hasMaskBits && !clip.contains(px, py) {
					continue
				}
				lx, ly := inv.apply(float64(px)+0.5, cy)
				if lx < nx || lx >= nx1 || ly < ny || ly >= ny1 {
					continue
				}
				u := (lx - dx) / dw
				v := (ly - dy) / dh
				ix := sb.Min.X + int(math.Floor(sx+u*sw))
				iy := sb.Min.Y + int(math.Floor(sy+v*sh))
				ix = min(max(ix, sb.Min.X), sb.Max.X-1)
				iy = min(max(iy, sb.Min.Y), sb.Max.Y-1)

				soff := (iy-sImg.Rect.Min.Y)*sImg.Stride + (ix-sImg.Rect.Min.X)*4
				a8 := sImg.Pix[soff+3]
				if a8 == 0 {
					continue
				}
				sr := (float64(sImg.Pix[soff]) / 255) * tr * effA
				sg := (float64(sImg.Pix[soff+1]) / 255) * tg * effA
				sbVal := (float64(sImg.Pix[soff+2]) / 255) * tb * effA
				sa := (float64(a8) / 255) * effA
				blend(dst, nil, px, py, sr, sg, sbVal, sa, composite)
			}
		}
	case *image.NRGBA:
		for py := minY; py < maxY; py++ {
			cy := float64(py) + 0.5
			for px := minX; px < maxX; px++ {
				if hasMaskBits && !clip.contains(px, py) {
					continue
				}
				lx, ly := inv.apply(float64(px)+0.5, cy)
				if lx < nx || lx >= nx1 || ly < ny || ly >= ny1 {
					continue
				}
				u := (lx - dx) / dw
				v := (ly - dy) / dh
				ix := sb.Min.X + int(math.Floor(sx+u*sw))
				iy := sb.Min.Y + int(math.Floor(sy+v*sh))
				ix = min(max(ix, sb.Min.X), sb.Max.X-1)
				iy = min(max(iy, sb.Min.Y), sb.Max.Y-1)

				soff := (iy-sImg.Rect.Min.Y)*sImg.Stride + (ix-sImg.Rect.Min.X)*4
				a8 := uint32(sImg.Pix[soff+3])
				if a8 == 0 {
					continue
				}
				a16 := a8 | (a8 << 8)
				r16 := ((uint32(sImg.Pix[soff]) | (uint32(sImg.Pix[soff]) << 8)) * a8) / 0xff
				g16 := ((uint32(sImg.Pix[soff+1]) | (uint32(sImg.Pix[soff+1]) << 8)) * a8) / 0xff
				b16 := ((uint32(sImg.Pix[soff+2]) | (uint32(sImg.Pix[soff+2]) << 8)) * a8) / 0xff
				sr := (float64(r16) / 65535) * tr * effA
				sg := (float64(g16) / 65535) * tg * effA
				sbVal := (float64(b16) / 65535) * tb * effA
				sa := (float64(a16) / 65535) * effA
				blend(dst, nil, px, py, sr, sg, sbVal, sa, composite)
			}
		}
	default:
		for py := minY; py < maxY; py++ {
			cy := float64(py) + 0.5
			for px := minX; px < maxX; px++ {
				if hasMaskBits && !clip.contains(px, py) {
					continue
				}
				lx, ly := inv.apply(float64(px)+0.5, cy)
				if lx < nx || lx >= nx1 || ly < ny || ly >= ny1 {
					continue
				}
				u := (lx - dx) / dw
				v := (ly - dy) / dh
				ix := sb.Min.X + int(math.Floor(sx+u*sw))
				iy := sb.Min.Y + int(math.Floor(sy+v*sh))
				ix = min(max(ix, sb.Min.X), sb.Max.X-1)
				iy = min(max(iy, sb.Min.Y), sb.Max.Y-1)

				r16, g16, b16, a16 := src.At(ix, iy).RGBA()
				if a16 == 0 {
					continue
				}
				sr := (float64(r16) / 65535) * tr * effA
				sg := (float64(g16) / 65535) * tg * effA
				sbVal := (float64(b16) / 65535) * tb * effA
				sa := (float64(a16) / 65535) * effA
				blend(dst, nil, px, py, sr, sg, sbVal, sa, composite)
			}
		}
	}
}

type meshVert struct {
	x, y, u, v float64
	r, g, b, a float64
}

func drawVerticesMesh(dst *image.RGBA, clipRect image.Rectangle, mask *clipMask, m affine, src image.Image, ptsW, ptsH float64, vertices []core.CanvasVertex, alpha float64, nearest bool, composite core.CompositeOp) {
	if mask.empty() {
		return
	}
	db := dst.Bounds().Intersect(clipRect)
	if mask != nil {
		db = db.Intersect(mask.bounds)
	}
	if db.Empty() {
		return
	}
	sb := src.Bounds()
	sw, sh := sb.Dx(), sb.Dy()
	if sw <= 0 || sh <= 0 || ptsW <= 0 || ptsH <= 0 {
		return
	}
	uScale := float64(sw) / ptsW
	vScale := float64(sh) / ptsH

	edgeFunc := func(ax, ay, bx, by, px, py float64) float64 {
		return float64(-(by-ay)*(px-ax)) + float64((bx-ax)*(py-ay))
	}
	edgeTie := func(ax, ay, bx, by float64) bool {
		dy := by - ay
		return dy < 0 || (dy == 0 && bx-ax > 0)
	}
	covers := func(val float64, tie bool) bool {
		return val > 0 || (val == 0 && tie)
	}

	srcRGBA, isRGBA := src.(*image.RGBA)
	srcNRGBA, isNRGBA := src.(*image.NRGBA)
	sampleAt := func(x, y int) (float64, float64, float64, float64) {
		if isRGBA {
			off := (sb.Min.Y+y-srcRGBA.Rect.Min.Y)*srcRGBA.Stride + (sb.Min.X+x-srcRGBA.Rect.Min.X)*4
			return float64(srcRGBA.Pix[off]) / 255, float64(srcRGBA.Pix[off+1]) / 255, float64(srcRGBA.Pix[off+2]) / 255, float64(srcRGBA.Pix[off+3]) / 255
		}
		if isNRGBA {
			off := (sb.Min.Y+y-srcNRGBA.Rect.Min.Y)*srcNRGBA.Stride + (sb.Min.X+x-srcNRGBA.Rect.Min.X)*4
			a8 := uint32(srcNRGBA.Pix[off+3])
			a16 := a8 | (a8 << 8)
			r16 := ((uint32(srcNRGBA.Pix[off]) | (uint32(srcNRGBA.Pix[off]) << 8)) * a8) / 0xff
			g16 := ((uint32(srcNRGBA.Pix[off+1]) | (uint32(srcNRGBA.Pix[off+1]) << 8)) * a8) / 0xff
			b16 := ((uint32(srcNRGBA.Pix[off+2]) | (uint32(srcNRGBA.Pix[off+2]) << 8)) * a8) / 0xff
			return float64(r16) / 65535, float64(g16) / 65535, float64(b16) / 65535, float64(a16) / 65535
		}
		r16, g16, b16, a16 := src.At(sb.Min.X+x, sb.Min.Y+y).RGBA()
		return float64(r16) / 65535, float64(g16) / 65535, float64(b16) / 65535, float64(a16) / 65535
	}

	sampleTex := func(u, v float64) (r, g, b, a float64) {
		if math.IsNaN(u) || math.IsInf(u, 0) {
			u = 0
		}
		if math.IsNaN(v) || math.IsInf(v, 0) {
			v = 0
		}
		u = min(max(u, 0), float64(sw-1))
		v = min(max(v, 0), float64(sh-1))
		if nearest {
			ix := min(max(int(math.Floor(u+0.5)), 0), sw-1)
			iy := min(max(int(math.Floor(v+0.5)), 0), sh-1)
			return sampleAt(ix, iy)
		}
		x0 := int(math.Floor(u))
		y0 := int(math.Floor(v))
		x1 := min(x0+1, sw-1)
		y1 := min(y0+1, sh-1)
		fx := u - float64(x0)
		fy := v - float64(y0)
		r00, g00, b00, a00 := sampleAt(x0, y0)
		r10, g10, b10, a10 := sampleAt(x1, y0)
		r01, g01, b01, a01 := sampleAt(x0, y1)
		r11, g11, b11, a11 := sampleAt(x1, y1)
		lerp := func(p00, p10, p01, p11 float64) float64 {
			top := p00 + float64((p10-p00)*fx)
			bot := p01 + float64((p11-p01)*fx)
			return top + float64((bot-top)*fy)
		}
		return lerp(r00, r10, r01, r11), lerp(g00, g10, g01, g11), lerp(b00, b10, b01, b11), lerp(a00, a10, a01, a11)
	}
	hasMaskBits := mask != nil && mask.bits != nil

	for i := 0; i+2 < len(vertices); i += 3 {
		var tri [3]meshVert
		for j, cv := range vertices[i : i+3] {
			px, py := m.apply(float64(cv.Position.X), float64(cv.Position.Y))
			var cr, cg, cb, ca float64 = 1, 1, 1, 1
			if cv.Color != 0 {
				ca = float64(cv.Color&0xff) / 255
				cr = (float64(cv.Color>>24&0xff) / 255) * ca
				cg = (float64(cv.Color>>16&0xff) / 255) * ca
				cb = (float64(cv.Color>>8&0xff) / 255) * ca
			}
			tri[j] = meshVert{
				x: px, y: py,
				u: float64(float64(cv.TexCoord.X)*uScale) - 0.5,
				v: float64(float64(cv.TexCoord.Y)*vScale) - 0.5,
				r: cr, g: cg, b: cb, a: ca,
			}
		}
		a, b, c := tri[0], tri[1], tri[2]
		area := edgeFunc(a.x, a.y, b.x, b.y, c.x, c.y)
		if area == 0 || math.IsNaN(area) || math.IsInf(area, 0) {
			continue
		}
		if area < 0 {
			b, c = c, b
			area = -area
		}
		invArea := 1 / area
		loX := math.Max(float64(db.Min.X), math.Floor(min(a.x, b.x, c.x)))
		hiX := math.Min(float64(db.Max.X), math.Ceil(max(a.x, b.x, c.x)))
		loY := math.Max(float64(db.Min.Y), math.Floor(min(a.y, b.y, c.y)))
		hiY := math.Min(float64(db.Max.Y), math.Ceil(max(a.y, b.y, c.y)))
		if !(loX < hiX) || !(loY < hiY) {
			continue
		}
		minX, maxX := int(loX), int(hiX)
		minY, maxY := int(loY), int(hiY)
		t0 := edgeTie(b.x, b.y, c.x, c.y)
		t1 := edgeTie(c.x, c.y, a.x, a.y)
		t2 := edgeTie(a.x, a.y, b.x, b.y)
		for py := minY; py < maxY; py++ {
			fy := float64(py) + 0.5
			for px := minX; px < maxX; px++ {
				fx := float64(px) + 0.5
				w0 := edgeFunc(b.x, b.y, c.x, c.y, fx, fy)
				if !covers(w0, t0) {
					continue
				}
				w1 := edgeFunc(c.x, c.y, a.x, a.y, fx, fy)
				if !covers(w1, t1) {
					continue
				}
				w2 := edgeFunc(a.x, a.y, b.x, b.y, fx, fy)
				if !covers(w2, t2) {
					continue
				}
				l0, l1, l2 := w0*invArea, w1*invArea, w2*invArea
				tu := float64(l0*a.u) + float64(l1*b.u) + float64(l2*c.u)
				tv := float64(l0*a.v) + float64(l1*b.v) + float64(l2*c.v)
				tr, tg, tb, ta := sampleTex(tu, tv)
				vr := float64(l0*a.r) + float64(l1*b.r) + float64(l2*c.r)
				vg := float64(l0*a.g) + float64(l1*b.g) + float64(l2*c.g)
				vb := float64(l0*a.b) + float64(l1*b.b) + float64(l2*c.b)
				va := float64(l0*a.a) + float64(l1*b.a) + float64(l2*c.a)
				sa := ta * va * alpha
				if sa <= 0 {
					continue
				}
				sr := tr * vr * alpha
				sg := tg * vg * alpha
				sbVal := tb * vb * alpha
				if hasMaskBits && !mask.contains(px, py) {
					continue
				}
				blend(dst, nil, px, py, sr, sg, sbVal, sa, composite)
			}
		}
	}
}

func premulFromColor(c core.Color, globalAlpha float64) (r, g, b, a float64) {
	if c == core.Transparent {
		return 0, 0, 0, 0
	}
	a = (float64(c&0xff) / 255) * globalAlpha
	r = (float64(c>>24&0xff) / 255) * a
	g = (float64(c>>16&0xff) / 255) * a
	b = (float64(c>>8&0xff) / 255) * a
	return r, g, b, a
}

func clamp01(v float64) float64 {
	if math.IsNaN(v) || v < 0 {
		return 0
	}
	if v > 1 {
		return 1
	}
	return v
}

func toByte(v float64) uint8 {
	return uint8(math.Round(clamp01(v) * 255))
}

type pathPt struct {
	x, y float64
}

type pathSub struct {
	pts    []pathPt
	closed bool
}

type polyEdge struct {
	x0, y0, x1, y1 float64
}

type scanCrossing struct {
	x   float64
	dir int
}

func shiftPathSubs(subs []pathSub, curSub []pathPt, closeCur bool, shift affine) []pathSub {
	needShift := shift.a != 1 || shift.b != 0 || shift.c != 0 || shift.d != 1 || shift.e != 0 || shift.f != 0
	minPts := 2
	if closeCur {
		minPts = 3
	}
	if !needShift {
		if len(curSub) >= minPts {
			return append(slices.Clone(subs), pathSub{pts: curSub, closed: closeCur})
		}
		return subs
	}
	out := make([]pathSub, 0, len(subs)+1)
	for _, sub := range subs {
		pts := make([]pathPt, len(sub.pts))
		for i, p := range sub.pts {
			px, py := shift.apply(p.x, p.y)
			pts[i] = pathPt{x: px, y: py}
		}
		out = append(out, pathSub{pts: pts, closed: sub.closed})
	}
	if len(curSub) >= minPts {
		pts := make([]pathPt, len(curSub))
		for i, p := range curSub {
			px, py := shift.apply(p.x, p.y)
			pts[i] = pathPt{x: px, y: py}
		}
		out = append(out, pathSub{pts: pts, closed: closeCur})
	}
	return out
}

func intersectClipPolygons(cur *clipMask, full image.Rectangle, subs []pathSub, evenOdd bool) *clipMask {
	cb := cur.rect(full)
	if cb.Empty() || len(subs) == 0 {
		return &clipMask{}
	}
	var edges []polyEdge
	minY, maxY := math.Inf(1), math.Inf(-1)
	for _, sub := range subs {
		n := len(sub.pts)
		if n < 3 {
			continue
		}
		for i := range n {
			p0 := sub.pts[i]
			p1 := sub.pts[(i+1)%n]
			if p0.y == p1.y {
				continue
			}
			edges = append(edges, polyEdge{x0: p0.x, y0: p0.y, x1: p1.x, y1: p1.y})
			if p0.y < minY {
				minY = p0.y
			}
			if p1.y < minY {
				minY = p1.y
			}
			if p0.y > maxY {
				maxY = p0.y
			}
			if p1.y > maxY {
				maxY = p1.y
			}
		}
	}
	if len(edges) == 0 || math.IsNaN(minY) || math.IsNaN(maxY) {
		return &clipMask{}
	}
	yStart := clampIntRange(math.Floor(minY), cb.Min.Y, cb.Max.Y)
	yEnd := clampIntRange(math.Ceil(maxY), cb.Min.Y, cb.Max.Y)
	if yStart >= yEnd {
		return &clipMask{}
	}
	w := cb.Dx()
	h := cb.Dy()
	bits := make([]byte, w*h)
	bMinX, bMinY := w, h
	bMaxX, bMaxY := -1, -1
	var crossings []scanCrossing
	for py := yStart; py < yEnd; py++ {
		cy := float64(py) + 0.5
		crossings = crossings[:0]
		for _, e := range edges {
			if e.y0 <= cy && e.y1 > cy {
				ix := e.x0 + (cy-e.y0)*(e.x1-e.x0)/(e.y1-e.y0)
				crossings = append(crossings, scanCrossing{x: ix, dir: 1})
			} else if e.y1 <= cy && e.y0 > cy {
				ix := e.x0 + (cy-e.y0)*(e.x1-e.x0)/(e.y1-e.y0)
				crossings = append(crossings, scanCrossing{x: ix, dir: -1})
			}
		}
		if len(crossings) < 2 {
			continue
		}
		slices.SortFunc(crossings, func(a, b scanCrossing) int {
			return cmp.Compare(a.x, b.x)
		})
		winding := 0
		inside := false
		spanStart := 0.0
		rowIdx := (py - cb.Min.Y) * w
		for _, c := range crossings {
			winding += c.dir
			nowInside := winding != 0
			if evenOdd {
				nowInside = (winding & 1) != 0
			}
			if !inside && nowInside {
				spanStart = c.x
				inside = true
			} else if inside && !nowInside {
				if !math.IsNaN(spanStart) && !math.IsNaN(c.x) {
					px0 := clampIntRange(math.Ceil(spanStart-0.5), cb.Min.X, cb.Max.X)
					px1 := clampIntRange(math.Ceil(c.x-0.5), cb.Min.X, cb.Max.X)
					for px := px0; px < px1; px++ {
						if cur != nil && !cur.contains(px, py) {
							continue
						}
						lx := px - cb.Min.X
						ly := py - cb.Min.Y
						bits[rowIdx+lx] = 1
						if lx < bMinX {
							bMinX = lx
						}
						if lx > bMaxX {
							bMaxX = lx
						}
						if ly < bMinY {
							bMinY = ly
						}
						if ly > bMaxY {
							bMaxY = ly
						}
					}
				}
				inside = false
			}
		}
	}
	if bMaxX < bMinX {
		return &clipMask{}
	}
	return cropClipBits(cb, bits, bMinX, bMinY, bMaxX, bMaxY)
}

// fillPolygons rasterizes all polygon subpaths together with scanline winding (nonzero or even-odd), blending each covered pixel once so adjacent tiles sharing an edge neither crack nor double-blend.
func fillPolygons(dst *image.RGBA, clip *clipMask, subs []pathSub, evenOdd bool, src paint, composite core.CompositeOp) {
	b := dst.Bounds()
	w, h := b.Dx(), b.Dy()
	if w <= 0 || h <= 0 || clip.empty() {
		return
	}
	cb := clip.rect(b)
	var edges []polyEdge
	minY, maxY := math.Inf(1), math.Inf(-1)
	for _, sub := range subs {
		n := len(sub.pts)
		if n < 3 {
			continue
		}
		for i := range n {
			p0 := sub.pts[i]
			p1 := sub.pts[(i+1)%n]
			if p0.y == p1.y {
				continue
			}
			edges = append(edges, polyEdge{x0: p0.x, y0: p0.y, x1: p1.x, y1: p1.y})
			if p0.y < minY {
				minY = p0.y
			}
			if p1.y < minY {
				minY = p1.y
			}
			if p0.y > maxY {
				maxY = p0.y
			}
			if p1.y > maxY {
				maxY = p1.y
			}
		}
	}
	if len(edges) == 0 {
		return
	}
	yStart := max(cb.Min.Y, int(math.Floor(minY)))
	yEnd := min(cb.Max.Y, int(math.Ceil(maxY)))
	var crossings []scanCrossing
	for py := yStart; py < yEnd; py++ {
		cy := float64(py) + 0.5
		crossings = crossings[:0]
		for _, e := range edges {
			if e.y0 <= cy && e.y1 > cy {
				ix := e.x0 + (cy-e.y0)*(e.x1-e.x0)/(e.y1-e.y0)
				crossings = append(crossings, scanCrossing{x: ix, dir: 1})
			} else if e.y1 <= cy && e.y0 > cy {
				ix := e.x0 + (cy-e.y0)*(e.x1-e.x0)/(e.y1-e.y0)
				crossings = append(crossings, scanCrossing{x: ix, dir: -1})
			}
		}
		if len(crossings) < 2 {
			continue
		}
		slices.SortFunc(crossings, func(a, b scanCrossing) int {
			return cmp.Compare(a.x, b.x)
		})
		winding := 0
		inside := false
		spanStart := 0.0
		for _, c := range crossings {
			winding += c.dir
			nowInside := winding != 0
			if evenOdd {
				nowInside = (winding & 1) != 0
			}
			if !inside && nowInside {
				spanStart = c.x
				inside = true
			} else if inside && !nowInside {
				px0 := max(cb.Min.X, int(math.Ceil(spanStart-0.5)))
				px1 := min(cb.Max.X, int(math.Ceil(c.x-0.5)))
				for px := px0; px < px1; px++ {
					src.blend(dst, clip, px, py, 1, composite)
				}
				inside = false
			}
		}
	}
}

func strokePolygons(dst *image.RGBA, clip *clipMask, subs []pathSub, lineWidth float64, src paint, composite core.CompositeOp) {
	b := dst.Bounds()
	w, h := b.Dx(), b.Dy()
	if w <= 0 || h <= 0 || lineWidth <= 0 || clip.empty() {
		return
	}
	cb := clip.rect(b)
	half := lineWidth / 2
	halfSq := half * half
	for _, sub := range subs {
		n := len(sub.pts)
		if n < 2 {
			continue
		}
		segCount := n - 1
		if sub.closed {
			segCount = n
		}
		for i := range segCount {
			p0 := sub.pts[i]
			p1 := sub.pts[(i+1)%n]
			minX := max(cb.Min.X, int(math.Floor(min(p0.x, p1.x)-half)))
			maxX := min(cb.Max.X, int(math.Ceil(max(p0.x, p1.x)+half)))
			minY := max(cb.Min.Y, int(math.Floor(min(p0.y, p1.y)-half)))
			maxY := min(cb.Max.Y, int(math.Ceil(max(p0.y, p1.y)+half)))
			dx, dy := p1.x-p0.x, p1.y-p0.y
			lenSq := dx*dx + dy*dy
			for py := minY; py < maxY; py++ {
				cy := float64(py) + 0.5
				for px := minX; px < maxX; px++ {
					if clip != nil && !clip.contains(px, py) {
						continue
					}
					cx := float64(px) + 0.5
					t := 0.0
					if lenSq > 0 {
						t = clamp01(((cx-p0.x)*dx + (cy-p0.y)*dy) / lenSq)
					}
					qx, qy := p0.x+t*dx, p0.y+t*dy
					ddx, ddy := cx-qx, cy-qy
					if ddx*ddx+ddy*ddy <= halfSq {
						src.blend(dst, nil, px, py, 1, composite)
					}
				}
			}
		}
	}
}

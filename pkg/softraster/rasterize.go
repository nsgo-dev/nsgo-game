package softraster

import (
	"bytes"
	"image"
	"math"
	"slices"

	"github.com/nsgo-dev/nsgo/core"
)

type affine2D struct {
	a, b, c, d, e, f float64
}

func identityAffine2D() affine2D {
	return affine2D{a: 1, d: 1}
}

func rotateAroundAffine2D(cx, cy, angle float64) affine2D {
	sin, cos := math.Sincos(angle)
	t1 := affine2D{a: 1, d: 1, e: cx, f: cy}
	rot := affine2D{a: cos, b: sin, c: -sin, d: cos}
	t2 := affine2D{a: 1, d: 1, e: -cx, f: -cy}
	return t1.mul(rot).mul(t2)
}

func (m affine2D) mul(n affine2D) affine2D {
	return affine2D{
		a: m.a*n.a + m.c*n.b,
		b: m.b*n.a + m.d*n.b,
		c: m.a*n.c + m.c*n.d,
		d: m.b*n.c + m.d*n.d,
		e: m.a*n.e + m.c*n.f + m.e,
		f: m.b*n.e + m.d*n.f + m.f,
	}
}

func (m affine2D) apply(x, y float64) (float64, float64) {
	return m.a*x + m.c*y + m.e, m.b*x + m.d*y + m.f
}

func (m affine2D) invert() (affine2D, bool) {
	det := m.a*m.d - m.b*m.c
	if math.Abs(det) < 1e-12 {
		return affine2D{}, false
	}
	invDet := 1 / det
	return affine2D{
		a: m.d * invDet,
		b: -m.b * invDet,
		c: -m.c * invDet,
		d: m.a * invDet,
		e: (m.c*m.f - m.d*m.e) * invDet,
		f: (m.b*m.e - m.a*m.f) * invDet,
	}, true
}

func applyTransformOp(m affine2D, op core.DrawOp) affine2D {
	switch op.Kind {
	case core.DrawTranslate:
		return m.mul(affine2D{a: 1, d: 1, e: float64(op.X), f: float64(op.Y)})
	case core.DrawScale:
		return m.mul(affine2D{a: float64(op.X), d: float64(op.Y)})
	case core.DrawRotate:
		sin, cos := math.Sincos(float64(op.A()))
		return m.mul(affine2D{a: cos, b: sin, c: -sin, d: cos})
	case core.DrawTransform:
		return m.mul(affine2D{
			a: float64(op.X1), b: float64(op.Y1),
			c: float64(op.X2), d: float64(op.Y2),
			e: float64(op.X), f: float64(op.Y),
		})
	case core.DrawSetTransform:
		return affine2D{
			a: float64(op.X1), b: float64(op.Y1),
			c: float64(op.X2), d: float64(op.Y2),
			e: float64(op.X), f: float64(op.Y),
		}
	default:
		return m
	}
}

type pathRect2D struct {
	x, y, w, h float64
	m          affine2D
}

type pathSeg2D struct {
	x0, y0, x1, y1 float64
}

type rasterState struct {
	m           affine2D
	alpha       float64
	fillColor   core.Color
	strokeColor core.Color
	lineWidth   float64
	clip        image.Rectangle
}

// Skipped counts what Rasterize could not draw, so a caller can say the image is partial.
type Skipped struct {
	// Ops counts the operations it skipped by DrawKind name.
	Ops map[string]int
	// Images counts the images it could not resolve: URI, asset: and offscreen sources.
	Images int
}

func (r *Skipped) op(k core.DrawKind) {
	if r.Ops == nil {
		r.Ops = make(map[string]int)
	}
	r.Ops[k.String()]++
}

// rasterImage is an image source decoded for drawing, with its pixels per point on each axis.
type rasterImage struct {
	img      image.Image
	ppx, ppy float64
}

// Rasterize plays a recorded core.Drawing into a width by height RGBA image over bg with the rasterizer behind NSGo Game's MCP screenshots, and reports what it skipped. It draws rectangles, paths of lines, arcs and Bezier curves (filled and stroked), Clear, Clip, images, atlas sprites, and textured vertex meshes (DrawVertices) with their transforms and global alpha, all blended source-over. It skips round rectangles, ellipses, text and gradients, and draws without composite modes other than source-over, line dashes and shadows, counting each such op in Skipped.Ops. Images resolve from in-memory sources (Pixels or Data) and against the drawing's own buffers, which the operations index; URI, asset: and offscreen sources count in Skipped.Images. A zero or transparent bg leaves the image transparent. A size that is not positive gives an empty image; it does not check the size against MaxSide and MaxPixels, which RenderRGBA does.
func Rasterize(d *core.Drawing, width, height int, bg core.Color) (*image.RGBA, Skipped) {
	var skipped Skipped
	if width <= 0 || height <= 0 {
		return image.NewRGBA(image.Rectangle{}), skipped
	}
	dst := image.NewRGBA(image.Rect(0, 0, width, height))
	if bg != 0 && bg != core.Transparent {
		r, g, b, a := premulFromColor(bg, 1)
		if a > 0 {
			rb, gb, bb, ab := toByte2D(r), toByte2D(g), toByte2D(b), toByte2D(a)
			row0 := dst.Pix[:width*4]
			for x := range width {
				off := x * 4
				row0[off] = rb
				row0[off+1] = gb
				row0[off+2] = bb
				row0[off+3] = ab
			}
			for y := 1; y < height; y++ {
				copy(dst.Pix[y*dst.Stride:y*dst.Stride+width*4], row0)
			}
		}
	}

	fullClip := image.Rect(0, 0, width, height)
	cur := rasterState{
		m:           identityAffine2D(),
		alpha:       1,
		fillColor:   core.RGB(0x000000),
		strokeColor: core.RGB(0x000000),
		lineWidth:   1,
		clip:        fullClip,
	}
	var stack []rasterState
	var rects []pathRect2D
	var segs []pathSeg2D
	var hasPen bool
	var penX, penY, subX, subY float64
	var decoded map[string]image.Image

	// resolveImage returns the pixels of an in-memory source (Pixels or Data). URI, asset: and Offscreen sources are not loaded here; they are counted in skipped.images.
	resolveImage := func(src *core.ImageSource) (rasterImage, bool) {
		if src == nil {
			return rasterImage{}, false
		}
		var img image.Image
		switch {
		case src.Pixels != nil:
			img = src.Pixels
		case len(src.Data) > 0:
			// Looking up with string(src.Data) in the index expression does not copy the bytes.
			if cached, ok := decoded[string(src.Data)]; ok {
				img = cached
			} else {
				dec, _, err := image.Decode(bytes.NewReader(src.Data))
				if err != nil {
					return rasterImage{}, false
				}
				if decoded == nil {
					decoded = make(map[string]image.Image)
				}
				decoded[string(src.Data)] = dec
				img = dec
			}
		default:
			return rasterImage{}, false
		}
		b := img.Bounds()
		if b.Empty() {
			return rasterImage{}, false
		}
		ri := rasterImage{img: img, ppx: 1, ppy: 1}
		// Without Size an in-memory image measures its pixels in points; with Size, source rectangles are in the image's points.
		if src.Size.Width > 0 && src.Size.Height > 0 {
			ri.ppx = float64(b.Dx()) / float64(src.Size.Width)
			ri.ppy = float64(b.Dy()) / float64(src.Size.Height)
		}
		return ri, true
	}

	for i := range d.Ops {
		op := d.Ops[i]
		switch op.Kind {
		case core.DrawSave:
			stack = append(stack, cur)
		case core.DrawRestore:
			if n := len(stack); n > 0 {
				cur = stack[n-1]
				stack = stack[:n-1]
			}
		case core.DrawTranslate, core.DrawScale, core.DrawRotate, core.DrawTransform, core.DrawSetTransform:
			cur.m = applyTransformOp(cur.m, op)
		case core.DrawAlpha:
			cur.alpha = clamp01Float(float64(op.A()))
		case core.DrawFillColor:
			cur.fillColor = op.Color
		case core.DrawStrokeColor:
			cur.strokeColor = op.Color
		case core.DrawLineWidth:
			if op.W > 0 {
				cur.lineWidth = float64(op.W)
			}
		case core.DrawBeginPath:
			rects = rects[:0]
			segs = segs[:0]
			hasPen = false
		case core.DrawRect:
			rects = append(rects, pathRect2D{
				x: float64(op.X), y: float64(op.Y),
				w: float64(op.W), h: float64(op.H),
				m: cur.m,
			})
		case core.DrawMoveTo:
			penX, penY = cur.m.apply(float64(op.X), float64(op.Y))
			subX, subY = penX, penY
			hasPen = true
		case core.DrawLineTo:
			nx, ny := cur.m.apply(float64(op.X), float64(op.Y))
			if hasPen {
				segs = append(segs, pathSeg2D{x0: penX, y0: penY, x1: nx, y1: ny})
			} else {
				subX, subY = nx, ny
				hasPen = true
			}
			penX, penY = nx, ny
		case core.DrawQuadTo, core.DrawCubicTo:
			// An affine transform maps a Bezier curve to the Bezier curve of the mapped control points, so flatten in pixels.
			c1x, c1y := cur.m.apply(float64(op.X1), float64(op.Y1))
			c2x, c2y := c1x, c1y
			if op.Kind == core.DrawCubicTo {
				c2x, c2y = cur.m.apply(float64(op.X2), float64(op.Y2))
			}
			ex, ey := cur.m.apply(float64(op.X), float64(op.Y))
			if !hasPen {
				penX, penY = c1x, c1y
				subX, subY = c1x, c1y
				hasPen = true
			}
			x0, y0 := penX, penY
			length := math.Hypot(c1x-x0, c1y-y0) + math.Hypot(c2x-c1x, c2y-c1y) + math.Hypot(ex-c2x, ey-c2y)
			steps := min(256, max(8, int(math.Ceil(length/2))))
			for i := 1; i <= steps; i++ {
				t := float64(i) / float64(steps)
				u := 1 - t
				var px, py float64
				if op.Kind == core.DrawQuadTo {
					px = u*u*x0 + 2*u*t*c1x + t*t*ex
					py = u*u*y0 + 2*u*t*c1y + t*t*ey
				} else {
					px = u*u*u*x0 + 3*u*u*t*c1x + 3*u*t*t*c2x + t*t*t*ex
					py = u*u*u*y0 + 3*u*u*t*c1y + 3*u*t*t*c2y + t*t*t*ey
				}
				segs = append(segs, pathSeg2D{x0: penX, y0: penY, x1: px, y1: py})
				penX, penY = px, py
			}
		case core.DrawRoundRect, core.DrawEllipse, core.DrawFillText, core.DrawStrokeText, core.DrawFillGradient, core.DrawStrokeGradient:
			skipped.op(op.Kind)
		case core.DrawComposite:
			if op.Composite() != core.CompositeSourceOver {
				skipped.op(op.Kind)
			}
		case core.DrawLineDash:
			if dash := d.OpDash(&op); dash != nil && len(*dash) > 0 {
				skipped.op(op.Kind)
			}
		case core.DrawShadow:
			if op.Color != core.Transparent && op.Color&0xff != 0 {
				skipped.op(op.Kind)
			}
		case core.DrawClosePath:
			if hasPen && (penX != subX || penY != subY) {
				segs = append(segs, pathSeg2D{x0: penX, y0: penY, x1: subX, y1: subY})
				penX, penY = subX, subY
			}
		case core.DrawArc:
			r := float64(op.R())
			if r <= 0 {
				continue
			}
			a0, a1 := float64(op.A0()), float64(op.A1())
			sweep := a1 - a0
			if op.CCW() {
				if sweep > 0 {
					sweep -= 2 * math.Pi * math.Ceil(sweep/(2*math.Pi))
				}
			} else {
				if sweep < 0 {
					sweep += 2 * math.Pi * math.Ceil(-sweep/(2*math.Pi))
				}
			}
			if math.Abs(sweep) > 2*math.Pi {
				if op.CCW() {
					sweep = -2 * math.Pi
				} else {
					sweep = 2 * math.Pi
				}
			}
			scale := max(math.Hypot(cur.m.a, cur.m.b), math.Hypot(cur.m.c, cur.m.d))
			steps := max(16, int(math.Ceil(math.Abs(sweep)*r*scale)))
			cx, cy := float64(op.X), float64(op.Y)
			for i := 0; i <= steps; i++ {
				ang := a0 + sweep*float64(i)/float64(steps)
				sn, cs := math.Sincos(ang)
				px, py := cur.m.apply(cx+r*cs, cy+r*sn)
				if i == 0 {
					if hasPen {
						segs = append(segs, pathSeg2D{x0: penX, y0: penY, x1: px, y1: py})
					} else {
						subX, subY = px, py
						hasPen = true
					}
				} else {
					segs = append(segs, pathSeg2D{x0: penX, y0: penY, x1: px, y1: py})
				}
				penX, penY = px, py
			}
		case core.DrawClip:
			if clipR, ok := pathBoundsRect(rects, segs, fullClip); ok {
				cur.clip = cur.clip.Intersect(clipR)
			}
		case core.DrawFill:
			sr, sg, sb, sa := premulFromColor(cur.fillColor, cur.alpha)
			if sa <= 0 || cur.clip.Empty() {
				continue
			}
			for _, r := range rects {
				fillTransformedRect2D(dst, cur.clip, r.m, r.x, r.y, r.w, r.h, sr, sg, sb, sa)
			}
			if len(segs) >= 3 {
				fillPolygon2D(dst, cur.clip, segs, sr, sg, sb, sa)
			}
		case core.DrawStroke:
			sr, sg, sb, sa := premulFromColor(cur.strokeColor, cur.alpha)
			if sa <= 0 || cur.lineWidth <= 0 || cur.clip.Empty() {
				continue
			}
			for _, r := range rects {
				strokeTransformedRect2D(dst, cur.clip, r.m, r.x, r.y, r.w, r.h, cur.lineWidth, sr, sg, sb, sa)
			}
			if len(segs) > 0 {
				scale := math.Sqrt(math.Hypot(cur.m.a, cur.m.b) * math.Hypot(cur.m.c, cur.m.d))
				lw := max(1, cur.lineWidth*scale)
				for _, seg := range segs {
					strokeSegment2D(dst, cur.clip, seg.x0, seg.y0, seg.x1, seg.y1, lw, sr, sg, sb, sa)
				}
			}
		case core.DrawClear:
			if cur.clip.Empty() {
				continue
			}
			clearTransformedRect2D(dst, cur.clip, cur.m, float64(op.X), float64(op.Y), float64(op.W), float64(op.H))
		case core.DrawImage:
			if cur.alpha <= 0 || cur.clip.Empty() {
				continue
			}
			ri, ok := resolveImage(d.Image(&op))
			if !ok {
				skipped.Images++
				continue
			}
			b := ri.img.Bounds()
			// The source rectangle is in the image's points; the destination defaults to the source's size in points.
			sx, sy, sw, sh := float64(op.X1), float64(op.Y1), float64(op.X2), float64(op.Y2)
			if sw == 0 && sh == 0 {
				sx, sy = 0, 0
				sw, sh = float64(b.Dx())/ri.ppx, float64(b.Dy())/ri.ppy
			}
			dx, dy, dw, dh := float64(op.X), float64(op.Y), float64(op.W), float64(op.H)
			if dw == 0 && dh == 0 {
				dw, dh = sw, sh
			}
			drawTransformedImage2D(dst, cur.clip, cur.m, ri.img, sx*ri.ppx, sy*ri.ppy, sw*ri.ppx, sh*ri.ppy, dx, dy, dw, dh, cur.alpha, op.Tinted(), op.Color)
		case core.DrawAtlas:
			if cur.alpha <= 0 || cur.clip.Empty() {
				continue
			}
			ri, ok := resolveImage(d.Image(&op))
			if !ok {
				skipped.Images++
				continue
			}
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
				m := cur.m.mul(affine2D{
					a: float64(t.A), b: float64(t.B),
					c: float64(t.C), d: float64(t.D),
					e: float64(t.TX), f: float64(t.TY),
				})
				sw, sh := float64(s.Rect.Size.Width), float64(s.Rect.Size.Height)
				drawTransformedImage2D(dst, cur.clip, m, ri.img, float64(s.Rect.Origin.X)*ri.ppx, float64(s.Rect.Origin.Y)*ri.ppy, sw*ri.ppx, sh*ri.ppy, 0, 0, sw, sh, cur.alpha, true, c)
			}
		case core.DrawVertices:
			vertices := d.MeshVertices(&op)
			if cur.alpha <= 0 || cur.clip.Empty() || len(vertices) < 3 {
				continue
			}
			ri, ok := resolveImage(d.Image(&op))
			if !ok {
				skipped.Images++
				continue
			}
			b := ri.img.Bounds()
			ptsW := float64(b.Dx()) / ri.ppx
			ptsH := float64(b.Dy()) / ri.ppy
			m := affine{a: cur.m.a, b: cur.m.b, c: cur.m.c, d: cur.m.d, e: cur.m.e, f: cur.m.f}
			drawVerticesMesh(dst, cur.clip, nil, m, ri.img, ptsW, ptsH, vertices, cur.alpha, op.Sampling() == core.ImageSamplingNearest, core.CompositeSourceOver)
		}
	}

	return dst, skipped
}

func pathBoundsRect(rects []pathRect2D, segs []pathSeg2D, full image.Rectangle) (image.Rectangle, bool) {
	has := false
	minX, minY := math.Inf(1), math.Inf(1)
	maxX, maxY := math.Inf(-1), math.Inf(-1)
	addPt := func(x, y float64) {
		has = true
		minX = min(minX, x)
		minY = min(minY, y)
		maxX = max(maxX, x)
		maxY = max(maxY, y)
	}
	for _, r := range rects {
		x0, y0 := r.m.apply(r.x, r.y)
		x1, y1 := r.m.apply(r.x+r.w, r.y)
		x2, y2 := r.m.apply(r.x+r.w, r.y+r.h)
		x3, y3 := r.m.apply(r.x, r.y+r.h)
		addPt(x0, y0)
		addPt(x1, y1)
		addPt(x2, y2)
		addPt(x3, y3)
	}
	for _, s := range segs {
		addPt(s.x0, s.y0)
		addPt(s.x1, s.y1)
	}
	if !has {
		return image.Rectangle{}, false
	}
	r := image.Rect(
		int(math.Ceil(minX-0.5)),
		int(math.Ceil(minY-0.5)),
		int(math.Ceil(maxX-0.5)),
		int(math.Ceil(maxY-0.5)),
	)
	return r.Intersect(full), true
}

func transformedBounds2D(m affine2D, x, y, w, h float64, clip image.Rectangle) (minX, minY, maxX, maxY int, ok bool) {
	x0, y0 := m.apply(x, y)
	x1, y1 := m.apply(x+w, y)
	x2, y2 := m.apply(x, y+h)
	x3, y3 := m.apply(x+w, y+h)

	loX := min(min(x0, x1), min(x2, x3))
	hiX := max(max(x0, x1), max(x2, x3))
	loY := min(min(y0, y1), min(y2, y3))
	hiY := max(max(y0, y1), max(y2, y3))

	minX = max(clip.Min.X, int(math.Floor(loX)))
	minY = max(clip.Min.Y, int(math.Floor(loY)))
	maxX = min(clip.Max.X, int(math.Ceil(hiX)))
	maxY = min(clip.Max.Y, int(math.Ceil(hiY)))
	return minX, minY, maxX, maxY, minX < maxX && minY < maxY
}

func normalizeRect2D(x, y, w, h float64) (float64, float64, float64, float64) {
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

func fillTransformedRect2D(dst *image.RGBA, clip image.Rectangle, m affine2D, x, y, w, h, sr, sg, sb, sa float64) {
	x, y, w, h = normalizeRect2D(x, y, w, h)
	if w <= 0 || h <= 0 {
		return
	}
	inv, ok := m.invert()
	if !ok {
		return
	}
	minX, minY, maxX, maxY, visible := transformedBounds2D(m, x, y, w, h, clip)
	if !visible {
		return
	}
	x1, y1 := x+w, y+h
	if sa >= 1 {
		rb, gb, bb := toByte2D(sr), toByte2D(sg), toByte2D(sb)
		for py := minY; py < maxY; py++ {
			cy := float64(py) + 0.5
			row := dst.Pix[(py-dst.Rect.Min.Y)*dst.Stride:]
			for px := minX; px < maxX; px++ {
				lx, ly := inv.apply(float64(px)+0.5, cy)
				if lx >= x && lx < x1 && ly >= y && ly < y1 {
					off := (px - dst.Rect.Min.X) * 4
					row[off] = rb
					row[off+1] = gb
					row[off+2] = bb
					row[off+3] = 255
				}
			}
		}
		return
	}
	invA := 1 - sa
	for py := minY; py < maxY; py++ {
		cy := float64(py) + 0.5
		row := dst.Pix[(py-dst.Rect.Min.Y)*dst.Stride:]
		for px := minX; px < maxX; px++ {
			lx, ly := inv.apply(float64(px)+0.5, cy)
			if lx >= x && lx < x1 && ly >= y && ly < y1 {
				off := (px - dst.Rect.Min.X) * 4
				row[off] = toByte2D(sr + (float64(row[off])/255)*invA)
				row[off+1] = toByte2D(sg + (float64(row[off+1])/255)*invA)
				row[off+2] = toByte2D(sb + (float64(row[off+2])/255)*invA)
				row[off+3] = toByte2D(sa + (float64(row[off+3])/255)*invA)
			}
		}
	}
}

func strokeTransformedRect2D(dst *image.RGBA, clip image.Rectangle, m affine2D, x, y, w, h, lineWidth, sr, sg, sb, sa float64) {
	x, y, w, h = normalizeRect2D(x, y, w, h)
	if (w <= 0 && h <= 0) || lineWidth <= 0 {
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

	minX, minY, maxX, maxY, visible := transformedBounds2D(m, ox, oy, ow, oh, clip)
	if !visible {
		return
	}
	for py := minY; py < maxY; py++ {
		cy := float64(py) + 0.5
		for px := minX; px < maxX; px++ {
			lx, ly := inv.apply(float64(px)+0.5, cy)
			if lx < ox || lx >= ox+ow || ly < oy || ly >= oy+oh {
				continue
			}
			if hasHole && lx > ix0 && lx < ix1 && ly > iy0 && ly < iy1 {
				continue
			}
			blendOver2D(dst, px, py, sr, sg, sb, sa)
		}
	}
}

func clearTransformedRect2D(dst *image.RGBA, clip image.Rectangle, m affine2D, x, y, w, h float64) {
	x, y, w, h = normalizeRect2D(x, y, w, h)
	if w <= 0 || h <= 0 {
		return
	}
	inv, ok := m.invert()
	if !ok {
		return
	}
	minX, minY, maxX, maxY, visible := transformedBounds2D(m, x, y, w, h, clip)
	if !visible {
		return
	}
	for py := minY; py < maxY; py++ {
		cy := float64(py) + 0.5
		for px := minX; px < maxX; px++ {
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

func fillPolygon2D(dst *image.RGBA, clip image.Rectangle, segs []pathSeg2D, sr, sg, sb, sa float64) {
	minY, maxY := math.Inf(1), math.Inf(-1)
	for _, s := range segs {
		minY = min(minY, min(s.y0, s.y1))
		maxY = max(maxY, max(s.y0, s.y1))
	}
	y0 := max(clip.Min.Y, int(math.Floor(minY)))
	y1 := min(clip.Max.Y, int(math.Ceil(maxY)))
	var xs []float64
	for py := y0; py < y1; py++ {
		cy := float64(py) + 0.5
		xs = xs[:0]
		for _, s := range segs {
			if (s.y0 <= cy && s.y1 > cy) || (s.y1 <= cy && s.y0 > cy) {
				t := (cy - s.y0) / (s.y1 - s.y0)
				xs = append(xs, s.x0+t*(s.x1-s.x0))
			}
		}
		if len(xs) < 2 {
			continue
		}
		slices.Sort(xs)
		for i := 0; i+1 < len(xs); i += 2 {
			px0 := max(clip.Min.X, int(math.Ceil(xs[i]-0.5)))
			px1 := min(clip.Max.X, int(math.Ceil(xs[i+1]-0.5)))
			for px := px0; px < px1; px++ {
				blendOver2D(dst, px, py, sr, sg, sb, sa)
			}
		}
	}
}

func strokeSegment2D(dst *image.RGBA, clip image.Rectangle, x0, y0, x1, y1, lw, sr, sg, sb, sa float64) {
	if lw <= 1.25 {
		drawLineBresenham(dst, clip, int(math.Floor(x0)), int(math.Floor(y0)), int(math.Floor(x1)), int(math.Floor(y1)), sr, sg, sb, sa)
		return
	}
	half := lw / 2
	minX := max(clip.Min.X, int(math.Floor(min(x0, x1)-half)))
	maxX := min(clip.Max.X, int(math.Ceil(max(x0, x1)+half)))
	minY := max(clip.Min.Y, int(math.Floor(min(y0, y1)-half)))
	maxY := min(clip.Max.Y, int(math.Ceil(max(y0, y1)+half)))
	dx, dy := x1-x0, y1-y0
	lenSq := dx*dx + dy*dy
	halfSq := half * half
	for py := minY; py < maxY; py++ {
		cy := float64(py) + 0.5
		for px := minX; px < maxX; px++ {
			cx := float64(px) + 0.5
			var t float64
			if lenSq > 0 {
				t = clamp01Float(((cx-x0)*dx + (cy-y0)*dy) / lenSq)
			}
			qx, qy := x0+t*dx, y0+t*dy
			ddx, ddy := cx-qx, cy-qy
			if ddx*ddx+ddy*ddy <= halfSq {
				blendOver2D(dst, px, py, sr, sg, sb, sa)
			}
		}
	}
}

func drawTransformedImage2D(dst *image.RGBA, clip image.Rectangle, m affine2D, src image.Image, sx, sy, sw, sh, dx, dy, dw, dh, alpha float64, tinted bool, tint core.Color) {
	if sw == 0 || sh == 0 || dw == 0 || dh == 0 {
		return
	}
	inv, ok := m.invert()
	if !ok {
		return
	}
	nx, ny, nw, nh := normalizeRect2D(dx, dy, dw, dh)
	minX, minY, maxX, maxY, visible := transformedBounds2D(m, nx, ny, nw, nh, clip)
	if !visible {
		return
	}

	var tr, tg, tb, ta float64 = 1, 1, 1, 1
	if tinted && tint != 0 && tint != core.RGB(0xffffff) {
		tr = float64(tint>>24&0xff) / 255
		tg = float64(tint>>16&0xff) / 255
		tb = float64(tint>>8&0xff) / 255
		ta = float64(tint&0xff) / 255
		if ta <= 0 {
			return
		}
	}

	sb := src.Bounds()
	effA := alpha * ta
	nx1, ny1 := nx+nw, ny+nh
	switch sImg := src.(type) {
	case *image.RGBA:
		for py := minY; py < maxY; py++ {
			cy := float64(py) + 0.5
			for px := minX; px < maxX; px++ {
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
				blendOver2D(dst, px, py, sr, sg, sbVal, sa)
			}
		}
	case *image.NRGBA:
		for py := minY; py < maxY; py++ {
			cy := float64(py) + 0.5
			for px := minX; px < maxX; px++ {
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
				blendOver2D(dst, px, py, sr, sg, sbVal, sa)
			}
		}
	default:
		for py := minY; py < maxY; py++ {
			cy := float64(py) + 0.5
			for px := minX; px < maxX; px++ {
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
				blendOver2D(dst, px, py, sr, sg, sbVal, sa)
			}
		}
	}
}

func blendOver2D(dst *image.RGBA, x, y int, sr, sg, sb, sa float64) {
	off := dst.PixOffset(x, y)
	if sa >= 1 {
		dst.Pix[off] = toByte2D(sr)
		dst.Pix[off+1] = toByte2D(sg)
		dst.Pix[off+2] = toByte2D(sb)
		dst.Pix[off+3] = 255
		return
	}
	invA := 1 - sa
	dr := float64(dst.Pix[off]) / 255
	dg := float64(dst.Pix[off+1]) / 255
	db := float64(dst.Pix[off+2]) / 255
	da := float64(dst.Pix[off+3]) / 255

	dst.Pix[off] = toByte2D(sr + dr*invA)
	dst.Pix[off+1] = toByte2D(sg + dg*invA)
	dst.Pix[off+2] = toByte2D(sb + db*invA)
	dst.Pix[off+3] = toByte2D(sa + da*invA)
}

func clamp01Float(v float64) float64 {
	if v < 0 {
		return 0
	}
	if v > 1 {
		return 1
	}
	return v
}

func toByte2D(v float64) uint8 {
	return uint8(math.Round(clamp01Float(v) * 255))
}

func drawLineBresenham(dst *image.RGBA, clip image.Rectangle, x0, y0, x1, y1 int, sr, sg, sb, sa float64) {
	dx := x1 - x0
	if dx < 0 {
		dx = -dx
	}
	dy := y1 - y0
	if dy < 0 {
		dy = -dy
	}
	sx := -1
	if x0 < x1 {
		sx = 1
	}
	sy := -1
	if y0 < y1 {
		sy = 1
	}
	err := dx - dy
	for {
		if x0 >= clip.Min.X && x0 < clip.Max.X && y0 >= clip.Min.Y && y0 < clip.Max.Y {
			blendOver2D(dst, x0, y0, sr, sg, sb, sa)
		}
		if x0 == x1 && y0 == y1 {
			break
		}
		e2 := 2 * err
		if e2 > -dy {
			err -= dy
			x0 += sx
		}
		if e2 < dx {
			err += dx
			y0 += sy
		}
	}
}

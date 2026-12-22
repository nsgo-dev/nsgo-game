package scene

import (
	"math"

	"github.com/nsgo-dev/nsgo-game/pkg/math2d"
	"github.com/nsgo-dev/nsgo-game/pkg/tilemap"
	"github.com/nsgo-dev/nsgo/core"
)

type probedDrawable struct {
	drawable *Drawable
	drawing  *core.Drawing
}

func (l *Layer) lookupProbedDrawable(dr *Drawable) *core.Drawing {
	for i := range l.probedDrawables {
		if l.probedDrawables[i].drawable == dr {
			return l.probedDrawables[i].drawing
		}
	}
	return nil
}

// cameraAffine converts pcam.Apply(d) into an exact math2d.Affine transform,
// preserving camera zoom, rotation, shake offset, roll, and any non-zero
// Width/Height half-extent translation without duplicating camera math.
func cameraAffine(pcam *tilemap.Camera) math2d.Affine {
	var tmp core.Drawing
	pcam.Apply(&tmp)
	m := math2d.Identity()
	for i := range tmp.Ops {
		op := &tmp.Ops[i]
		switch op.Kind {
		case core.DrawTranslate:
			m = m.Mul(math2d.Translate(op.X, op.Y))
		case core.DrawScale:
			m = m.Mul(math2d.Scale(op.X, op.Y))
		case core.DrawRotate:
			m = m.Mul(math2d.Rotate(op.A))
		case core.DrawTransform:
			m = m.Mul(math2d.Affine{A: op.X1, B: op.Y1, C: op.X2, D: op.Y2, Tx: op.X, Ty: op.Y})
		}
	}
	return m
}

// filterCaptureBounds determines the unpadded bounding rectangle in target
// drawing coordinates for capturing l into its FilterStack offscreen surface.
func (l *Layer) filterCaptureBounds(cam *tilemap.Camera) (math2d.Rect, bool) {
	b, _, ok := l.filterCaptureBoundsWithProbe(cam)
	return b, ok
}

// filterCaptureBoundsWithProbe computes capture bounds and optionally retains
// replayable probed drawings for custom Drawables so Layer.drawWithStatsAndTint
// does not invoke Drawable.Draw twice per frame.
//
// For camera-driven layers (SpaceWorld, or SpaceScreen with FollowViewport enabled)
// with a sized camera, the viewport [0, cam.Width] x [0, cam.Height] is used so
// camera pan, zoom, rotation, parallax, repeat, and custom drawables are captured
// consistently. For camera-driven layers with an unsized camera, bounds are
// transformed by the exact parallax camera + layer rotation/scale transform. For
// fixed SpaceScreen layers or layers without a camera, bounds use the layer's TRS transform.
func (l *Layer) filterCaptureBoundsWithProbe(cam *tilemap.Camera) (math2d.Rect, []probedDrawable, bool) {
	if l == nil {
		return math2d.Rect{}, nil, false
	}
	sizedCam := cam != nil && isFinite32(cam.Width) && isFinite32(cam.Height) && cam.Width > 0 && cam.Height > 0
	if l.usesCamera(cam) && sizedCam {
		return math2d.Rect{X: 0, Y: 0, W: cam.Width, H: cam.Height}, nil, true
	}

	scale := l.EffectiveScale()
	if !isFinite32(scale) || scale == 0 || !isFinite32(l.Rotation) {
		return math2d.Rect{}, nil, false
	}
	var xform math2d.Affine
	if l.usesCamera(cam) {
		// Mirror Layer.drawWithParallax: pcam.Apply (which already folds
		// l.OffsetX/OffsetY via parallaxCamera), then Rotate and Scale.
		pcam := l.parallaxCamera(cam)
		xform = cameraAffine(&pcam)
		if l.Rotation != 0 {
			xform = xform.Mul(math2d.Rotate(l.Rotation))
		}
		if scale != 1 {
			xform = xform.Mul(math2d.Scale(scale, scale))
		}
	} else {
		xform = math2d.TRS(math2d.Vec2{X: l.OffsetX, Y: l.OffsetY}, l.Rotation, math2d.Vec2{X: scale, Y: scale})
	}

	var union math2d.Rect
	has := false
	addRect := func(r math2d.Rect) {
		if r.Empty() {
			return
		}
		if !isFinite32(r.X) || !isFinite32(r.Y) || !isFinite32(r.W) || !isFinite32(r.H) {
			return
		}
		if !has {
			union = r
			has = true
		} else {
			union = union.Union(r)
		}
	}

	hasDrawable := false
	for _, it := range l.Items {
		if it.Batch != nil {
			r := it.Batch.ContentBounds()
			if !r.Empty() {
				if it.Batch.Filters != nil && it.Batch.Filters.Active() {
					fp := it.Batch.Filters.Padding()
					r.X -= fp.Left
					r.Y -= fp.Top
					r.W += fp.Left + fp.Right
					r.H += fp.Top + fp.Bottom
				}
				addRect(xform.TransformRect(r))
			}
		}
		if it.Tilemap != nil {
			w := float32(it.Tilemap.Width) * it.Tilemap.TileWidth
			h := float32(it.Tilemap.Height) * it.Tilemap.TileHeight
			if w > 0 && h > 0 {
				addRect(xform.TransformRect(math2d.Rect{W: w, H: h}))
			}
		}
		if it.CanvasGroup != nil && it.CanvasGroup.Visible {
			if r, ok := it.CanvasGroup.contentBounds(); ok {
				addRect(xform.TransformRect(r))
			}
		}
		if it.CachedGroup != nil && it.CachedGroup.Visible {
			if r, ok := it.CachedGroup.contentBounds(); ok {
				addRect(xform.TransformRect(r))
			}
		}
		if it.Drawable != nil && it.Drawable.Visible && it.Drawable.Draw != nil {
			hasDrawable = true
		}
	}

	var probed []probedDrawable
	if hasDrawable {
		if sizedCam {
			addRect(math2d.Rect{W: cam.Width, H: cam.Height})
		} else {
			for _, it := range l.Items {
				if it.Drawable == nil || !it.Drawable.Visible || it.Drawable.Draw == nil {
					continue
				}
				// Skip probing the same Drawable twice if listed multiple times.
				if findProbed(probed, it.Drawable) != nil {
					continue
				}
				p := core.NewDrawing(nil)
				it.Drawable.Draw(p)
				if dr, ok := drawingOpBounds(p); ok {
					addRect(xform.TransformRect(dr))
				}
				if canReplayDrawing(p) {
					probed = append(probed, probedDrawable{drawable: it.Drawable, drawing: p})
				}
			}
		}
	}

	if !has || union.Empty() {
		return math2d.Rect{}, nil, false
	}
	return union, probed, true
}

func findProbed(probed []probedDrawable, dr *Drawable) *core.Drawing {
	for i := range probed {
		if probed[i].drawable == dr {
			return probed[i].drawing
		}
	}
	return nil
}

// canReplayDrawing reports whether src can be replayed losslessly into another
// core.Drawing without losing unexported state (such as text fontFamilies or
// SetShader ops) or animated slot/node metadata.
func canReplayDrawing(src *core.Drawing) bool {
	if src == nil || len(src.Slots) > 0 || len(src.ViewPaints) > 0 || len(src.Nodes) > 0 {
		return false
	}
	for i := range src.Ops {
		op := &src.Ops[i]
		if op.Kind == core.DrawFillText || op.Kind == core.DrawStrokeText {
			return false
		}
		if op.Kind != core.DrawShader && op.Shader != (core.ShaderPaint{}) {
			return false
		}
	}
	return true
}

// replayDrawing appends all recorded ops and referenced image/sprite/vertex
// buffers from src into dst, remapping slice indices so Drawable.Draw is only
// invoked once per frame.
func replayDrawing(dst, src *core.Drawing) {
	if dst == nil || src == nil || len(src.Ops) == 0 {
		return
	}
	imgBase := int32(len(dst.Images))
	if len(src.Images) > 0 {
		dst.Images = append(dst.Images, src.Images...)
	}
	spriteBase := int32(len(dst.Sprites))
	if len(src.Sprites) > 0 {
		dst.Sprites = append(dst.Sprites, src.Sprites...)
	}
	vertBase := int32(len(dst.Vertices))
	if len(src.Vertices) > 0 {
		dst.Vertices = append(dst.Vertices, src.Vertices...)
	}
	for i := range src.Ops {
		op := src.Ops[i]
		if op.Kind == core.DrawShader {
			dst.DrawShader(op.Shader, op.X, op.Y, op.W, op.H)
			continue
		}
		if op.ImageIndex > 0 {
			op.ImageIndex += imgBase
		}
		if op.SpriteLen > 0 {
			op.SpriteStart += spriteBase
		}
		if op.VertexLen > 0 {
			op.VertexStart += vertBase
		}
		dst.Ops = append(dst.Ops, op)
	}
}

type boundsDrawState struct {
	xform     math2d.Affine
	lineWidth float32
}

// drawingOpBounds estimates the axis-aligned bounds of recorded drawing ops
// (rects, round rects, images, atlas sprites, meshes, shaders, arcs, ellipses,
// and filled/stroked paths) in d when no Camera dimensions are set.
func drawingOpBounds(d *core.Drawing) (math2d.Rect, bool) {
	if d == nil || len(d.Ops) == 0 {
		return math2d.Rect{}, false
	}
	cur := boundsDrawState{xform: math2d.Identity(), lineWidth: 1}
	var stack []boundsDrawState
	var union math2d.Rect
	has := false
	addTransformed := func(tr math2d.Rect) {
		if tr.W <= 0 || tr.H <= 0 || !isFinite32(tr.X) || !isFinite32(tr.Y) || !isFinite32(tr.W) || !isFinite32(tr.H) {
			return
		}
		if !has {
			union = tr
			has = true
		} else {
			union = union.Union(tr)
		}
	}
	add := func(r math2d.Rect) {
		if r.W <= 0 || r.H <= 0 || !isFinite32(r.X) || !isFinite32(r.Y) || !isFinite32(r.W) || !isFinite32(r.H) {
			return
		}
		addTransformed(cur.xform.TransformRect(r))
	}

	var pathMinX, pathMinY, pathMaxX, pathMaxY float32
	hasPath := false
	addPathPoint := func(px, py float32) {
		if !isFinite32(px) || !isFinite32(py) {
			return
		}
		tp := cur.xform.TransformPoint(math2d.Vec2{X: px, Y: py})
		if !isFinite32(tp.X) || !isFinite32(tp.Y) {
			return
		}
		if !hasPath {
			pathMinX, pathMaxX = tp.X, tp.X
			pathMinY, pathMaxY = tp.Y, tp.Y
			hasPath = true
		} else {
			if tp.X < pathMinX {
				pathMinX = tp.X
			}
			if tp.X > pathMaxX {
				pathMaxX = tp.X
			}
			if tp.Y < pathMinY {
				pathMinY = tp.Y
			}
			if tp.Y > pathMaxY {
				pathMaxY = tp.Y
			}
		}
	}
	strokePad := func() float32 {
		lw := cur.lineWidth
		if !isFinite32(lw) || lw <= 0 {
			lw = 1
		}
		sx := float32(math.Hypot(float64(cur.xform.A), float64(cur.xform.B)))
		sy := float32(math.Hypot(float64(cur.xform.C), float64(cur.xform.D)))
		sc := max(sx, sy)
		if !isFinite32(sc) || sc <= 0 {
			sc = 1
		}
		return max(lw*0.5*sc, 0.5)
	}

	for i := range d.Ops {
		op := &d.Ops[i]
		switch op.Kind {
		case core.DrawSave:
			stack = append(stack, cur)
		case core.DrawRestore:
			if n := len(stack); n > 0 {
				cur = stack[n-1]
				stack = stack[:n-1]
			}
		case core.DrawTranslate:
			cur.xform = cur.xform.Mul(math2d.Translate(op.X, op.Y))
		case core.DrawScale:
			cur.xform = cur.xform.Mul(math2d.Scale(op.X, op.Y))
		case core.DrawRotate:
			cur.xform = cur.xform.Mul(math2d.Rotate(op.A))
		case core.DrawTransform:
			cur.xform = cur.xform.Mul(math2d.Affine{A: op.X1, B: op.Y1, C: op.X2, D: op.Y2, Tx: op.X, Ty: op.Y})
		case core.DrawSetTransform:
			cur.xform = math2d.Affine{A: op.X1, B: op.Y1, C: op.X2, D: op.Y2, Tx: op.X, Ty: op.Y}
		case core.DrawLineWidth:
			if isFinite32(op.W) && op.W > 0 {
				cur.lineWidth = op.W
			}
		case core.DrawBeginPath:
			hasPath = false
		case core.DrawMoveTo, core.DrawLineTo:
			addPathPoint(op.X, op.Y)
		case core.DrawQuadTo:
			addPathPoint(op.X1, op.Y1)
			addPathPoint(op.X, op.Y)
		case core.DrawCubicTo:
			addPathPoint(op.X1, op.Y1)
			addPathPoint(op.X2, op.Y2)
			addPathPoint(op.X, op.Y)
		case core.DrawFill:
			if hasPath {
				w := pathMaxX - pathMinX
				h := pathMaxY - pathMinY
				if w > 0 && h > 0 {
					addTransformed(math2d.Rect{X: pathMinX, Y: pathMinY, W: w, H: h})
				}
			}
		case core.DrawStroke:
			if hasPath {
				pad := strokePad()
				addTransformed(math2d.Rect{
					X: pathMinX - pad,
					Y: pathMinY - pad,
					W: (pathMaxX - pathMinX) + 2*pad,
					H: (pathMaxY - pathMinY) + 2*pad,
				})
			}
		case core.DrawRect, core.DrawRoundRect, core.DrawShader:
			add(math2d.Rect{X: op.X, Y: op.Y, W: op.W, H: op.H})
		case core.DrawImage:
			w, h := op.W, op.H
			if w == 0 && h == 0 {
				if img := d.Image(op); img != nil {
					w, h = float32(img.Size.Width), float32(img.Size.Height)
					if (w <= 0 || h <= 0) && img.Pixels != nil {
						w, h = float32(img.Pixels.Rect.Dx()), float32(img.Pixels.Rect.Dy())
					}
				}
			}
			add(math2d.Rect{X: op.X, Y: op.Y, W: w, H: h})
		case core.DrawVertices:
			if op.W > 0 && op.H > 0 {
				add(math2d.Rect{X: op.X, Y: op.Y, W: op.W, H: op.H})
			} else if verts := d.MeshVertices(op); len(verts) > 0 {
				var minX, minY, maxX, maxY float32
				vHas := false
				for _, v := range verts {
					vx, vy := float32(v.Position.X), float32(v.Position.Y)
					if !isFinite32(vx) || !isFinite32(vy) {
						continue
					}
					if !vHas {
						minX, maxX = vx, vx
						minY, maxY = vy, vy
						vHas = true
					} else {
						minX = min(minX, vx)
						minY = min(minY, vy)
						maxX = max(maxX, vx)
						maxY = max(maxY, vy)
					}
				}
				if vHas {
					add(math2d.Rect{X: minX, Y: minY, W: maxX - minX, H: maxY - minY})
				}
			}
		case core.DrawArc:
			r := float32(math.Abs(float64(op.R)))
			if r > 0 {
				add(math2d.Rect{X: op.X - r, Y: op.Y - r, W: 2 * r, H: 2 * r})
			}
		case core.DrawEllipse:
			rx := float32(math.Abs(float64(op.R)))
			ry := float32(math.Abs(float64(op.RY)))
			if rx > 0 && ry > 0 {
				add(math2d.Rect{X: op.X - rx, Y: op.Y - ry, W: 2 * rx, H: 2 * ry})
			}
		case core.DrawAtlas:
			for _, sp := range d.AtlasSprites(op) {
				t := sp.Transform
				m := math2d.Affine{A: t.A, B: t.B, C: t.C, D: t.D, Tx: t.TX, Ty: t.TY}
				add(m.TransformRect(math2d.Rect{W: float32(sp.Rect.Size.Width), H: float32(sp.Rect.Size.Height)}))
			}
		}
	}
	return union, has
}

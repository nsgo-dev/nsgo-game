package scene

import (
	"math"

	"github.com/nsgo-dev/nsgo-game/pkg/math2d"
	"github.com/nsgo-dev/nsgo-game/pkg/tilemap"
	"github.com/nsgo-dev/nsgo/core"
)

// filterCaptureBounds determines the unpadded bounding rectangle in target
// drawing coordinates for capturing l into its FilterStack offscreen surface.
//
// For SpaceWorld layers with a sized camera, the viewport [0, cam.Width] x [0, cam.Height]
// is used so camera pan, zoom, rotation, parallax, repeat, and custom drawables are
// captured consistently. For SpaceScreen layers or layers without a sized camera,
// bounds are computed from the layer's batches, tilemaps, and visible drawables.
func (l *Layer) filterCaptureBounds(cam *tilemap.Camera) (math2d.Rect, bool) {
	if l == nil {
		return math2d.Rect{}, false
	}
	if l.Space == SpaceWorld && cam != nil && isFinite32(cam.Width) && isFinite32(cam.Height) && cam.Width > 0 && cam.Height > 0 {
		return math2d.Rect{X: 0, Y: 0, W: cam.Width, H: cam.Height}, true
	}

	scale := l.EffectiveScale()
	if !isFinite32(scale) || scale == 0 || !isFinite32(l.Rotation) {
		return math2d.Rect{}, false
	}
	xform := math2d.TRS(math2d.Vec2{X: l.OffsetX, Y: l.OffsetY}, l.Rotation, math2d.Vec2{X: scale, Y: scale})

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
		if it.Drawable != nil && it.Drawable.Visible && it.Drawable.Draw != nil {
			hasDrawable = true
		}
	}

	if hasDrawable {
		if cam != nil && isFinite32(cam.Width) && isFinite32(cam.Height) && cam.Width > 0 && cam.Height > 0 {
			addRect(math2d.Rect{W: cam.Width, H: cam.Height})
		} else {
			probe := core.NewDrawing(nil)
			for _, it := range l.Items {
				if it.Drawable != nil && it.Drawable.Visible && it.Drawable.Draw != nil {
					probe.Save()
					it.Drawable.Draw(probe)
					probe.Restore()
				}
			}
			if dr, ok := drawingOpBounds(probe); ok {
				addRect(xform.TransformRect(dr))
			}
		}
	}

	if !has || union.Empty() {
		return math2d.Rect{}, false
	}
	return union, true
}

// drawingOpBounds estimates the axis-aligned bounds of simple drawing ops
// (rects, images, atlas sprites, shaders, arcs) in d for SpaceScreen custom
// Drawables when no Camera dimensions are set.
func drawingOpBounds(d *core.Drawing) (math2d.Rect, bool) {
	if d == nil || len(d.Ops) == 0 {
		return math2d.Rect{}, false
	}
	cur := math2d.Identity()
	var stack []math2d.Affine
	var union math2d.Rect
	has := false
	add := func(r math2d.Rect) {
		if r.W <= 0 || r.H <= 0 || !isFinite32(r.X) || !isFinite32(r.Y) || !isFinite32(r.W) || !isFinite32(r.H) {
			return
		}
		tr := cur.TransformRect(r)
		if !has {
			union = tr
			has = true
		} else {
			union = union.Union(tr)
		}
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
			cur = cur.Mul(math2d.Translate(op.X, op.Y))
		case core.DrawScale:
			cur = cur.Mul(math2d.Scale(op.X, op.Y))
		case core.DrawRotate:
			cur = cur.Mul(math2d.Rotate(op.A))
		case core.DrawTransform:
			cur = cur.Mul(math2d.Affine{A: op.X1, B: op.Y1, C: op.X2, D: op.Y2, Tx: op.X, Ty: op.Y})
		case core.DrawRect, core.DrawImage, core.DrawShader:
			add(math2d.Rect{X: op.X, Y: op.Y, W: op.W, H: op.H})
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

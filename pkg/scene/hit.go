package scene

import (
	"cmp"
	"math"
	"slices"

	"github.com/nsgo-dev/nsgo-game/pkg/math2d"
	"github.com/nsgo-dev/nsgo-game/pkg/sprite"
	"github.com/nsgo-dev/nsgo/core"
)

// HitFunc reports whether p (in the layer's coordinate space: world space for SpaceWorld, view space for SpaceScreen) hits a target.
type HitFunc func(p core.Point) bool

// HitOptions configures custom hit testing and press/touch/pointer callbacks for a sprite in a Scene.
type HitOptions struct {
	// Hit overrides the sprite's default transformed untrimmed bounds when non-nil.
	Hit HitFunc
	// OnPress runs when Scene.DispatchPress hits this sprite as the topmost target that is not EventPassive or EventNone.
	OnPress func(hit HitResult, ev core.PressEvent)
	// OnTouch runs when Scene.DispatchTouch hits this sprite as the topmost target that is not EventPassive or EventNone.
	OnTouch func(hit HitResult, ev core.TouchEvent)
	// Ignore excludes the sprite from hit testing when true.
	Ignore bool
	// EventMode controls how this sprite participates in pointer hit-testing and PointerDispatcher routing.
	// Zero (EventAuto) is interactive when any input callback or non-auto Cursor is set.
	EventMode EventMode
	// Cursor is the hover or drag cursor hint reported by PointerDispatcher.Cursor when this sprite is active.
	// Zero (core.CursorAuto) inherits from its Layer or falls back to core.CursorDefault.
	Cursor core.Cursor
	// OnPointer runs for every PointerEvent dispatched to this sprite by PointerDispatcher.
	OnPointer func(ev *PointerEvent)
	// OnPointerDown runs when PointerDispatcher delivers a PointerDown event to this sprite.
	OnPointerDown func(ev *PointerEvent)
	// OnPointerUp runs when PointerDispatcher delivers a PointerUp event to this sprite.
	OnPointerUp func(ev *PointerEvent)
	// OnPointerMove runs when PointerDispatcher delivers a PointerMove event to this sprite.
	OnPointerMove func(ev *PointerEvent)
	// OnPointerEnter runs when a pointer enters this sprite.
	OnPointerEnter func(ev *PointerEvent)
	// OnPointerLeave runs when a pointer leaves this sprite.
	OnPointerLeave func(ev *PointerEvent)
	// OnPointerCancel runs when a pointer sequence on this sprite is cancelled.
	OnPointerCancel func(ev *PointerEvent)
	// OnWheel runs when PointerDispatcher delivers a PointerWheel event to this sprite.
	OnWheel func(ev *PointerEvent)
}

// HitResult describes one target hit by a view-space point.
type HitResult struct {
	// Layer is the layer containing the hit target.
	Layer *Layer
	// Space is the layer's coordinate space (SpaceWorld or SpaceScreen).
	Space Space
	// Point is the tested point in the layer's coordinate space: world coordinates for SpaceWorld, view coordinates for SpaceScreen.
	Point core.Point
	// ViewPoint is the original tested point in view coordinates.
	ViewPoint core.Point
	// Sprite is non-nil when the hit target is a sprite inside a Batch.
	Sprite *sprite.Sprite
	// Batch is the sprite's batch when Sprite is non-nil.
	Batch *sprite.Batch
	// Drawable is non-nil when the hit target is a custom Drawable.
	Drawable *Drawable
}

// SetSpriteHit binds custom hit-testing options and input callbacks to sp in s.
func (s *Scene) SetSpriteHit(sp *sprite.Sprite, opts HitOptions) {
	if s == nil || sp == nil {
		return
	}
	if s.spriteHits == nil {
		s.spriteHits = make(map[*sprite.Sprite]HitOptions)
	}
	s.spriteHits[sp] = opts
}

// ClearSpriteHit removes any custom hit-testing options previously bound to sp.
func (s *Scene) ClearSpriteHit(sp *sprite.Sprite) {
	if s == nil || sp == nil || s.spriteHits == nil {
		return
	}
	delete(s.spriteHits, sp)
}

// CircleHit returns a HitFunc that hits points within radius of center (inclusive).
func CircleHit(center core.Point, radius float32) HitFunc {
	if radius <= 0 {
		return func(core.Point) bool { return false }
	}
	r2 := float64(radius) * float64(radius)
	cx, cy := float64(center.X), float64(center.Y)
	return func(p core.Point) bool {
		dx := float64(p.X) - cx
		dy := float64(p.Y) - cy
		return dx*dx+dy*dy <= r2
	}
}

// RectHit returns a HitFunc that hits points inside bounds (inclusive of edges).
func RectHit(bounds core.Bounds) HitFunc {
	if bounds.Size.Width <= 0 || bounds.Size.Height <= 0 {
		return func(core.Point) bool { return false }
	}
	minX := float64(bounds.Origin.X)
	minY := float64(bounds.Origin.Y)
	maxX := minX + float64(bounds.Size.Width)
	maxY := minY + float64(bounds.Size.Height)
	return func(p core.Point) bool {
		x, y := float64(p.X), float64(p.Y)
		return x >= minX && x <= maxX && y >= minY && y <= maxY
	}
}

// PolygonHit returns a HitFunc that tests whether a point lies inside or on the boundary of the polygon formed by vertices.
func PolygonHit(vertices ...core.Point) HitFunc {
	pts := slices.Clone(vertices)
	if len(pts) < 3 {
		return func(core.Point) bool { return false }
	}
	return func(p core.Point) bool {
		px, py := float64(p.X), float64(p.Y)
		inside := false
		n := len(pts)
		j := n - 1
		for i := 0; i < n; i++ {
			xi, yi := float64(pts[i].X), float64(pts[i].Y)
			xj, yj := float64(pts[j].X), float64(pts[j].Y)
			if pointOnSegment(px, py, xi, yi, xj, yj) {
				return true
			}
			if (yi > py) != (yj > py) {
				xIntersect := (xj-xi)*(py-yi)/(yj-yi) + xi
				if px < xIntersect {
					inside = !inside
				}
			}
			j = i
		}
		return inside
	}
}

func pointOnSegment(px, py, ax, ay, bx, by float64) bool {
	const eps = 1e-5
	dx, dy := bx-ax, by-ay
	cross := (px-ax)*dy - (py-ay)*dx
	if math.Abs(cross) > eps*math.Hypot(dx, dy)+eps {
		return false
	}
	minX, maxX := min(ax, bx)-eps, max(ax, bx)+eps
	minY, maxY := min(ay, by)-eps, max(ay, by)+eps
	return px >= minX && px <= maxX && py >= minY && py <= maxY
}

// SpriteToLocal maps a layer-space point p into s's untrimmed frame coordinates (0..Width, 0..Height), inverting position, origin, scale, skew, rotation, and the sprite's and the frame's flips. It returns false when s has zero scale, a singular transform, an empty frame, or non-finite inputs.
func SpriteToLocal(s *sprite.Sprite, p core.Point) (core.Point, bool) {
	if s == nil {
		return core.Point{}, false
	}
	if !isFinite32(float32(p.X)) || !isFinite32(float32(p.Y)) {
		return core.Point{}, false
	}
	f := s.Frame
	if !isFinite32(f.W) || !isFinite32(f.H) || !isFinite32(f.Width) || !isFinite32(f.Height) ||
		!isFinite32(s.X) || !isFinite32(s.Y) || !isFinite32(s.OriginX) || !isFinite32(s.OriginY) ||
		!isFinite32(s.ScaleX) || !isFinite32(s.ScaleY) || !isFinite32(s.Rotation) ||
		!isFinite32(s.SkewX) || !isFinite32(s.SkewY) {
		return core.Point{}, false
	}
	if f.W <= 0 || f.H <= 0 || s.ScaleX == 0 || s.ScaleY == 0 {
		return core.Point{}, false
	}
	fw, fh := float64(f.Width), float64(f.Height)
	if fw <= 0 {
		fw = float64(f.W)
	}
	if fh <= 0 {
		fh = float64(f.H)
	}

	// A frame's own flip mirrors the origin with the picture, and the sprite's flip mirrors on top of it, as sprite.Sprite.Transform does.
	ox, oy := float64(s.OriginX), float64(s.OriginY)
	if f.FlipX {
		ox = fw - ox
	}
	if f.FlipY {
		oy = fh - oy
	}
	var fx, tx float64 = 1, 0
	if s.FlipX != f.FlipX {
		fx, tx = -1, fw
	}
	var fy, ty float64 = 1, 0
	if s.FlipY != f.FlipY {
		fy, ty = -1, fh
	}
	rot := float64(s.Rotation)
	sx, sy := float64(s.ScaleX), float64(s.ScaleY)
	var ma, mb, mc, md float64
	if s.SkewX == 0 && s.SkewY == 0 {
		sin, cos := 0.0, 1.0
		if rot != 0 {
			sin, cos = math.Sincos(rot)
		}
		ma, mb = cos*sx, sin*sx
		mc, md = -sin*sy, cos*sy
	} else {
		ax := rot + float64(s.SkewY)
		ay := rot - float64(s.SkewX)
		sinX, cosX := 0.0, 1.0
		if ax != 0 {
			sinX, cosX = math.Sincos(ax)
		}
		sinY, cosY := 0.0, 1.0
		if ay != 0 {
			sinY, cosY = math.Sincos(ay)
		}
		ma, mb = cosX*sx, sinX*sx
		mc, md = -sinY*sy, cosY*sy
	}
	a, b := ma*fx, mb*fx
	c, dd := mc*fy, md*fy
	lx0, ly0 := tx-ox, ty-oy
	e := float64(s.X) + ma*lx0 + mc*ly0
	ff := float64(s.Y) + mb*lx0 + md*ly0

	det := a*dd - b*c
	norm := math.Hypot(a, b) * math.Hypot(c, dd)
	if det == 0 || math.IsNaN(det) || math.IsInf(det, 0) || math.Abs(det) <= 1e-6*norm {
		return core.Point{}, false
	}
	dx := float64(p.X) - e
	dy := float64(p.Y) - ff
	u := (dd*dx - c*dy) / det
	v := (-b*dx + a*dy) / det
	if math.IsNaN(u) || math.IsInf(u, 0) || math.IsNaN(v) || math.IsInf(v, 0) {
		return core.Point{}, false
	}
	return core.Point{X: core.Points(u), Y: core.Points(v)}, true
}

// SpriteContains reports whether layer-space point p lies inside s's transformed untrimmed frame bounds (position, origin, scale, skew, rotation, and flip). Invisible sprites (Alpha <= 0) never hit.
func SpriteContains(s *sprite.Sprite, p core.Point) bool {
	if s == nil || s.Alpha <= 0 {
		return false
	}
	local, ok := SpriteToLocal(s, p)
	if !ok {
		return false
	}
	fw, fh := float64(s.Frame.Width), float64(s.Frame.Height)
	if fw <= 0 {
		fw = float64(s.Frame.W)
	}
	if fh <= 0 {
		fh = float64(s.Frame.H)
	}
	u, v := float64(local.X), float64(local.Y)
	return u >= 0 && u <= fw && v >= 0 && v <= fh
}

// SpriteLocalHit returns a HitFunc that transforms each tested point into s's untrimmed local frame space before evaluating local.
func SpriteLocalHit(s *sprite.Sprite, local HitFunc) HitFunc {
	if s == nil || local == nil {
		return func(core.Point) bool { return false }
	}
	return func(p core.Point) bool {
		if s.Alpha <= 0 {
			return false
		}
		lp, ok := SpriteToLocal(s, p)
		if !ok {
			return false
		}
		return local(lp)
	}
}

// HitTest returns the topmost visible target hit by view-space point p, or (nil, false) if nothing was hit.
//
// Layers are tested in reverse draw order (highest Order first), and items and sprites within each layer are tested in reverse Z/slice order. SpaceWorld layers convert p via Camera.ViewToWorld; SpaceScreen layers test p directly in view coordinates.
func (s *Scene) HitTest(p core.Point) (*HitResult, bool) {
	var hit HitResult
	found := false
	s.walkHits(p, func(r HitResult) bool {
		hit = r
		found = true
		return false
	})
	if !found {
		return nil, false
	}
	return &hit, true
}

// HitTestAll returns every visible target hit by view-space point p, ordered from topmost to bottommost.
func (s *Scene) HitTestAll(p core.Point) []HitResult {
	var hits []HitResult
	s.walkHits(p, func(r HitResult) bool {
		hits = append(hits, r)
		return true
	})
	return hits
}

func (s *Scene) walkHits(p core.Point, yield func(HitResult) bool) {
	if s == nil || len(s.Layers) == 0 || !isFinitePoint(p) {
		return
	}
	layers := slices.Clone(s.Layers)
	slices.SortStableFunc(layers, func(a, b *Layer) int {
		var ao, bo int
		if a != nil {
			ao = a.Order
		}
		if b != nil {
			bo = b.Order
		}
		return cmp.Compare(ao, bo)
	})

	for li := len(layers) - 1; li >= 0; li-- {
		l := layers[li]
		if l == nil || !l.Visible || l.EventMode == EventNone || len(l.Items) == 0 || !layerVisibleForMask(l.VisibilityLayers, s.CullMask) {
			continue
		}
		scale := l.EffectiveScale()
		if !isFinite32(scale) || scale == 0 || !isFinite32(l.Rotation) {
			continue
		}
		entries := l.buildDrawEntries(nil, nil, false)
		if len(entries) == 0 {
			continue
		}

		if l.usesCamera(s.Camera) {
			pcam := l.parallaxCamera(s.Camera)
			pt := pcam.ViewToWorld(p)
			pt = invertLayerRotScale(pt, l.Rotation, scale)
			if l.Mask != nil && !l.Mask.Contains(math2d.Vec2{X: float32(pt.X), Y: float32(pt.Y)}) {
				continue
			}
			cc := l.contentCamera(pcam, scale)
			minCol, maxCol, minRow, maxRow, rx, ry := l.RepeatRanges(cc.VisibleBounds())
			if !rx && !ry {
				if !s.walkLayerEntries(l, entries, p, pt, yield) {
					return
				}
				continue
			}
			// A point beyond the copies drawn over the view also tests the copies whose content may hold it, plus the cells next to the one under it.
			cb := l.repeatContentBounds()
			if rx {
				c := int(math.Floor(float64(pt.X) / float64(l.RepeatWidth)))
				lo, hi := repeatAxisRange(float64(pt.X), float64(pt.X), cb.minX, cb.maxX, float64(l.RepeatWidth))
				if lo = min(lo, c-1); lo < minCol {
					minCol = lo
				}
				if hi = max(hi, c+1); hi > maxCol {
					maxCol = hi
				}
			}
			if ry {
				r := int(math.Floor(float64(pt.Y) / float64(l.RepeatHeight)))
				lo, hi := repeatAxisRange(float64(pt.Y), float64(pt.Y), cb.minY, cb.maxY, float64(l.RepeatHeight))
				if lo = min(lo, r-1); lo < minRow {
					minRow = lo
				}
				if hi = max(hi, r+1); hi > maxRow {
					maxRow = hi
				}
			}
			for row := maxRow; row >= minRow; row-- {
				var ty float32
				if ry {
					ty = float32(row) * l.RepeatHeight
				}
				for col := maxCol; col >= minCol; col-- {
					var tx float32
					if rx {
						tx = float32(col) * l.RepeatWidth
					}
					localPt := core.Point{
						X: pt.X - core.Points(tx),
						Y: pt.Y - core.Points(ty),
					}
					if !s.walkLayerEntries(l, entries, p, localPt, yield) {
						return
					}
				}
			}
			continue
		}

		pt := core.Point{
			X: p.X - core.Points(l.OffsetX),
			Y: p.Y - core.Points(l.OffsetY),
		}
		pt = invertLayerRotScale(pt, l.Rotation, scale)
		if l.Mask != nil && !l.Mask.Contains(math2d.Vec2{X: float32(pt.X), Y: float32(pt.Y)}) {
			continue
		}
		if !s.walkLayerEntries(l, entries, p, pt, yield) {
			return
		}
	}
}

func invertLayerRotScale(pt core.Point, rot, scale float32) core.Point {
	if rot == 0 && scale == 1 {
		return pt
	}
	rx, ry := float64(pt.X), float64(pt.Y)
	if rot != 0 {
		sn, cs := math.Sincos(float64(-rot))
		rx, ry = rx*cs-ry*sn, rx*sn+ry*cs
	}
	return core.Point{
		X: core.Points(rx / float64(scale)),
		Y: core.Points(ry / float64(scale)),
	}
}

func (s *Scene) walkLayerEntries(l *Layer, entries []drawEntry, viewP, localP core.Point, yield func(HitResult) bool) bool {
	for ei := len(entries) - 1; ei >= 0; ei-- {
		e := entries[ei]
		switch e.kind {
		case entryDrawable:
			if e.drawable != nil && e.drawable.Visible && e.drawable.EventMode == EventAuto && e.drawable.Hit != nil {
				if e.drawable.Hit(localP) {
					r := HitResult{
						Layer:     l,
						Space:     l.Space,
						Point:     localP,
						ViewPoint: viewP,
						Drawable:  e.drawable,
					}
					if !yield(r) {
						return false
					}
				}
			}
		case entrySprite:
			if !s.testSpriteHit(l, e.batch, e.sprite, viewP, localP, yield) {
				return false
			}
		case entryBatch:
			if e.batch != nil && len(e.batch.Sprites) > 0 {
				sprites := slices.Clone(e.batch.Sprites)
				slices.SortStableFunc(sprites, func(a, b *sprite.Sprite) int {
					var az, bz int
					if a != nil {
						az = a.Z
					}
					if b != nil {
						bz = b.Z
					}
					return cmp.Compare(az, bz)
				})
				for si := len(sprites) - 1; si >= 0; si-- {
					if !s.testSpriteHit(l, e.batch, sprites[si], viewP, localP, yield) {
						return false
					}
				}
			}
		case entryFilteredBatch:
			if e.batch != nil && len(e.batch.Sprites) > 0 {
				sprites := l.sortBatchSprites(make([]*sprite.Sprite, 0, len(e.batch.Sprites)), e.batch)
				for si := len(sprites) - 1; si >= 0; si-- {
					if !s.testSpriteHit(l, e.batch, sprites[si], viewP, localP, yield) {
						return false
					}
				}
			}
		case entryCanvasGroup:
			if e.canvasGroup != nil && e.canvasGroup.Visible && len(e.canvasGroup.Items) > 0 {
				sub := Layer{Items: e.canvasGroup.Items}
				subEntries := sub.buildDrawEntries(nil, nil, false)
				if !s.walkLayerEntries(l, subEntries, viewP, localP, yield) {
					return false
				}
			}
		case entryCachedGroup:
			if e.cachedGroup != nil && e.cachedGroup.Visible && len(e.cachedGroup.Items) > 0 {
				sub := Layer{Items: e.cachedGroup.Items}
				subEntries := sub.buildDrawEntries(nil, nil, false)
				if !s.walkLayerEntries(l, subEntries, viewP, localP, yield) {
					return false
				}
			}
		}
	}
	return true
}

func (s *Scene) testSpriteHit(l *Layer, batch *sprite.Batch, sp *sprite.Sprite, viewP, localP core.Point, yield func(HitResult) bool) bool {
	if sp == nil {
		return true
	}
	var opts HitOptions
	if s.spriteHits != nil {
		opts = s.spriteHits[sp]
	}
	if opts.Ignore || opts.EventMode != EventAuto {
		return true
	}
	var matched bool
	if opts.Hit != nil {
		matched = opts.Hit(localP)
	} else {
		matched = SpriteContains(sp, localP)
	}
	if !matched {
		return true
	}
	r := HitResult{
		Layer:     l,
		Space:     l.Space,
		Point:     localP,
		ViewPoint: viewP,
		Sprite:    sp,
		Batch:     batch,
	}
	return yield(r)
}

// DispatchPress hit-tests ev.Position from topmost to bottommost and invokes the OnPress callback of the topmost hit target that is not EventPassive or EventNone when set. A topmost target without OnPress blocks the press. It returns whether a callback ran.
func (s *Scene) DispatchPress(ev core.PressEvent) bool {
	if s == nil || !isFinitePoint(ev.Position) {
		return false
	}
	handled := false
	s.walkHits(ev.Position, func(hit HitResult) bool {
		if hit.Drawable != nil {
			if hit.Drawable.EventMode == EventPassive || hit.Drawable.EventMode == EventNone {
				return true
			}
			if hit.Drawable.OnPress != nil {
				hit.Drawable.OnPress(hit, ev)
				handled = true
				return false
			}
			return false
		}
		if hit.Sprite != nil {
			var opts HitOptions
			if s.spriteHits != nil {
				opts = s.spriteHits[hit.Sprite]
			}
			if opts.EventMode == EventPassive || opts.EventMode == EventNone {
				return true
			}
			if opts.OnPress != nil {
				opts.OnPress(hit, ev)
				handled = true
				return false
			}
			return false
		}
		return true
	})
	return handled
}

// DispatchTouch hit-tests each changed finger of ev (or all fingers when none are marked Changed) and routes it to the OnTouch callback of the topmost hit target that is not EventPassive or EventNone, or to OnPress on TouchStart when OnTouch is nil. A topmost target without either callback blocks the touch. It returns whether any callback ran.
func (s *Scene) DispatchTouch(ev core.TouchEvent) bool {
	if s == nil || len(ev.Touches) == 0 {
		return false
	}
	hasChanged := false
	for _, t := range ev.Touches {
		if t.Changed {
			hasChanged = true
			break
		}
	}
	handled := false
	for _, t := range ev.Touches {
		if hasChanged && !t.Changed {
			continue
		}
		if !isFinitePoint(t.Position) {
			continue
		}
		s.walkHits(t.Position, func(hit HitResult) bool {
			if hit.Drawable != nil {
				if hit.Drawable.EventMode == EventPassive || hit.Drawable.EventMode == EventNone {
					return true
				}
				if hit.Drawable.OnTouch != nil {
					hit.Drawable.OnTouch(hit, ev)
					handled = true
					return false
				}
				if ev.Phase == core.TouchStart && hit.Drawable.OnPress != nil {
					hit.Drawable.OnPress(hit, core.PressEvent{
						Position:     t.Position,
						PagePosition: t.PagePosition,
						Clicks:       1,
					})
					handled = true
					return false
				}
				return false
			}
			if hit.Sprite != nil {
				var opts HitOptions
				if s.spriteHits != nil {
					opts = s.spriteHits[hit.Sprite]
				}
				if opts.EventMode == EventPassive || opts.EventMode == EventNone {
					return true
				}
				if opts.OnTouch != nil {
					opts.OnTouch(hit, ev)
					handled = true
					return false
				}
				if ev.Phase == core.TouchStart && opts.OnPress != nil {
					opts.OnPress(hit, core.PressEvent{
						Position:     t.Position,
						PagePosition: t.PagePosition,
						Clicks:       1,
					})
					handled = true
					return false
				}
				return false
			}
			return true
		})
	}
	return handled
}

package sprite

import (
	"math"
	"slices"
	"sync"

	"github.com/nsgo-dev/nsgo-game/pkg/math2d"
	"github.com/nsgo-dev/nsgo/core"
)

type maskKind uint8

const (
	maskNone maskKind = iota
	maskRect
	maskRoundRect
	maskCircle
	maskEllipse
	maskPolygon
	maskPath
	maskAlpha
)

type maskState uint8

const (
	maskUnmasked maskState = iota
	maskEmpty
	maskActive
)

const (
	// inverseMaskExtent is the half-size margin added around a geometric mask's
	// bounding box when forming the outer rectangle for EvenOdd inverse cutouts.
	inverseMaskExtent float32 = 1e6

	maxMaskOffscreenDim    = 4096
	maxMaskOffscreenPixels = 1 << 24
	maxMaskOffscreenScale  = 4.0
	minMaskOffscreenScale  = 0.0625
	maxMaskNestDepth       = 8
)

type maskOffscreenState struct {
	mu            sync.Mutex
	slots         []uint64
	depth         int
	lastTarget    *core.Drawing
	lastTargetOps int
	targetUses    int
}

func (s *maskOffscreenState) acquireSlot(d *core.Drawing) (slotID uint64, ok bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.depth >= maxMaskNestDepth {
		return 0, false
	}
	var targetSlot int
	if s.lastTarget == d && len(d.Ops) > s.lastTargetOps {
		targetSlot = s.targetUses
		s.targetUses++
		s.lastTargetOps = len(d.Ops)
	} else {
		s.lastTarget = d
		s.targetUses = 1
		s.lastTargetOps = len(d.Ops)
		targetSlot = 0
	}
	idx := targetSlot*maxMaskNestDepth + s.depth
	for len(s.slots) <= idx {
		s.slots = append(s.slots, spriteFilterOffscreenIDBase|nextSpriteFilterOffscreenID.Add(1))
	}
	s.depth++
	return s.slots[idx], true
}

func (s *maskOffscreenState) releaseDepth() {
	s.mu.Lock()
	if s.depth > 0 {
		s.depth--
	}
	s.mu.Unlock()
}

// Mask clips drawing to a rectangle, rounded rectangle, circle, ellipse, polygon,
// arbitrary path, or soft alpha texture in the drawing's coordinates.
//
// Its zero value leaves drawing unmasked. Setting Inverse (or calling InvertMask)
// punches a transparent hole out of masked content instead of keeping the mask's
// interior. A non-inverted mask whose shape has no area (a non-positive rectangle
// or radius, non-finite coordinates, a polygon of fewer than three points, an empty
// path, or an empty alpha source) clips everything drawn through it; inverting an
// empty mask punches nothing and leaves drawing unmasked.
type Mask struct {
	// Inverse inverts the mask when true, punching a transparent cutout out of
	// masked content (using core.CompositeDestinationOut for alpha masks and
	// EvenOdd outer-rect punches for geometric masks).
	Inverse bool

	kind     maskKind
	x, y     float32
	w, h     float32 // width/height for rect/roundRect/alpha, radii rx/ry for ellipse, radius in w for circle
	r        float32 // corner radius for roundRect
	points   []core.Point
	path     *core.Path
	fillRule core.FillRule
	flatSubs []graphicsFlatSubpath
	alphaSrc core.ImageSource
	offState *maskOffscreenState
}

// RectMask returns a mask that clips drawing to the rectangle b.
func RectMask(b core.Bounds) Mask {
	return Mask{
		kind: maskRect,
		x:    float32(b.Origin.X),
		y:    float32(b.Origin.Y),
		w:    float32(b.Size.Width),
		h:    float32(b.Size.Height),
	}
}

// RoundRectMask returns a mask that clips drawing to the rounded rectangle b with corner radius r.
func RoundRectMask(b core.Bounds, radius float32) Mask {
	return Mask{
		kind: maskRoundRect,
		x:    float32(b.Origin.X),
		y:    float32(b.Origin.Y),
		w:    float32(b.Size.Width),
		h:    float32(b.Size.Height),
		r:    radius,
	}
}

// CircleMask returns a mask that clips drawing to the circle centered at (cx, cy) with radius r.
func CircleMask(cx, cy, r float32) Mask {
	return Mask{kind: maskCircle, x: cx, y: cy, w: r}
}

// EllipseMask returns a mask that clips drawing to the ellipse centered at (cx, cy) with radii rx and ry.
func EllipseMask(cx, cy, rx, ry float32) Mask {
	return Mask{kind: maskEllipse, x: cx, y: cy, w: rx, h: ry}
}

// PolygonMask returns a mask that clips drawing to the closed polygon formed by points.
func PolygonMask(points []core.Point) Mask {
	return Mask{kind: maskPolygon, points: slices.Clone(points), offState: &maskOffscreenState{}}
}

// PathMask returns a mask that clips drawing to p using rule (core.NonZero or core.EvenOdd).
// A nil or empty path clips everything drawn through it (or nothing when inverted).
func PathMask(p *core.Path, rule core.FillRule) Mask {
	if p == nil {
		return Mask{kind: maskPath, fillRule: rule}
	}
	cloned := (&core.Path{}).AddPath(p)
	subs := flattenCorePath(cloned)
	return Mask{
		kind:     maskPath,
		path:     cloned,
		fillRule: rule,
		flatSubs: subs,
		offState: &maskOffscreenState{},
	}
}

// AlphaMask returns a mask that modulates masked drawing by the alpha channel of src
// placed in dst (using core.OffscreenCanvas and core.CompositeDestinationIn, or
// core.CompositeDestinationOut when inverted).
func AlphaMask(src core.ImageSource, dst core.Bounds) Mask {
	return Mask{
		kind:     maskAlpha,
		x:        float32(dst.Origin.X),
		y:        float32(dst.Origin.Y),
		w:        float32(dst.Size.Width),
		h:        float32(dst.Size.Height),
		alphaSrc: src,
		offState: &maskOffscreenState{},
	}
}

// InvertMask returns a copy of m with Inverse toggled.
// Inverting a zero (unmasked) Mask returns a zero Mask.
func InvertMask(m Mask) Mask {
	if m.kind == maskNone {
		return Mask{}
	}
	out := m.clone()
	out.Inverse = !out.Inverse
	return out
}

func (m Mask) clone() Mask {
	out := m
	if len(m.points) > 0 {
		out.points = slices.Clone(m.points)
	}
	if m.path != nil {
		out.path = (&core.Path{}).AddPath(m.path)
	}
	if m.offState != nil {
		out.offState = &maskOffscreenState{}
	}
	return out
}

// Contains reports whether drawing-space point p lies inside m.
// A zero (unmasked) Mask returns true for any finite point; a non-finite point
// returns false. For AlphaMask with in-memory Pixels, Contains samples the mask's
// pixel alpha; otherwise it tests the mask's destination rectangle.
func (m Mask) Contains(p math2d.Vec2) bool {
	if !finite(p.X) || !finite(p.Y) {
		return false
	}
	return maskContainsPoint(m, p)
}

// DrawMasked clips or masks d with mask, runs draw, and restores d's state.
// A zero Mask runs draw without clipping; an empty non-inverted mask skips draw.
func DrawMasked(d *core.Drawing, mask Mask, draw func(*core.Drawing)) {
	if d == nil || draw == nil {
		return
	}
	switch mask.state() {
	case maskUnmasked:
		draw(d)
	case maskEmpty:
		return
	case maskActive:
		if mask.needsOffscreen() {
			mask.drawOffscreen(d, draw)
			return
		}
		d.Save()
		mask.clip(d)
		draw(d)
		d.Restore()
	}
}

func (m Mask) shapeValid() bool {
	switch m.kind {
	case maskRect:
		return finite(m.x) && finite(m.y) && finite(m.w) && finite(m.h) && m.w > 0 && m.h > 0
	case maskRoundRect:
		return finite(m.x) && finite(m.y) && finite(m.w) && finite(m.h) && finite(m.r) && m.w > 0 && m.h > 0
	case maskCircle:
		return finite(m.x) && finite(m.y) && finite(m.w) && m.w > 0
	case maskEllipse:
		return finite(m.x) && finite(m.y) && finite(m.w) && finite(m.h) && m.w > 0 && m.h > 0
	case maskPolygon:
		if len(m.points) < 3 {
			return false
		}
		for _, pt := range m.points {
			if !finite(float32(pt.X)) || !finite(float32(pt.Y)) {
				return false
			}
		}
		return true
	case maskPath:
		if m.path == nil || len(m.flatSubs) == 0 {
			return false
		}
		for _, sub := range m.flatSubs {
			if len(sub.pts) >= 3 {
				return true
			}
		}
		return false
	case maskAlpha:
		return !m.alphaSrc.Empty() && finite(m.x) && finite(m.y) && finite(m.w) && finite(m.h) && m.w > 0 && m.h > 0
	default:
		return false
	}
}

func (m Mask) state() maskState {
	if m.kind == maskNone {
		return maskUnmasked
	}
	if !m.shapeValid() {
		if m.Inverse {
			return maskUnmasked
		}
		return maskEmpty
	}
	return maskActive
}

func (m Mask) needsOffscreen() bool {
	if m.kind == maskAlpha {
		return true
	}
	// Inverted PolygonMask and inverted NonZero PathMask may self-overlap (e.g. stars or
	// overlapping subpaths) where EvenOdd outer-rect punch would misclassify winding >= 2
	// regions relative to Mask.Contains (NonZero).
	if m.Inverse && m.kind == maskPolygon {
		return true
	}
	return m.kind == maskPath && m.Inverse && m.fillRule == core.NonZero
}

func (m Mask) shapeBounds() (math2d.Rect, bool) {
	if !m.shapeValid() {
		return math2d.Rect{}, false
	}
	switch m.kind {
	case maskRect, maskRoundRect, maskAlpha:
		return math2d.Rect{X: m.x, Y: m.y, W: m.w, H: m.h}, true
	case maskCircle:
		return math2d.Rect{X: m.x - m.w, Y: m.y - m.w, W: 2 * m.w, H: 2 * m.w}, true
	case maskEllipse:
		return math2d.Rect{X: m.x - m.w, Y: m.y - m.h, W: 2 * m.w, H: 2 * m.h}, true
	case maskPolygon:
		minX, maxX := float32(m.points[0].X), float32(m.points[0].X)
		minY, maxY := float32(m.points[0].Y), float32(m.points[0].Y)
		for _, pt := range m.points[1:] {
			px, py := float32(pt.X), float32(pt.Y)
			if px < minX {
				minX = px
			}
			if px > maxX {
				maxX = px
			}
			if py < minY {
				minY = py
			}
			if py > maxY {
				maxY = py
			}
		}
		return math2d.Rect{X: minX, Y: minY, W: maxX - minX, H: maxY - minY}, true
	case maskPath:
		have := false
		var minX, minY, maxX, maxY float32
		for _, sub := range m.flatSubs {
			for _, pt := range sub.pts {
				if !have {
					minX, maxX = pt.X, pt.X
					minY, maxY = pt.Y, pt.Y
					have = true
				} else {
					minX = min(minX, pt.X)
					maxX = max(maxX, pt.X)
					minY = min(minY, pt.Y)
					maxY = max(maxY, pt.Y)
				}
			}
		}
		if !have {
			return math2d.Rect{}, false
		}
		return math2d.Rect{X: minX, Y: minY, W: maxX - minX, H: maxY - minY}, true
	default:
		return math2d.Rect{}, false
	}
}

func (m Mask) inverseOuterRect() (ox, oy, ow, oh float32) {
	b, ok := m.shapeBounds()
	if !ok {
		return -inverseMaskExtent, -inverseMaskExtent, 2 * inverseMaskExtent, 2 * inverseMaskExtent
	}
	ox = b.X - inverseMaskExtent
	oy = b.Y - inverseMaskExtent
	ow = b.W + 2*inverseMaskExtent
	oh = b.H + 2*inverseMaskExtent
	return ox, oy, ow, oh
}

// clip records a geometric mask's path, clips d to it, and clears the current path
// so later drawing does not inherit it. Callers must check !m.needsOffscreen().
func (m Mask) clip(d *core.Drawing) {
	if m.kind == maskPath {
		if m.Inverse {
			ox, oy, ow, oh := m.inverseOuterRect()
			inv := (&core.Path{}).Rect(ox, oy, ow, oh)
			for seg := range m.path.Segments() {
				if seg.Kind != core.PathMoveTo {
					inv.MoveTo(seg.X, seg.Y)
				}
				break
			}
			inv.AddPath(m.path)
			d.ClipPath(inv, core.EvenOdd)
			return
		}
		d.ClipPath(m.path, m.fillRule)
		return
	}
	d.BeginPath()
	if m.Inverse {
		ox, oy, ow, oh := m.inverseOuterRect()
		d.Rect(ox, oy, ow, oh)
	}
	switch m.kind {
	case maskRect:
		d.Rect(m.x, m.y, m.w, m.h)
	case maskRoundRect:
		r := m.r
		if r < 0 {
			r = 0
		}
		if maxR := min(m.w/2, m.h/2); r > maxR {
			r = maxR
		}
		d.RoundRect(m.x, m.y, m.w, m.h, r)
	case maskCircle:
		if m.Inverse {
			d.MoveTo(m.x+m.w, m.y)
		}
		d.Arc(m.x, m.y, m.w, 0, 2*math.Pi, false)
	case maskEllipse:
		d.Ellipse(m.x, m.y, m.w, m.h)
	case maskPolygon:
		d.MoveTo(float32(m.points[0].X), float32(m.points[0].Y))
		for _, p := range m.points[1:] {
			d.LineTo(float32(p.X), float32(p.Y))
		}
		d.ClosePath()
	}
	if m.Inverse {
		d.ClipEvenOdd().BeginPath()
		return
	}
	d.Clip().BeginPath()
}

func (m Mask) drawOffscreen(d *core.Drawing, draw func(*core.Drawing)) {
	scale := drawingTransformScale(d)
	var rawRect math2d.Rect
	var probe *core.Drawing

	if !m.Inverse && m.kind == maskAlpha {
		rawRect = math2d.Rect{X: m.x, Y: m.y, W: m.w, H: m.h}
	} else {
		// Inverse alpha mask or inverse NonZero path mask: capture content bounds so
		// content outside the cutout rect stays intact.
		probe = core.NewDrawing(nil)
		draw(probe)
		var ok bool
		rawRect, ok = maskDrawingOpBounds(probe)
		if !ok {
			return
		}
		// Fast path: if the cutout shape does not overlap the drawn content at all,
		// skip the offscreen pass and draw directly onto d so active drawing state is preserved.
		if mb, mok := m.shapeBounds(); mok && !rectsOverlap(rawRect, mb) {
			draw(d)
			return
		}
	}

	x0, y0, w, h, effScale, ok := sanitizeMaskOffscreenRect(rawRect, scale)
	if !ok {
		return
	}

	var slotID uint64
	if m.offState != nil {
		var acquired bool
		slotID, acquired = m.offState.acquireSlot(d)
		if !acquired {
			// Max recursion depth reached: fall back to unmasked draw.
			draw(d)
			return
		}
		defer m.offState.releaseDepth()
	} else {
		slotID = spriteFilterOffscreenIDBase | nextSpriteFilterOffscreenID.Add(1)
	}
	ver := nextSpriteFilterOffscreenVer.Add(1)

	offDraw := core.NewDrawing(nil)
	if x0 != 0 || y0 != 0 {
		offDraw.Translate(-x0, -y0)
	}
	offDraw.Save()
	if probe != nil && maskCanReplayDrawing(probe) {
		maskReplayDrawing(offDraw, probe)
	} else {
		draw(offDraw)
	}
	offDraw.Restore()

	offDraw.Save()
	if m.Inverse {
		offDraw.SetComposite(core.CompositeDestinationOut)
		switch m.kind {
		case maskAlpha:
			offDraw.DrawImageIn(m.alphaSrc, m.x, m.y, m.w, m.h)
		case maskPolygon:
			offDraw.BeginPath()
			offDraw.MoveTo(float32(m.points[0].X), float32(m.points[0].Y))
			for _, pt := range m.points[1:] {
				offDraw.LineTo(float32(pt.X), float32(pt.Y))
			}
			offDraw.ClosePath()
			offDraw.SetFillColor(core.RGB(0xffffff))
			offDraw.Fill().BeginPath()
		default:
			offDraw.SetFillColor(core.RGB(0xffffff))
			offDraw.FillPath(m.path, m.fillRule)
		}
	} else {
		offDraw.SetComposite(core.CompositeDestinationIn)
		offDraw.DrawImageIn(m.alphaSrc, m.x, m.y, m.w, m.h)
	}
	offDraw.Restore()

	capSize := core.Size{Width: core.Points(w), Height: core.Points(h)}
	off := &core.OffscreenCanvas{
		ID:      slotID,
		Version: ver,
		Size:    capSize,
		Scale:   effScale,
		Drawing: offDraw,
	}
	src := core.ImageSource{
		Offscreen: off,
		Size:      capSize,
		Version:   ver,
	}
	d.DrawImageIn(src, x0, y0, w, h)
}

func rectsOverlap(a, b math2d.Rect) bool {
	return a.X < b.X+b.W && a.X+a.W > b.X && a.Y < b.Y+b.H && a.Y+a.H > b.Y
}

func maskContainsPoint(m Mask, p math2d.Vec2) bool {
	switch m.state() {
	case maskUnmasked:
		return true
	case maskEmpty:
		return false
	}
	var inside bool
	switch m.kind {
	case maskRect:
		inside = p.X >= m.x && p.X <= m.x+m.w && p.Y >= m.y && p.Y <= m.y+m.h
	case maskRoundRect:
		inside = pointInRoundRect(p, m.x, m.y, m.w, m.h, m.r)
	case maskCircle:
		dx := float64(p.X) - float64(m.x)
		dy := float64(p.Y) - float64(m.y)
		r := float64(m.w)
		inside = dx*dx+dy*dy <= r*r
	case maskEllipse:
		dx := (float64(p.X) - float64(m.x)) / float64(m.w)
		dy := (float64(p.Y) - float64(m.y)) / float64(m.h)
		inside = dx*dx+dy*dy <= 1
	case maskPolygon:
		pts := make([]math2d.Vec2, len(m.points))
		for i, mp := range m.points {
			pts[i] = math2d.Vec2{X: float32(mp.X), Y: float32(mp.Y)}
		}
		inside = pointInFilledSubpaths(p, []graphicsFlatSubpath{{pts: pts, closed: true}}, core.NonZero)
	case maskPath:
		inside = pointInFilledSubpaths(p, m.flatSubs, m.fillRule)
	case maskAlpha:
		inside = alphaMaskContainsPoint(m, p)
	default:
		return false
	}
	if m.Inverse {
		return !inside
	}
	return inside
}

func pointInRoundRect(p math2d.Vec2, x, y, w, h, r float32) bool {
	if p.X < x || p.X > x+w || p.Y < y || p.Y > y+h {
		return false
	}
	if r <= 0 {
		return true
	}
	if maxR := min(w/2, h/2); r > maxR {
		r = maxR
	}
	var cx, cy float64
	switch {
	case p.X < x+r && p.Y < y+r:
		cx, cy = float64(x+r), float64(y+r)
	case p.X > x+w-r && p.Y < y+r:
		cx, cy = float64(x+w-r), float64(y+r)
	case p.X > x+w-r && p.Y > y+h-r:
		cx, cy = float64(x+w-r), float64(y+h-r)
	case p.X < x+r && p.Y > y+h-r:
		cx, cy = float64(x+r), float64(y+h-r)
	default:
		return true
	}
	dx := float64(p.X) - cx
	dy := float64(p.Y) - cy
	fr := float64(r)
	return dx*dx+dy*dy <= fr*fr
}

func alphaMaskContainsPoint(m Mask, p math2d.Vec2) bool {
	if p.X < m.x || p.X >= m.x+m.w || p.Y < m.y || p.Y >= m.y+m.h {
		return false
	}
	pix := m.alphaSrc.Pixels
	if pix == nil || pix.Rect.Empty() {
		return true
	}
	b := pix.Rect
	u := (float64(p.X) - float64(m.x)) / float64(m.w)
	v := (float64(p.Y) - float64(m.y)) / float64(m.h)
	ix := b.Min.X + int(math.Floor(u*float64(b.Dx())))
	iy := b.Min.Y + int(math.Floor(v*float64(b.Dy())))
	ix = min(max(ix, b.Min.X), b.Max.X-1)
	iy = min(max(iy, b.Min.Y), b.Max.Y-1)
	return pix.RGBAAt(ix, iy).A > 0
}

func flattenCorePath(p *core.Path) []graphicsFlatSubpath {
	if p == nil {
		return nil
	}
	var subs []graphicsFlatSubpath
	var cur []math2d.Vec2
	var curPt, subStart math2d.Vec2
	hasCur := false

	flush := func(closed bool) {
		if len(cur) >= 3 {
			subs = append(subs, graphicsFlatSubpath{pts: cur, closed: closed})
		}
		cur = nil
	}

	for seg := range p.Segments() {
		switch seg.Kind {
		case core.PathMoveTo:
			flush(false)
			if !finite(seg.X) || !finite(seg.Y) {
				return nil
			}
			curPt = math2d.Vec2{X: seg.X, Y: seg.Y}
			subStart = curPt
			cur = []math2d.Vec2{curPt}
			hasCur = true
		case core.PathLineTo:
			if !finite(seg.X) || !finite(seg.Y) {
				return nil
			}
			pt := math2d.Vec2{X: seg.X, Y: seg.Y}
			if len(cur) == 0 {
				if hasCur {
					cur = []math2d.Vec2{curPt}
					subStart = curPt
				} else {
					subStart = pt
				}
			}
			cur = append(cur, pt)
			curPt = pt
			hasCur = true
		case core.PathQuadTo:
			if !finite(seg.X1) || !finite(seg.Y1) || !finite(seg.X) || !finite(seg.Y) {
				return nil
			}
			if len(cur) == 0 {
				if !hasCur {
					curPt = math2d.Vec2{X: seg.X1, Y: seg.Y1}
					hasCur = true
				}
				subStart = curPt
				cur = []math2d.Vec2{curPt}
			}
			x0, y0 := float64(curPt.X), float64(curPt.Y)
			cx, cy := float64(seg.X1), float64(seg.Y1)
			ex, ey := float64(seg.X), float64(seg.Y)
			length := math.Hypot(cx-x0, cy-y0) + math.Hypot(ex-cx, ey-cy)
			steps := min(128, max(8, int(math.Ceil(length/2))))
			for i := 1; i <= steps; i++ {
				t := float64(i) / float64(steps)
				u := 1 - t
				px := float32(u*u*x0 + 2*u*t*cx + t*t*ex)
				py := float32(u*u*y0 + 2*u*t*cy + t*t*ey)
				cur = append(cur, math2d.Vec2{X: px, Y: py})
			}
			curPt = math2d.Vec2{X: seg.X, Y: seg.Y}
		case core.PathCubicTo:
			if !finite(seg.X1) || !finite(seg.Y1) || !finite(seg.X2) || !finite(seg.Y2) || !finite(seg.X) || !finite(seg.Y) {
				return nil
			}
			if len(cur) == 0 {
				if !hasCur {
					curPt = math2d.Vec2{X: seg.X1, Y: seg.Y1}
					hasCur = true
				}
				subStart = curPt
				cur = []math2d.Vec2{curPt}
			}
			x0, y0 := float64(curPt.X), float64(curPt.Y)
			c1x, c1y := float64(seg.X1), float64(seg.Y1)
			c2x, c2y := float64(seg.X2), float64(seg.Y2)
			ex, ey := float64(seg.X), float64(seg.Y)
			length := math.Hypot(c1x-x0, c1y-y0) + math.Hypot(c2x-c1x, c2y-c1y) + math.Hypot(ex-c2x, ey-c2y)
			steps := min(128, max(8, int(math.Ceil(length/2))))
			for i := 1; i <= steps; i++ {
				t := float64(i) / float64(steps)
				u := 1 - t
				px := float32(u*u*u*x0 + 3*u*u*t*c1x + 3*u*t*t*c2x + t*t*t*ex)
				py := float32(u*u*u*y0 + 3*u*u*t*c1y + 3*u*t*t*c2y + t*t*t*ey)
				cur = append(cur, math2d.Vec2{X: px, Y: py})
			}
			curPt = math2d.Vec2{X: seg.X, Y: seg.Y}
		case core.PathClose:
			flush(true)
			if hasCur {
				curPt = subStart
			}
		}
	}
	flush(true)
	return subs
}

func drawingTransformScale(d *core.Drawing) float32 {
	if d == nil || len(d.Ops) == 0 {
		return 1
	}
	cur := math2d.Identity()
	var stack []math2d.Affine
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
		case core.DrawSetTransform:
			cur = math2d.Affine{A: op.X1, B: op.Y1, C: op.X2, D: op.Y2, Tx: op.X, Ty: op.Y}
		}
	}
	sx := math.Hypot(float64(cur.A), float64(cur.B))
	sy := math.Hypot(float64(cur.C), float64(cur.D))
	s := max(sx, sy)
	if math.IsNaN(s) || math.IsInf(s, 0) || s <= 1 {
		return 1
	}
	if s > maxMaskOffscreenScale {
		return maxMaskOffscreenScale
	}
	return float32(s)
}

func sanitizeMaskOffscreenRect(r math2d.Rect, scale float32) (x0, y0, w, h, effScale float32, ok bool) {
	if !finite(r.X) || !finite(r.Y) || !finite(r.W) || !finite(r.H) || !(r.W > 0) || !(r.H > 0) {
		return 0, 0, 0, 0, 1, false
	}
	fx0 := math.Floor(float64(r.X))
	fy0 := math.Floor(float64(r.Y))
	fx1 := math.Ceil(float64(r.X) + float64(r.W))
	fy1 := math.Ceil(float64(r.Y) + float64(r.H))
	if math.IsNaN(fx0) || math.IsInf(fx0, 0) || math.IsNaN(fy0) || math.IsInf(fy0, 0) ||
		math.IsNaN(fx1) || math.IsInf(fx1, 0) || math.IsNaN(fy1) || math.IsInf(fy1, 0) {
		return 0, 0, 0, 0, 1, false
	}
	fw := fx1 - fx0
	fh := fy1 - fy0
	if !(fw > 0) || !(fh > 0) || math.IsInf(fw, 0) || math.IsInf(fh, 0) {
		return 0, 0, 0, 0, 1, false
	}
	if fw > maxMaskOffscreenDim {
		fw = maxMaskOffscreenDim
	}
	if fh > maxMaskOffscreenDim {
		fh = maxMaskOffscreenDim
	}
	s := float64(scale)
	if !(s > 0) || math.IsNaN(s) || math.IsInf(s, 0) {
		s = 1
	} else if s < minMaskOffscreenScale {
		s = minMaskOffscreenScale
	} else if s > maxMaskOffscreenScale {
		s = maxMaskOffscreenScale
	}
	pw := math.Ceil(fw * s)
	ph := math.Ceil(fh * s)
	if pw*ph > maxMaskOffscreenPixels {
		s *= math.Sqrt(float64(maxMaskOffscreenPixels) / (pw * ph))
		if s < minMaskOffscreenScale {
			s = minMaskOffscreenScale
		}
		for math.Ceil(fw*s)*math.Ceil(fh*s) > maxMaskOffscreenPixels && s > 1e-4 {
			s *= 0.9
		}
	}
	if math.Ceil(fw*s) < 1 || math.Ceil(fh*s) < 1 {
		return 0, 0, 0, 0, 1, false
	}
	x0, y0, w, h, effScale = float32(fx0), float32(fy0), float32(fw), float32(fh), float32(s)
	if !finite(x0) || !finite(y0) || !finite(w) || !finite(h) || !(w > 0) || !(h > 0) {
		return 0, 0, 0, 0, 1, false
	}
	return x0, y0, w, h, effScale, true
}

func maskDrawingOpBounds(d *core.Drawing) (math2d.Rect, bool) {
	if d == nil || len(d.Ops) == 0 {
		return math2d.Rect{}, false
	}
	type st struct {
		xform     math2d.Affine
		lineWidth float32
	}
	cur := st{xform: math2d.Identity(), lineWidth: 1}
	var stack []st
	var union math2d.Rect
	has := false
	addTransformed := func(tr math2d.Rect) {
		if tr.W <= 0 || tr.H <= 0 || !finite(tr.X) || !finite(tr.Y) || !finite(tr.W) || !finite(tr.H) {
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
		if r.W <= 0 || r.H <= 0 || !finite(r.X) || !finite(r.Y) || !finite(r.W) || !finite(r.H) {
			return
		}
		addTransformed(cur.xform.TransformRect(r))
	}

	var pMinX, pMinY, pMaxX, pMaxY float32
	hasPath := false
	addPathPt := func(px, py float32) {
		if !finite(px) || !finite(py) {
			return
		}
		tp := cur.xform.TransformPoint(math2d.Vec2{X: px, Y: py})
		if !finite(tp.X) || !finite(tp.Y) {
			return
		}
		if !hasPath {
			pMinX, pMaxX = tp.X, tp.X
			pMinY, pMaxY = tp.Y, tp.Y
			hasPath = true
		} else {
			pMinX = min(pMinX, tp.X)
			pMaxX = max(pMaxX, tp.X)
			pMinY = min(pMinY, tp.Y)
			pMaxY = max(pMaxY, tp.Y)
		}
	}

	addPathRect := func(x, y, w, h float32) {
		if !finite(x) || !finite(y) || !finite(w) || !finite(h) {
			return
		}
		if w < 0 {
			x += w
			w = -w
		}
		if h < 0 {
			y += h
			h = -h
		}
		if w <= 0 || h <= 0 {
			return
		}
		addPathPt(x, y)
		addPathPt(x+w, y)
		addPathPt(x+w, y+h)
		addPathPt(x, y+h)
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
			if finite(op.W) && op.W > 0 {
				cur.lineWidth = op.W
			}
		case core.DrawBeginPath:
			hasPath = false
		case core.DrawMoveTo, core.DrawLineTo:
			addPathPt(op.X, op.Y)
		case core.DrawQuadTo:
			addPathPt(op.X1, op.Y1)
			addPathPt(op.X, op.Y)
		case core.DrawCubicTo:
			addPathPt(op.X1, op.Y1)
			addPathPt(op.X2, op.Y2)
			addPathPt(op.X, op.Y)
		case core.DrawRect, core.DrawRoundRect:
			addPathRect(op.X, op.Y, op.W, op.H)
		case core.DrawArc:
			r := float32(math.Abs(float64(op.R)))
			if r > 0 {
				addPathRect(op.X-r, op.Y-r, 2*r, 2*r)
			}
		case core.DrawEllipse:
			rx := float32(math.Abs(float64(op.R)))
			ry := float32(math.Abs(float64(op.RY)))
			if ry == 0 {
				ry = rx
			}
			if rx > 0 && ry > 0 {
				addPathRect(op.X-rx, op.Y-ry, 2*rx, 2*ry)
			}
		case core.DrawFill:
			if hasPath && pMaxX > pMinX && pMaxY > pMinY {
				addTransformed(math2d.Rect{X: pMinX, Y: pMinY, W: pMaxX - pMinX, H: pMaxY - pMinY})
			}
		case core.DrawStroke:
			if hasPath {
				sx := float32(math.Hypot(float64(cur.xform.A), float64(cur.xform.B)))
				sy := float32(math.Hypot(float64(cur.xform.C), float64(cur.xform.D)))
				pad := max(cur.lineWidth*0.5*max(sx, sy), 0.5)
				addTransformed(math2d.Rect{X: pMinX - pad, Y: pMinY - pad, W: (pMaxX - pMinX) + 2*pad, H: (pMaxY - pMinY) + 2*pad})
			}
		case core.DrawShader:
			add(math2d.Rect{X: op.X, Y: op.Y, W: op.W, H: op.H})
		case core.DrawFillText, core.DrawStrokeText:
			if op.Text == "" {
				continue
			}
			m := d.TextMetrics(op.Text, op.Font)
			w := max(m.Width, float32(len([]rune(op.Text)))*6)
			asc := max(m.Ascent, 7)
			desc := max(m.Descent, 2)
			if op.Font.Size > 0 {
				asc = max(asc, float32(op.Font.Size))
				desc = max(desc, float32(op.Font.Size)*0.35)
			}
			pad := float32(1)
			if op.Kind == core.DrawStrokeText {
				pad = max(cur.lineWidth*0.5, 1)
			}
			add(math2d.Rect{
				X: op.X + op.X1 - pad,
				Y: op.Y + op.Y1 - asc - pad,
				W: w + 2*pad,
				H: asc + desc + 2*pad,
			})
		case core.DrawImage:
			w, h := op.W, op.H
			if w == 0 && h == 0 {
				if img := d.Image(op); img != nil {
					w, h = float32(img.Size.Width), float32(img.Size.Height)
					if (w <= 0 || h <= 0) && img.Offscreen != nil {
						w, h = float32(img.Offscreen.Size.Width), float32(img.Offscreen.Size.Height)
					}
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
					if !finite(vx) || !finite(vy) {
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

func maskCanReplayDrawing(src *core.Drawing) bool {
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

func maskReplayDrawing(dst, src *core.Drawing) {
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

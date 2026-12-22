package sprite

import (
	"math"
	"slices"
	"sync/atomic"

	"github.com/nsgo-dev/nsgo-game/pkg/math2d"
	"github.com/nsgo-dev/nsgo/core"
)

const (
	// bezierCircleKappa is 4*(sqrt(2)-1)/3, the standard cubic Bezier handle
	// length ratio for approximating a 90-degree circular or elliptical arc.
	bezierCircleKappa = 0.55228474983079339840

	// maxGraphicsCommands caps retained fill/stroke draw commands per GraphicsContext.
	maxGraphicsCommands = 16384
	// maxGraphicsOps caps retained vector path operations per GraphicsContext.
	maxGraphicsOps = 65536
	// maxGraphicsDashEntries caps dash pattern entries on a GraphicsStroke.
	maxGraphicsDashEntries = 128
	// maxGraphicsGradientStops caps color stops retained on a gradient fill or stroke.
	maxGraphicsGradientStops = 256
	// maxGraphicsFlattenDepth caps recursive adaptive Bezier subdivision.
	maxGraphicsFlattenDepth = 10
	// graphicsFlattenTolSq is the squared flatness tolerance (0.25^2 pt^2) for curve flattening.
	graphicsFlattenTolSq = 0.0625
	// defaultGraphicsMiterLimit matches Canvas 2D and core.Drawing's default miter limit.
	defaultGraphicsMiterLimit = 10.0
)

// GraphicsFill describes how a GraphicsContext path is filled.
//
// When Gradient is non-nil it paints with that core.CanvasGradient; otherwise it
// paints with Color. Alpha multiplies the fill opacity in [0, 1]; a zero Alpha
// defaults to 1 so struct literals like GraphicsFill{Color: core.RGB(0xff0000)}
// draw opaque (use a transparent color or Graphics.Alpha for transparency).
// Negative or non-finite Alpha draws nothing.
type GraphicsFill struct {
	Color    core.Color
	Gradient *core.CanvasGradient
	Alpha    float32
	Rule     core.FillRule
}

// GraphicsStroke describes how a GraphicsContext path is stroked.
//
// Width must be positive and finite to draw. When Gradient is non-nil it strokes
// with that core.CanvasGradient; otherwise it strokes with Color. Alpha
// multiplies stroke opacity in [0, 1]; zero defaults to 1. MiterLimit <= 0
// defaults to 10 (matching Canvas 2D and core.Drawing).
type GraphicsStroke struct {
	Color      core.Color
	Gradient   *core.CanvasGradient
	Width      float32
	Alpha      float32
	Cap        core.LineCap
	Join       core.LineJoin
	MiterLimit float32
	Dash       []float32
	DashOffset float32
}

func (f GraphicsFill) effectiveAlpha() float32 {
	if !finite(f.Alpha) || f.Alpha < 0 {
		return 0
	}
	if f.Alpha == 0 || f.Alpha >= 1 {
		return 1
	}
	return f.Alpha
}

func (f GraphicsFill) visible() bool {
	if f.effectiveAlpha() <= 0 {
		return false
	}
	if f.Gradient != nil {
		return len(f.Gradient.Stops) > 0
	}
	return f.Color != 0 && f.Color&0xff != 0
}

func (s GraphicsStroke) effectiveAlpha() float32 {
	if !finite(s.Alpha) || s.Alpha < 0 {
		return 0
	}
	if s.Alpha == 0 || s.Alpha >= 1 {
		return 1
	}
	return s.Alpha
}

func (s GraphicsStroke) effectiveMiterLimit() float32 {
	if !finite(s.MiterLimit) || s.MiterLimit <= 0 {
		return defaultGraphicsMiterLimit
	}
	return s.MiterLimit
}

func (s GraphicsStroke) visible() bool {
	if !finite(s.Width) || !(s.Width > 0) || s.effectiveAlpha() <= 0 {
		return false
	}
	if s.Gradient != nil {
		return len(s.Gradient.Stops) > 0
	}
	return s.Color != 0 && s.Color&0xff != 0
}

type graphicsOpKind uint8

const (
	gOpMoveTo graphicsOpKind = iota
	gOpLineTo
	gOpQuadTo
	gOpCubicTo
	gOpArc
	gOpClose
)

type graphicsPathOp struct {
	kind           graphicsOpKind
	x, y           float32
	x1, y1, x2, y2 float32 // quad: (x1,y1)=ctrl; cubic: (x1,y1),(x2,y2)=ctrls; arc: (x,y)=center, x1=r, y1=a0, x2=a1
	ccw            bool
}

type graphicsSubpath struct {
	ops    []graphicsPathOp
	isHole bool
	hasPen bool
	penX   float32
	penY   float32
	subX   float32
	subY   float32
}

var emptyGraphicsLineDash core.LineDash

type graphicsCmd struct {
	isStroke   bool
	fill       GraphicsFill
	stroke     GraphicsStroke
	strokeDash core.LineDash
	opStart    int
	opLen      int
}

type graphicsFlatSubpath struct {
	pts    []math2d.Vec2
	closed bool
}

type graphicsCmdGeom struct {
	bounds     math2d.Rect
	valid      bool
	subs       []graphicsFlatSubpath
	strokeSubs []graphicsFlatSubpath
}

type graphicsGeomCache struct {
	bounds    math2d.Rect
	hasBounds bool
	cmds      []graphicsCmdGeom
}

// GraphicsContext holds a retained, resolution-independent list of 2D vector
// draw commands (filled shapes, stroked paths, Bezier curves, arcs, multi-subpath
// holes, linear/radial gradients, and parsed SVG d-paths).
//
// One GraphicsContext can be shared across multiple Graphics instances with
// independent transforms, Alpha, Tint, Blend, and Mask without copying path
// geometry. Read operations (Draw, Bounds, Contains) are safe for concurrent use
// once the context is no longer being mutated.
type GraphicsContext struct {
	ops              []graphicsPathOp
	cmds             []graphicsCmd
	pending          []graphicsSubpath
	pathCommitted    bool
	pendingSpanValid bool
	pendingOpStart   int
	pendingOpLen     int
	nextIsHole       bool
	lastFillCmd      int

	geom atomic.Pointer[graphicsGeomCache]
}

// NewGraphicsContext returns an empty retained GraphicsContext ready for fluent path construction.
func NewGraphicsContext() *GraphicsContext {
	return &GraphicsContext{lastFillCmd: -1}
}

// Clear removes all pending paths and committed draw commands from c and returns c.
func (c *GraphicsContext) Clear() *GraphicsContext {
	if c == nil {
		return nil
	}
	c.ops = c.ops[:0]
	c.cmds = c.cmds[:0]
	c.pending = c.pending[:0]
	c.pathCommitted = false
	c.pendingSpanValid = false
	c.pendingOpStart = 0
	c.pendingOpLen = 0
	c.nextIsHole = false
	c.lastFillCmd = -1
	c.geom.Store(nil)
	return c
}

// Clone returns a deep copy of c whose commands, path operations, gradients, and
// dash slices share no mutable memory with c.
func (c *GraphicsContext) Clone() *GraphicsContext {
	if c == nil {
		return nil
	}
	out := &GraphicsContext{
		ops:              slices.Clone(c.ops),
		cmds:             make([]graphicsCmd, len(c.cmds)),
		pending:          make([]graphicsSubpath, len(c.pending)),
		pathCommitted:    c.pathCommitted,
		pendingSpanValid: c.pendingSpanValid,
		pendingOpStart:   c.pendingOpStart,
		pendingOpLen:     c.pendingOpLen,
		nextIsHole:       c.nextIsHole,
		lastFillCmd:      c.lastFillCmd,
	}
	for i, cmd := range c.cmds {
		cmd.fill.Gradient = cloneCanvasGradient(cmd.fill.Gradient)
		cmd.stroke.Gradient = cloneCanvasGradient(cmd.stroke.Gradient)
		cmd.stroke.Dash = slices.Clone(cmd.stroke.Dash)
		cmd.strokeDash = core.LineDash(cmd.stroke.Dash)
		out.cmds[i] = cmd
	}
	for i, sub := range c.pending {
		sub.ops = slices.Clone(sub.ops)
		out.pending[i] = sub
	}
	return out
}

// Empty reports whether c has no committed draw commands.
func (c *GraphicsContext) Empty() bool {
	return c == nil || len(c.cmds) == 0
}

func (c *GraphicsContext) beginShapeEdit() {
	if c.pathCommitted {
		c.pending = c.pending[:0]
		c.pathCommitted = false
		c.pendingSpanValid = false
		c.pendingOpStart = 0
		c.pendingOpLen = 0
		c.nextIsHole = false
	}
}

func (c *GraphicsContext) pendingOpCount() int {
	n := 0
	for i := range c.pending {
		n += len(c.pending[i].ops)
	}
	return n
}

func (c *GraphicsContext) canAddOps(need int) bool {
	return len(c.ops)+c.pendingOpCount()+need <= maxGraphicsOps
}

func (c *GraphicsContext) startSubpath(x, y float32) *graphicsSubpath {
	c.pending = append(c.pending, graphicsSubpath{
		ops:    []graphicsPathOp{{kind: gOpMoveTo, x: x, y: y}},
		isHole: c.nextIsHole,
		hasPen: true,
		penX:   x,
		penY:   y,
		subX:   x,
		subY:   y,
	})
	return &c.pending[len(c.pending)-1]
}

func (c *GraphicsContext) activeSubpath() *graphicsSubpath {
	if len(c.pending) == 0 {
		return nil
	}
	sub := &c.pending[len(c.pending)-1]
	if sub.isHole != c.nextIsHole {
		return nil
	}
	return sub
}

// MoveTo starts a new subpath at (x, y) and returns c.
func (c *GraphicsContext) MoveTo(x, y float32) *GraphicsContext {
	if c == nil || !finite(x) || !finite(y) {
		return c
	}
	c.beginShapeEdit()
	if !c.canAddOps(1) {
		return c
	}
	c.startSubpath(x, y)
	return c
}

// LineTo appends a straight line segment to (x, y) (or starts a subpath when none is active) and returns c.
func (c *GraphicsContext) LineTo(x, y float32) *GraphicsContext {
	if c == nil || !finite(x) || !finite(y) {
		return c
	}
	c.beginShapeEdit()
	if !c.canAddOps(1) {
		return c
	}
	sub := c.activeSubpath()
	if sub == nil || !sub.hasPen {
		c.startSubpath(x, y)
		return c
	}
	sub.ops = append(sub.ops, graphicsPathOp{kind: gOpLineTo, x: x, y: y})
	sub.penX, sub.penY = x, y
	return c
}

// QuadTo appends a quadratic Bezier curve with control point (cx, cy) to (x, y) and returns c.
func (c *GraphicsContext) QuadTo(cx, cy, x, y float32) *GraphicsContext {
	if c == nil || !finite(cx) || !finite(cy) || !finite(x) || !finite(y) {
		return c
	}
	c.beginShapeEdit()
	if !c.canAddOps(2) {
		return c
	}
	sub := c.activeSubpath()
	if sub == nil || !sub.hasPen {
		sub = c.startSubpath(cx, cy)
	}
	sub.ops = append(sub.ops, graphicsPathOp{kind: gOpQuadTo, x1: cx, y1: cy, x: x, y: y})
	sub.penX, sub.penY = x, y
	return c
}

// CubicTo appends a cubic Bezier curve with control points (c1x, c1y) and (c2x, c2y) to (x, y) and returns c.
func (c *GraphicsContext) CubicTo(c1x, c1y, c2x, c2y, x, y float32) *GraphicsContext {
	if c == nil || !finite(c1x) || !finite(c1y) || !finite(c2x) || !finite(c2y) || !finite(x) || !finite(y) {
		return c
	}
	c.beginShapeEdit()
	if !c.canAddOps(2) {
		return c
	}
	sub := c.activeSubpath()
	if sub == nil || !sub.hasPen {
		sub = c.startSubpath(c1x, c1y)
	}
	sub.ops = append(sub.ops, graphicsPathOp{kind: gOpCubicTo, x1: c1x, y1: c1y, x2: c2x, y2: c2y, x: x, y: y})
	sub.penX, sub.penY = x, y
	return c
}

// Arc appends a circular arc centered at (cx, cy) with radius r from startAngle
// to endAngle (radians, clockwise in Y-down space when ccw is false). When a
// subpath is active, a straight segment connects the current point to the arc's
// start point, matching Canvas 2D arc semantics.
func (c *GraphicsContext) Arc(cx, cy, r, startAngle, endAngle float32, ccw bool) *GraphicsContext {
	if c == nil || !finite(cx) || !finite(cy) || !finite(r) || !finite(startAngle) || !finite(endAngle) || !(r > 0) {
		return c
	}
	a0, sweep := normalizeArcSweep(float64(startAngle), float64(endAngle), ccw)
	a1 := a0 + sweep
	s0, c0 := math.Sincos(a0)
	sx := float32(float64(cx) + float64(r)*c0)
	sy := float32(float64(cy) + float64(r)*s0)
	s1, c1 := math.Sincos(a1)
	ex := float32(float64(cx) + float64(r)*c1)
	ey := float32(float64(cy) + float64(r)*s1)
	if !finite(sx) || !finite(sy) || !finite(ex) || !finite(ey) || !finite(float32(a1)) {
		return c
	}
	c.beginShapeEdit()
	if !c.canAddOps(2) {
		return c
	}

	sub := c.activeSubpath()
	if sub == nil || !sub.hasPen {
		sub = c.startSubpath(sx, sy)
	}
	sub.ops = append(sub.ops, graphicsPathOp{
		kind: gOpArc,
		x:    cx,
		y:    cy,
		x1:   r,
		y1:   float32(a0),
		x2:   float32(a1),
		ccw:  ccw,
	})
	sub.penX, sub.penY = ex, ey
	return c
}

// ArcTo appends a circular arc of radius r tangent to the segments (current -> (x1, y1))
// and ((x1, y1) -> (x2, y2)), matching Canvas 2D arcTo semantics.
func (c *GraphicsContext) ArcTo(x1, y1, x2, y2, r float32) *GraphicsContext {
	if c == nil || !finite(x1) || !finite(y1) || !finite(x2) || !finite(y2) || !finite(r) || r < 0 {
		return c
	}
	c.beginShapeEdit()
	sub := c.activeSubpath()
	if sub == nil || !sub.hasPen {
		return c.MoveTo(x1, y1)
	}
	p0x, p0y := float64(sub.penX), float64(sub.penY)
	p1x, p1y := float64(x1), float64(y1)
	p2x, p2y := float64(x2), float64(y2)
	dx1, dy1 := p0x-p1x, p0y-p1y
	dx2, dy2 := p2x-p1x, p2y-p1y
	len1 := math.Hypot(dx1, dy1)
	len2 := math.Hypot(dx2, dy2)
	if r == 0 || len1 < 1e-9 || len2 < 1e-9 {
		return c.LineTo(x1, y1)
	}
	u1x, u1y := dx1/len1, dy1/len1
	u2x, u2y := dx2/len2, dy2/len2
	cross := u1x*u2y - u1y*u2x
	if math.Abs(cross) < 1e-9 {
		return c.LineTo(x1, y1)
	}
	dot := min(max(u1x*u2x+u1y*u2y, -1), 1)
	halfAngle := math.Acos(dot) * 0.5
	tanHalf := math.Tan(halfAngle)
	if math.Abs(tanHalf) < 1e-9 {
		return c.LineTo(x1, y1)
	}
	dist := float64(r) / tanHalf
	t1x, t1y := p1x+u1x*dist, p1y+u1y*dist
	t2x, t2y := p1x+u2x*dist, p1y+u2y*dist
	// Unit normal to u1 pointing toward u2.
	nx, ny := -u1y, u1x
	if cross < 0 {
		nx, ny = u1y, -u1x
	}
	cx := t1x + nx*float64(r)
	cy := t1y + ny*float64(r)
	a0 := math.Atan2(t1y-cy, t1x-cx)
	a1 := math.Atan2(t2y-cy, t2x-cx)
	ccw := cross > 0
	c.LineTo(float32(t1x), float32(t1y))
	return c.Arc(float32(cx), float32(cy), r, float32(a0), float32(a1), ccw)
}

// Close closes the current subpath with a line back to its starting point and returns c.
func (c *GraphicsContext) Close() *GraphicsContext {
	if c == nil {
		return nil
	}
	if c.pathCommitted {
		return c
	}
	sub := c.activeSubpath()
	if sub == nil || !sub.hasPen || !c.canAddOps(1) {
		return c
	}
	sub.ops = append(sub.ops, graphicsPathOp{kind: gOpClose})
	sub.penX, sub.penY = sub.subX, sub.subY
	return c
}

// Hole marks subsequent subpaths added before the next Fill or Stroke as cutout
// holes. Hole subpaths are automatically wound opposite to the outer subpath so
// both core.NonZero and core.EvenOdd fill rules carve them out cleanly.
func (c *GraphicsContext) Hole() *GraphicsContext {
	if c == nil {
		return nil
	}
	c.beginShapeEdit()
	c.nextIsHole = true
	return c
}

// Cut carves the pending path out of the most recently committed Fill command as
// one or more opposite-winding holes (matching PixiJS v8 Graphics.cut) and clears
// the pending path. Calling Cut with no pending path or no prior Fill is a no-op.
func (c *GraphicsContext) Cut() *GraphicsContext {
	if c == nil {
		return nil
	}
	if c.pathCommitted || len(c.pending) == 0 || c.lastFillCmd < 0 || c.lastFillCmd >= len(c.cmds) {
		c.pending = c.pending[:0]
		c.pathCommitted = true
		c.pendingSpanValid = false
		c.pendingOpStart = 0
		c.pendingOpLen = 0
		c.nextIsHole = false
		return c
	}
	cmd := &c.cmds[c.lastFillCmd]
	if cmd.isStroke {
		c.pending = c.pending[:0]
		c.pathCommitted = true
		c.pendingSpanValid = false
		c.pendingOpStart = 0
		c.pendingOpLen = 0
		c.nextIsHole = false
		return c
	}
	outerOps := c.ops[cmd.opStart : cmd.opStart+cmd.opLen]
	outerSign := firstSubpathAreaSign(outerOps)
	if outerSign == 0 {
		outerSign = 1
	}

	var holeOps []graphicsPathOp
	for i := range c.pending {
		if len(c.pending[i].ops) == 0 {
			continue
		}
		ops := c.pending[i].ops
		if subpathAreaSign(ops)*outerSign > 0 {
			ops = reverseSubpathOps(ops)
		}
		holeOps = append(holeOps, ops...)
	}
	if len(holeOps) == 0 {
		c.pending = c.pending[:0]
		c.pathCommitted = true
		c.pendingSpanValid = false
		c.pendingOpStart = 0
		c.pendingOpLen = 0
		c.nextIsHole = false
		return c
	}
	if cmd.opStart+cmd.opLen == len(c.ops) {
		if len(c.ops)+len(holeOps) <= maxGraphicsOps {
			c.ops = append(c.ops, holeOps...)
			cmd.opLen += len(holeOps)
		}
	} else if len(c.ops)+cmd.opLen+len(holeOps) <= maxGraphicsOps {
		newStart := len(c.ops)
		c.ops = append(c.ops, c.ops[cmd.opStart:cmd.opStart+cmd.opLen]...)
		c.ops = append(c.ops, holeOps...)
		cmd.opStart = newStart
		cmd.opLen += len(holeOps)
	}
	c.pending = c.pending[:0]
	c.pathCommitted = true
	c.pendingSpanValid = false
	c.pendingOpStart = 0
	c.pendingOpLen = 0
	c.nextIsHole = false
	c.geom.Store(nil)
	return c
}

// Rect adds a closed axis-aligned rectangle subpath at (x, y) with size (w, h).
// Negative widths or heights are normalized so the rectangle always winds clockwise
// in Y-down coordinates. Non-finite or zero-area rectangles are ignored.
func (c *GraphicsContext) Rect(x, y, w, h float32) *GraphicsContext {
	if c == nil || !finite(x) || !finite(y) || !finite(w) || !finite(h) {
		return c
	}
	if w < 0 {
		x += w
		w = -w
	}
	if h < 0 {
		y += h
		h = -h
	}
	if !(w > 0) || !(h > 0) {
		return c
	}
	c.beginShapeEdit()
	if !c.canAddOps(5) {
		return c
	}
	sub := c.startSubpath(x, y)
	sub.ops = append(sub.ops,
		graphicsPathOp{kind: gOpLineTo, x: x + w, y: y},
		graphicsPathOp{kind: gOpLineTo, x: x + w, y: y + h},
		graphicsPathOp{kind: gOpLineTo, x: x, y: y + h},
		graphicsPathOp{kind: gOpClose},
	)
	sub.penX, sub.penY = x, y
	return c
}

// RoundRect adds a closed rounded rectangle subpath at (x, y) of size (w, h)
// with uniform corner radius r.
func (c *GraphicsContext) RoundRect(x, y, w, h, r float32) *GraphicsContext {
	return c.RoundRectCorners(x, y, w, h, r, r, r, r)
}

// RoundRectCorners adds a closed rounded rectangle subpath at (x, y) of size
// (w, h) with per-corner radii (topLeft, topRight, bottomRight, bottomLeft).
// Overlapping corner radii are scaled down proportionally per the HTML Canvas
// roundRect specification.
func (c *GraphicsContext) RoundRectCorners(x, y, w, h, tl, tr, br, bl float32) *GraphicsContext {
	if c == nil || !finite(x) || !finite(y) || !finite(w) || !finite(h) ||
		!finite(tl) || !finite(tr) || !finite(br) || !finite(bl) {
		return c
	}
	if w < 0 {
		x += w
		w = -w
	}
	if h < 0 {
		y += h
		h = -h
	}
	if !(w > 0) || !(h > 0) {
		return c
	}
	tl = max(tl, 0)
	tr = max(tr, 0)
	br = max(br, 0)
	bl = max(bl, 0)
	if tl == 0 && tr == 0 && br == 0 && bl == 0 {
		return c.Rect(x, y, w, h)
	}
	// Scale overlapping corner radii proportionally (CSS/Canvas roundRect rule).
	scale := 1.0
	checkPair := func(sum, side float64) {
		if sum > side && sum > 0 {
			if f := side / sum; f < scale {
				scale = f
			}
		}
	}
	checkPair(float64(tl)+float64(tr), float64(w))
	checkPair(float64(bl)+float64(br), float64(w))
	checkPair(float64(tl)+float64(bl), float64(h))
	checkPair(float64(tr)+float64(br), float64(h))
	if scale < 1 {
		tl = float32(float64(tl) * scale)
		tr = float32(float64(tr) * scale)
		br = float32(float64(br) * scale)
		bl = float32(float64(bl) * scale)
	}
	c.beginShapeEdit()
	if !c.canAddOps(10) {
		return c
	}
	k := float32(bezierCircleKappa)
	sub := c.startSubpath(x+tl, y)
	sub.ops = append(sub.ops, graphicsPathOp{kind: gOpLineTo, x: x + w - tr, y: y})
	if tr > 0 {
		sub.ops = append(sub.ops, graphicsPathOp{
			kind: gOpCubicTo,
			x1:   x + w - tr + tr*k, y1: y,
			x2: x + w, y2: y + tr - tr*k,
			x: x + w, y: y + tr,
		})
	}
	sub.ops = append(sub.ops, graphicsPathOp{kind: gOpLineTo, x: x + w, y: y + h - br})
	if br > 0 {
		sub.ops = append(sub.ops, graphicsPathOp{
			kind: gOpCubicTo,
			x1:   x + w, y1: y + h - br + br*k,
			x2: x + w - br + br*k, y2: y + h,
			x: x + w - br, y: y + h,
		})
	}
	sub.ops = append(sub.ops, graphicsPathOp{kind: gOpLineTo, x: x + bl, y: y + h})
	if bl > 0 {
		sub.ops = append(sub.ops, graphicsPathOp{
			kind: gOpCubicTo,
			x1:   x + bl - bl*k, y1: y + h,
			x2: x, y2: y + h - bl + bl*k,
			x: x, y: y + h - bl,
		})
	}
	sub.ops = append(sub.ops, graphicsPathOp{kind: gOpLineTo, x: x, y: y + tl})
	if tl > 0 {
		sub.ops = append(sub.ops, graphicsPathOp{
			kind: gOpCubicTo,
			x1:   x, y1: y + tl - tl*k,
			x2: x + tl - tl*k, y2: y,
			x: x + tl, y: y,
		})
	}
	sub.ops = append(sub.ops, graphicsPathOp{kind: gOpClose})
	sub.penX, sub.penY = x+tl, y
	return c
}

// Circle adds a closed circular subpath centered at (cx, cy) with radius r.
func (c *GraphicsContext) Circle(cx, cy, r float32) *GraphicsContext {
	if c == nil || !finite(cx) || !finite(cy) || !finite(r) || !(r > 0) {
		return c
	}
	c.beginShapeEdit()
	if !c.canAddOps(3) {
		return c
	}
	sub := c.startSubpath(cx+r, cy)
	sub.ops = append(sub.ops,
		graphicsPathOp{kind: gOpArc, x: cx, y: cy, x1: r, y1: 0, x2: float32(2 * math.Pi), ccw: false},
		graphicsPathOp{kind: gOpClose},
	)
	sub.penX, sub.penY = cx+r, cy
	return c
}

// Ellipse adds a closed elliptical subpath centered at (cx, cy) with horizontal
// radius rx and vertical radius ry.
func (c *GraphicsContext) Ellipse(cx, cy, rx, ry float32) *GraphicsContext {
	if c == nil || !finite(cx) || !finite(cy) || !finite(rx) || !finite(ry) || !(rx > 0) || !(ry > 0) {
		return c
	}
	c.beginShapeEdit()
	if !c.canAddOps(6) {
		return c
	}
	kx := float32(float64(rx) * bezierCircleKappa)
	ky := float32(float64(ry) * bezierCircleKappa)
	sub := c.startSubpath(cx+rx, cy)
	sub.ops = append(sub.ops,
		graphicsPathOp{kind: gOpCubicTo, x1: cx + rx, y1: cy + ky, x2: cx + kx, y2: cy + ry, x: cx, y: cy + ry},
		graphicsPathOp{kind: gOpCubicTo, x1: cx - kx, y1: cy + ry, x2: cx - rx, y2: cy + ky, x: cx - rx, y: cy},
		graphicsPathOp{kind: gOpCubicTo, x1: cx - rx, y1: cy - ky, x2: cx - kx, y2: cy - ry, x: cx, y: cy - ry},
		graphicsPathOp{kind: gOpCubicTo, x1: cx + kx, y1: cy - ry, x2: cx + rx, y2: cy - ky, x: cx + rx, y: cy},
		graphicsPathOp{kind: gOpClose},
	)
	sub.penX, sub.penY = cx+rx, cy
	return c
}

// RegularPoly adds a closed regular polygon subpath centered at (cx, cy) with
// circumradius r, sides vertices (must be >= 3), and clockwise rotation in radians
// (rotation 0 puts the first vertex straight up at -pi/2).
func (c *GraphicsContext) RegularPoly(cx, cy, r float32, sides int, rotation float32) *GraphicsContext {
	if c == nil || sides < 3 || !finite(cx) || !finite(cy) || !finite(r) || !finite(rotation) || !(r > 0) {
		return c
	}
	if sides > 4096 {
		sides = 4096
	}
	c.beginShapeEdit()
	if !c.canAddOps(sides + 1) {
		return c
	}
	step := 2 * math.Pi / float64(sides)
	base := float64(rotation) - math.Pi*0.5
	var sub *graphicsSubpath
	for i := 0; i < sides; i++ {
		sn, cs := math.Sincos(base + step*float64(i))
		px := float32(float64(cx) + float64(r)*cs)
		py := float32(float64(cy) + float64(r)*sn)
		if i == 0 {
			sub = c.startSubpath(px, py)
		} else {
			sub.ops = append(sub.ops, graphicsPathOp{kind: gOpLineTo, x: px, y: py})
		}
	}
	sub.ops = append(sub.ops, graphicsPathOp{kind: gOpClose})
	sub.penX, sub.penY = sub.subX, sub.subY
	return c
}

// Star adds a closed star polygon subpath centered at (cx, cy) alternating
// between outerR and innerR across points spikes (must be >= 2), rotated clockwise
// by rotation radians (rotation 0 puts the first outer point straight up at -pi/2).
func (c *GraphicsContext) Star(cx, cy, outerR, innerR float32, points int, rotation float32) *GraphicsContext {
	if c == nil || points < 2 || !finite(cx) || !finite(cy) || !finite(outerR) || !finite(innerR) || !finite(rotation) || !(outerR > 0) || innerR < 0 {
		return c
	}
	if points > 2048 {
		points = 2048
	}
	total := points * 2
	c.beginShapeEdit()
	if !c.canAddOps(total + 1) {
		return c
	}
	step := math.Pi / float64(points)
	base := float64(rotation) - math.Pi*0.5
	var sub *graphicsSubpath
	for i := 0; i < total; i++ {
		rad := float64(outerR)
		if i%2 == 1 {
			rad = float64(innerR)
		}
		sn, cs := math.Sincos(base + step*float64(i))
		px := float32(float64(cx) + rad*cs)
		py := float32(float64(cy) + rad*sn)
		if i == 0 {
			sub = c.startSubpath(px, py)
		} else {
			sub.ops = append(sub.ops, graphicsPathOp{kind: gOpLineTo, x: px, y: py})
		}
	}
	sub.ops = append(sub.ops, graphicsPathOp{kind: gOpClose})
	sub.penX, sub.penY = sub.subX, sub.subY
	return c
}

// Polygon adds a closed polygon subpath connecting pts (at least 3 finite points).
func (c *GraphicsContext) Polygon(pts []math2d.Vec2) *GraphicsContext {
	if c == nil || len(pts) < 3 {
		return c
	}
	for _, p := range pts {
		if !finite(p.X) || !finite(p.Y) {
			return c
		}
	}
	c.beginShapeEdit()
	if !c.canAddOps(len(pts) + 1) {
		return c
	}
	sub := c.startSubpath(pts[0].X, pts[0].Y)
	for _, p := range pts[1:] {
		sub.ops = append(sub.ops, graphicsPathOp{kind: gOpLineTo, x: p.X, y: p.Y})
	}
	sub.ops = append(sub.ops, graphicsPathOp{kind: gOpClose})
	sub.penX, sub.penY = sub.subX, sub.subY
	return c
}

// Fill commits a solid-color non-zero fill for the current pending path and returns c.
// Calling Stroke immediately afterward strokes the same path before the next shape starts a new path.
func (c *GraphicsContext) Fill(color core.Color) *GraphicsContext {
	return c.FillStyle(GraphicsFill{Color: color, Alpha: 1, Rule: core.NonZero})
}

// FillWithRule commits a solid-color fill using rule (core.NonZero or core.EvenOdd) for the current pending path.
func (c *GraphicsContext) FillWithRule(color core.Color, rule core.FillRule) *GraphicsContext {
	return c.FillStyle(GraphicsFill{Color: color, Alpha: 1, Rule: rule})
}

// FillStyle commits a fill using style (solid color or gradient, alpha, and fill rule)
// for the current pending path and returns c.
func (c *GraphicsContext) FillStyle(style GraphicsFill) *GraphicsContext {
	if c == nil || len(c.pending) == 0 || len(c.cmds) >= maxGraphicsCommands {
		return c
	}
	if !style.visible() {
		c.pathCommitted = true
		c.lastFillCmd = -1
		c.nextIsHole = false
		return c
	}
	start, count := c.commitPendingOps()
	if count == 0 {
		return c
	}
	fillCopy := style
	fillCopy.Gradient = cloneCanvasGradient(style.Gradient)
	c.lastFillCmd = len(c.cmds)
	c.cmds = append(c.cmds, graphicsCmd{
		isStroke: false,
		fill:     fillCopy,
		opStart:  start,
		opLen:    count,
	})
	c.pathCommitted = true
	c.nextIsHole = false
	c.geom.Store(nil)
	return c
}

// Stroke commits a solid-color stroke of width for the current pending path and returns c.
func (c *GraphicsContext) Stroke(color core.Color, width float32) *GraphicsContext {
	return c.StrokeStyle(GraphicsStroke{Color: color, Width: width, Alpha: 1})
}

// StrokeStyle commits a stroke using style (width, color or gradient, cap, join,
// miter limit, dash, and dash offset) for the current pending path and returns c.
func (c *GraphicsContext) StrokeStyle(style GraphicsStroke) *GraphicsContext {
	if c == nil || len(c.pending) == 0 || len(c.cmds) >= maxGraphicsCommands {
		return c
	}
	if !style.visible() {
		c.pathCommitted = true
		c.nextIsHole = false
		return c
	}
	start, count := c.commitPendingOps()
	if count == 0 {
		return c
	}
	strokeCopy := style
	strokeCopy.Gradient = cloneCanvasGradient(style.Gradient)
	strokeCopy.Dash = sanitizeDash(style.Dash)
	if !finite(strokeCopy.DashOffset) {
		strokeCopy.DashOffset = 0
	}
	c.cmds = append(c.cmds, graphicsCmd{
		isStroke:   true,
		stroke:     strokeCopy,
		strokeDash: core.LineDash(strokeCopy.Dash),
		opStart:    start,
		opLen:      count,
	})
	c.pathCommitted = true
	c.nextIsHole = false
	c.geom.Store(nil)
	return c
}

func (c *GraphicsContext) commitPendingOps() (start, count int) {
	if len(c.pending) == 0 {
		return 0, 0
	}
	// If the current unedited pending path was already committed into c.ops
	// (e.g. .Rect(...).Fill(...).Stroke(...)), reuse its exact op span.
	if c.pendingSpanValid {
		return c.pendingOpStart, c.pendingOpLen
	}
	// Determine outer winding sign from the first non-hole subpath (default CW = +1 in Y-down).
	outerSign := 0
	for i := range c.pending {
		if !c.pending[i].isHole && len(c.pending[i].ops) > 0 {
			outerSign = subpathAreaSign(c.pending[i].ops)
			break
		}
	}
	if outerSign == 0 {
		outerSign = 1
	}

	start = len(c.ops)
	for i := range c.pending {
		sub := &c.pending[i]
		if len(sub.ops) == 0 {
			continue
		}
		ops := sub.ops
		if sub.isHole && subpathAreaSign(ops)*outerSign > 0 {
			ops = reverseSubpathOps(ops)
		}
		if len(c.ops)+len(ops) > maxGraphicsOps {
			break
		}
		c.ops = append(c.ops, ops...)
	}
	count = len(c.ops) - start
	if count > 0 {
		c.pendingSpanValid = true
		c.pendingOpStart = start
		c.pendingOpLen = count
	}
	return start, count
}

// Bounds returns the local-space axis-aligned bounding rectangle of all committed
// fill and stroke commands in c, including flattened Bezier curves, arcs, and
// stroke half-widths / caps / miters. Returns the zero Rect when c is empty.
func (c *GraphicsContext) Bounds() math2d.Rect {
	if c == nil || len(c.cmds) == 0 {
		return math2d.Rect{}
	}
	cache := c.ensureGeom()
	if !cache.hasBounds {
		return math2d.Rect{}
	}
	return cache.bounds
}

// Contains reports whether local-space point p lies inside any filled shape
// (respecting core.NonZero / core.EvenOdd fill rules and cutout holes) or within
// any stroked outline (respecting stroke width, caps, joins, miter limit, and dashes).
func (c *GraphicsContext) Contains(p math2d.Vec2) bool {
	if c == nil || len(c.cmds) == 0 || !finite(p.X) || !finite(p.Y) {
		return false
	}
	cache := c.ensureGeom()
	if !cache.hasBounds || !rectContainsPoint(cache.bounds, p) {
		return false
	}
	for i := range c.cmds {
		cg := &cache.cmds[i]
		if !cg.valid || !rectContainsPoint(cg.bounds, p) {
			continue
		}
		cmd := &c.cmds[i]
		if !cmd.isStroke {
			if pointInFilledSubpaths(p, cg.subs, cmd.fill.Rule) {
				return true
			}
		} else {
			if pointInStrokedSubpaths(p, cg.strokeSubs, cmd.stroke) {
				return true
			}
		}
	}
	return false
}

func (c *GraphicsContext) ensureGeom() *graphicsGeomCache {
	if cache := c.geom.Load(); cache != nil {
		return cache
	}
	cache := buildGraphicsGeomCache(c.cmds, c.ops)
	c.geom.Store(cache)
	return cache
}

// Graphics is a transformed, styled 2D vector instance referencing a shareable
// GraphicsContext. Multiple Graphics instances may share one GraphicsContext with
// independent transforms, Alpha, Tint, Blend, and Mask without copying path geometry.
//
// Its zero value draws nothing (ScaleX, ScaleY, and Alpha are 0). Start with
// NewGraphics or NewGraphicsWithContext for unit scale and full opacity.
type Graphics struct {
	// Context holds the retained vector commands drawn by this instance.
	Context *GraphicsContext
	// X and Y place the graphics' origin in drawing coordinates.
	X, Y float32
	// OriginX and OriginY are the local pivot point placed at (X, Y) about which
	// Rotation, Scale, and Skew apply.
	OriginX, OriginY float32
	// Rotation turns the graphics clockwise in radians about its origin.
	Rotation float32
	// ScaleX and ScaleY scale the graphics about its origin; negative values mirror, 0 draws nothing.
	ScaleX, ScaleY float32
	// SkewX and SkewY apply horizontal and vertical shear angles in radians about the origin.
	SkewX, SkewY float32
	// Alpha is the instance opacity in [0, 1]; <= 0 draws nothing.
	Alpha float32
	// Tint multiplies fill and stroke sRGB and alpha channels before compositing.
	// Zero and opaque white leave colors unchanged; any other tint with alpha 0 draws nothing.
	Tint core.Color
	// Blend selects how the graphics composites with existing pixels; zero is CompositeSourceOver.
	Blend core.CompositeOp
	// Mask, if set, clips the graphics to a shape in drawing coordinates before drawing.
	Mask *Mask
	// Z orders graphics alongside Sprite values.
	Z int
}

// NewGraphics returns a Graphics with a fresh GraphicsContext at unit scale and full opacity.
func NewGraphics() *Graphics {
	return NewGraphicsWithContext(NewGraphicsContext())
}

// NewGraphicsWithContext returns a Graphics referencing shared ctx at unit scale and full opacity.
func NewGraphicsWithContext(ctx *GraphicsContext) *Graphics {
	return &Graphics{
		Context: ctx,
		ScaleX:  1,
		ScaleY:  1,
		Alpha:   1,
	}
}

// SetContext attaches ctx to g and returns g.
func (g *Graphics) SetContext(ctx *GraphicsContext) *Graphics {
	if g == nil {
		return nil
	}
	g.Context = ctx
	return g
}

func (g *Graphics) ensureContext() *GraphicsContext {
	if g.Context == nil {
		g.Context = NewGraphicsContext()
	}
	return g.Context
}

// Pos returns g's position (X, Y) in drawing coordinates.
func (g *Graphics) Pos() math2d.Vec2 {
	if g == nil {
		return math2d.Vec2{}
	}
	return math2d.Vec2{X: g.X, Y: g.Y}
}

// Origin returns g's local pivot (OriginX, OriginY).
func (g *Graphics) Origin() math2d.Vec2 {
	if g == nil {
		return math2d.Vec2{}
	}
	return math2d.Vec2{X: g.OriginX, Y: g.OriginY}
}

// Scale returns g's scale (ScaleX, ScaleY).
func (g *Graphics) Scale() math2d.Vec2 {
	if g == nil {
		return math2d.Vec2{}
	}
	return math2d.Vec2{X: g.ScaleX, Y: g.ScaleY}
}

// Transform returns the 2D affine matrix mapping local GraphicsContext coordinates
// to drawing coordinates.
func (g *Graphics) Transform() math2d.Affine {
	if g == nil {
		return math2d.Identity()
	}
	if g.Rotation == 0 && g.SkewX == 0 && g.SkewY == 0 {
		if g.OriginX == 0 && g.OriginY == 0 {
			return math2d.Affine{A: g.ScaleX, D: g.ScaleY, Tx: g.X, Ty: g.Y}
		}
		return math2d.Affine{
			A:  g.ScaleX,
			D:  g.ScaleY,
			Tx: g.ScaleX*(-g.OriginX) + g.X,
			Ty: g.ScaleY*(-g.OriginY) + g.Y,
		}
	}
	if g.SkewX == 0 && g.SkewY == 0 {
		sn, cs := math.Sincos(float64(g.Rotation))
		a := float32(cs * float64(g.ScaleX))
		b := float32(sn * float64(g.ScaleX))
		c := float32(-sn * float64(g.ScaleY))
		d := float32(cs * float64(g.ScaleY))
		return math2d.Affine{
			A:  a,
			B:  b,
			C:  c,
			D:  d,
			Tx: a*(-g.OriginX) + c*(-g.OriginY) + g.X,
			Ty: b*(-g.OriginX) + d*(-g.OriginY) + g.Y,
		}
	}
	sn, cs := math.Sincos(float64(g.Rotation))
	tx := math.Tan(float64(g.SkewX))
	ty := math.Tan(float64(g.SkewY))
	// Rotate * [1 tx; ty 1] * Scale(ScaleX, ScaleY)
	r00 := cs + (-sn)*ty
	r10 := sn + cs*ty
	r01 := cs*tx + (-sn)
	r11 := sn*tx + cs
	a := float32(r00 * float64(g.ScaleX))
	b := float32(r10 * float64(g.ScaleX))
	c := float32(r01 * float64(g.ScaleY))
	d := float32(r11 * float64(g.ScaleY))
	return math2d.Affine{
		A:  a,
		B:  b,
		C:  c,
		D:  d,
		Tx: a*(-g.OriginX) + c*(-g.OriginY) + g.X,
		Ty: b*(-g.OriginX) + d*(-g.OriginY) + g.Y,
	}
}

func (g *Graphics) transformFinite() bool {
	if !finite(g.X) || !finite(g.Y) || !finite(g.OriginX) || !finite(g.OriginY) ||
		!finite(g.Rotation) || !finite(g.ScaleX) || !finite(g.ScaleY) ||
		!finite(g.SkewX) || !finite(g.SkewY) {
		return false
	}
	m := g.Transform()
	return finite(m.A) && finite(m.B) && finite(m.C) && finite(m.D) && finite(m.Tx) && finite(m.Ty)
}

func (g *Graphics) hidden() bool {
	if g == nil || g.Context == nil || len(g.Context.cmds) == 0 {
		return true
	}
	if !(g.Alpha > 0) || !finite(g.Alpha) || g.ScaleX == 0 || g.ScaleY == 0 {
		return true
	}
	if !g.transformFinite() {
		return true
	}
	if g.Tint != 0 && g.Tint != untinted && g.Tint&0xff == 0 {
		return true
	}
	if g.Mask != nil && g.Mask.state() == maskEmpty {
		return true
	}
	return false
}

// Clear clears g's Context (if non-nil) and returns g.
func (g *Graphics) Clear() *Graphics {
	if g == nil {
		return nil
	}
	if g.Context != nil {
		g.Context.Clear()
	}
	return g
}

// Clone returns an independent deep copy of g, cloning its Context and Mask.
// To share one GraphicsContext across multiple Graphics instances without copying
// geometry, use NewGraphicsWithContext instead.
func (g *Graphics) Clone() *Graphics {
	if g == nil {
		return nil
	}
	out := *g
	if g.Context != nil {
		out.Context = g.Context.Clone()
	}
	if g.Mask != nil {
		m := *g.Mask
		if len(m.points) > 0 {
			m.points = slices.Clone(m.points)
		}
		out.Mask = &m
	}
	return &out
}

// Rect appends an axis-aligned rectangle subpath to g's context.
func (g *Graphics) Rect(x, y, w, h float32) *Graphics {
	if g != nil {
		g.ensureContext().Rect(x, y, w, h)
	}
	return g
}

// RoundRect appends a rounded rectangle subpath with uniform corner radius r to g's context.
func (g *Graphics) RoundRect(x, y, w, h, r float32) *Graphics {
	if g != nil {
		g.ensureContext().RoundRect(x, y, w, h, r)
	}
	return g
}

// RoundRectCorners appends a rounded rectangle subpath with per-corner radii to g's context.
func (g *Graphics) RoundRectCorners(x, y, w, h, tl, tr, br, bl float32) *Graphics {
	if g != nil {
		g.ensureContext().RoundRectCorners(x, y, w, h, tl, tr, br, bl)
	}
	return g
}

// Circle appends a circle subpath centered at (cx, cy) with radius r to g's context.
func (g *Graphics) Circle(cx, cy, r float32) *Graphics {
	if g != nil {
		g.ensureContext().Circle(cx, cy, r)
	}
	return g
}

// Ellipse appends an axis-aligned ellipse subpath centered at (cx, cy) to g's context.
func (g *Graphics) Ellipse(cx, cy, rx, ry float32) *Graphics {
	if g != nil {
		g.ensureContext().Ellipse(cx, cy, rx, ry)
	}
	return g
}

// RegularPoly appends a regular polygon subpath to g's context.
func (g *Graphics) RegularPoly(cx, cy, r float32, sides int, rotation float32) *Graphics {
	if g != nil {
		g.ensureContext().RegularPoly(cx, cy, r, sides, rotation)
	}
	return g
}

// Star appends a star polygon subpath to g's context.
func (g *Graphics) Star(cx, cy, outerR, innerR float32, points int, rotation float32) *Graphics {
	if g != nil {
		g.ensureContext().Star(cx, cy, outerR, innerR, points, rotation)
	}
	return g
}

// Polygon appends a closed polygon subpath from pts to g's context.
func (g *Graphics) Polygon(pts []math2d.Vec2) *Graphics {
	if g != nil {
		g.ensureContext().Polygon(pts)
	}
	return g
}

// MoveTo starts a new subpath at (x, y) in g's context.
func (g *Graphics) MoveTo(x, y float32) *Graphics {
	if g != nil {
		g.ensureContext().MoveTo(x, y)
	}
	return g
}

// LineTo appends a straight line segment to (x, y) in g's context.
func (g *Graphics) LineTo(x, y float32) *Graphics {
	if g != nil {
		g.ensureContext().LineTo(x, y)
	}
	return g
}

// QuadTo appends a quadratic Bezier curve to (x, y) through control point (cx, cy) in g's context.
func (g *Graphics) QuadTo(cx, cy, x, y float32) *Graphics {
	if g != nil {
		g.ensureContext().QuadTo(cx, cy, x, y)
	}
	return g
}

// CubicTo appends a cubic Bezier curve to (x, y) in g's context.
func (g *Graphics) CubicTo(c1x, c1y, c2x, c2y, x, y float32) *Graphics {
	if g != nil {
		g.ensureContext().CubicTo(c1x, c1y, c2x, c2y, x, y)
	}
	return g
}

// Arc appends a circular arc segment to g's context.
func (g *Graphics) Arc(cx, cy, r, startAngle, endAngle float32, ccw bool) *Graphics {
	if g != nil {
		g.ensureContext().Arc(cx, cy, r, startAngle, endAngle, ccw)
	}
	return g
}

// ArcTo appends a tangent circular arc toward (x1, y1) and (x2, y2) with radius r in g's context.
func (g *Graphics) ArcTo(x1, y1, x2, y2, r float32) *Graphics {
	if g != nil {
		g.ensureContext().ArcTo(x1, y1, x2, y2, r)
	}
	return g
}

// Close closes the active subpath in g's context.
func (g *Graphics) Close() *Graphics {
	if g != nil {
		g.ensureContext().Close()
	}
	return g
}

// Hole marks subsequent subpaths in the current pending path as opposite-winding cutout holes.
func (g *Graphics) Hole() *Graphics {
	if g != nil {
		g.ensureContext().Hole()
	}
	return g
}

// Cut carves the pending subpaths as opposite-winding holes out of the most recent fill in g's context.
func (g *Graphics) Cut() *Graphics {
	if g != nil {
		g.ensureContext().Cut()
	}
	return g
}

// SVGPath parses SVG path data d and appends its subpaths to g's context.
func (g *Graphics) SVGPath(d string) error {
	if g == nil {
		return nil
	}
	return g.ensureContext().SVGPath(d)
}

// Fill fills the pending path in g's context with solid color using the non-zero winding rule.
func (g *Graphics) Fill(color core.Color) *Graphics {
	if g != nil {
		g.ensureContext().Fill(color)
	}
	return g
}

// FillWithRule fills the pending path in g's context with solid color using rule.
func (g *Graphics) FillWithRule(color core.Color, rule core.FillRule) *Graphics {
	if g != nil {
		g.ensureContext().FillWithRule(color, rule)
	}
	return g
}

// FillStyle fills the pending path in g's context with style.
func (g *Graphics) FillStyle(style GraphicsFill) *Graphics {
	if g != nil {
		g.ensureContext().FillStyle(style)
	}
	return g
}

// Stroke strokes the pending path in g's context with solid color and width.
func (g *Graphics) Stroke(color core.Color, width float32) *Graphics {
	if g != nil {
		g.ensureContext().Stroke(color, width)
	}
	return g
}

// StrokeStyle strokes the pending path in g's context with style.
func (g *Graphics) StrokeStyle(style GraphicsStroke) *Graphics {
	if g != nil {
		g.ensureContext().StrokeStyle(style)
	}
	return g
}

// Draw replays g's retained vector commands into d with g's transform, Alpha,
// Tint, Blend, and Mask, leaving d's state restored afterward.
func (g *Graphics) Draw(d *core.Drawing) {
	if d == nil || g.hidden() {
		return
	}
	ctx := g.Context
	m := g.Transform()
	baseAlpha := clamp01f32(g.Alpha)
	tint := g.Tint
	if tint == untinted {
		tint = 0
	}

	d.Save()
	if g.Mask != nil && g.Mask.state() == maskActive {
		g.Mask.clip(d)
	}
	if g.Blend != core.CompositeSourceOver {
		d.SetComposite(g.Blend)
	}
	if m.A != 1 || m.B != 0 || m.C != 0 || m.D != 1 || m.Tx != 0 || m.Ty != 0 {
		if m.A == 1 && m.B == 0 && m.C == 0 && m.D == 1 {
			d.Translate(m.Tx, m.Ty)
		} else {
			d.Transform(m.A, m.B, m.C, m.D, m.Tx, m.Ty)
		}
	}

	alphaApplied := false
	curAlpha := float32(1)
	dashCleared := false

	for i := range ctx.cmds {
		cmd := &ctx.cmds[i]
		if cmd.opLen <= 0 {
			continue
		}
		var cmdAlpha float32
		if !cmd.isStroke {
			cmdAlpha = cmd.fill.effectiveAlpha()
		} else {
			cmdAlpha = cmd.stroke.effectiveAlpha()
		}
		effAlpha := baseAlpha * cmdAlpha
		if !(effAlpha > 0) {
			continue
		}
		if effAlpha < 1 || alphaApplied {
			if effAlpha != curAlpha || !alphaApplied {
				d.SetAlpha(effAlpha)
				curAlpha = effAlpha
				alphaApplied = true
			}
		}

		d.BeginPath()
		ops := ctx.ops[cmd.opStart : cmd.opStart+cmd.opLen]
		for j := range ops {
			op := &ops[j]
			switch op.kind {
			case gOpMoveTo:
				d.MoveTo(op.x, op.y)
			case gOpLineTo:
				d.LineTo(op.x, op.y)
			case gOpQuadTo:
				d.QuadTo(op.x1, op.y1, op.x, op.y)
			case gOpCubicTo:
				d.CubicTo(op.x1, op.y1, op.x2, op.y2, op.x, op.y)
			case gOpArc:
				d.Arc(op.x, op.y, op.x1, op.y1, op.x2, op.ccw)
			case gOpClose:
				d.ClosePath()
			}
		}

		if !cmd.isStroke {
			if cmd.fill.Gradient != nil {
				d.SetFillGradient(tintGraphicsGradient(cmd.fill.Gradient, tint))
			} else {
				d.SetFillColor(tintGraphicsColor(cmd.fill.Color, tint))
			}
			if cmd.fill.Rule == core.EvenOdd {
				d.FillEvenOdd()
			} else {
				d.Fill()
			}
		} else {
			if cmd.stroke.Gradient != nil {
				d.SetStrokeGradient(tintGraphicsGradient(cmd.stroke.Gradient, tint))
			} else {
				d.SetStrokeColor(tintGraphicsColor(cmd.stroke.Color, tint))
			}
			d.SetLineWidth(cmd.stroke.Width)
			d.SetLineCap(cmd.stroke.Cap)
			d.SetLineJoin(cmd.stroke.Join)
			d.SetMiterLimit(cmd.stroke.effectiveMiterLimit())
			if len(cmd.stroke.Dash) > 0 {
				d.Ops = append(d.Ops, core.DrawOp{Kind: core.DrawLineDash, Dash: &cmd.strokeDash})
				d.SetLineDashOffset(cmd.stroke.DashOffset)
				dashCleared = false
			} else if !dashCleared {
				d.Ops = append(d.Ops, core.DrawOp{Kind: core.DrawLineDash, Dash: &emptyGraphicsLineDash})
				d.SetLineDashOffset(0)
				dashCleared = true
			}
			d.Stroke()
		}
	}
	d.Restore()
}

// Bounds returns the world/drawing-space axis-aligned bounding rectangle of g,
// accounting for curves, stroke widths/caps/miters, and g's transform.
// Returns the zero Rect when g is empty, has zero scale, or has a non-finite transform.
func (g *Graphics) Bounds() math2d.Rect {
	if g == nil || g.Context == nil || len(g.Context.cmds) == 0 || g.ScaleX == 0 || g.ScaleY == 0 || !g.transformFinite() {
		return math2d.Rect{}
	}
	cache := g.Context.ensureGeom()
	if !cache.hasBounds {
		return math2d.Rect{}
	}
	m := g.Transform()
	// Fast path: axis-aligned scale/translate preserves exact AABB directly.
	if m.B == 0 && m.C == 0 {
		return m.TransformRect(cache.bounds)
	}
	// General affine transform (rotated/skewed): compute tight AABB over flattened vertices and stroke envelopes.
	var bb boundsBuilder
	for i := range g.Context.cmds {
		cg := &cache.cmds[i]
		if !cg.valid {
			continue
		}
		cmd := &g.Context.cmds[i]
		if !cmd.isStroke {
			for _, sub := range cg.subs {
				for _, pt := range sub.pts {
					bb.addVec(m.TransformPoint(pt))
				}
			}
		} else {
			addStrokedBoundsTransformed(&bb, cg.strokeSubs, cmd.stroke, m)
		}
	}
	return bb.rect()
}

// Contains reports whether drawing-space point p hits any filled shape or stroked
// outline of g, respecting g's transform, holes, fill rules, stroke styles, and Mask.
func (g *Graphics) Contains(p math2d.Vec2) bool {
	if g.hidden() || !finite(p.X) || !finite(p.Y) {
		return false
	}
	if g.Mask != nil && !maskContainsPoint(*g.Mask, p) {
		return false
	}
	inv, ok := g.Transform().Invert()
	if !ok {
		return false
	}
	local := inv.TransformPoint(p)
	if !finite(local.X) || !finite(local.Y) {
		return false
	}
	return g.Context.Contains(local)
}

// --- Geometry, flattening, winding, bounds, and hit-testing helpers ---

type boundsBuilder struct {
	minX, minY, maxX, maxY float64
	has                    bool
}

func (b *boundsBuilder) add(x, y float64) {
	if math.IsNaN(x) || math.IsNaN(y) || math.IsInf(x, 0) || math.IsInf(y, 0) {
		return
	}
	if !b.has {
		b.minX, b.maxX = x, x
		b.minY, b.maxY = y, y
		b.has = true
		return
	}
	if x < b.minX {
		b.minX = x
	}
	if x > b.maxX {
		b.maxX = x
	}
	if y < b.minY {
		b.minY = y
	}
	if y > b.maxY {
		b.maxY = y
	}
}

func (b *boundsBuilder) addVec(v math2d.Vec2) {
	b.add(float64(v.X), float64(v.Y))
}

func (b *boundsBuilder) addRect(r math2d.Rect) {
	if !finite(r.X) || !finite(r.Y) || !finite(r.W) || !finite(r.H) {
		return
	}
	b.add(float64(r.X), float64(r.Y))
	b.add(float64(r.X)+float64(r.W), float64(r.Y)+float64(r.H))
}

func (b *boundsBuilder) rect() math2d.Rect {
	if !b.has {
		return math2d.Rect{}
	}
	return math2d.Rect{
		X: float32(b.minX),
		Y: float32(b.minY),
		W: float32(b.maxX - b.minX),
		H: float32(b.maxY - b.minY),
	}
}

func rectContainsPoint(r math2d.Rect, p math2d.Vec2) bool {
	return p.X >= r.X && p.X <= r.X+r.W && p.Y >= r.Y && p.Y <= r.Y+r.H
}

func buildGraphicsGeomCache(cmds []graphicsCmd, ops []graphicsPathOp) *graphicsGeomCache {
	cache := &graphicsGeomCache{
		cmds: make([]graphicsCmdGeom, len(cmds)),
	}
	var total boundsBuilder
	for i := range cmds {
		cmd := &cmds[i]
		if cmd.opLen <= 0 {
			continue
		}
		subs := flattenPathOps(ops[cmd.opStart : cmd.opStart+cmd.opLen])
		if len(subs) == 0 {
			continue
		}
		var cb boundsBuilder
		var strokeSubs []graphicsFlatSubpath
		if !cmd.isStroke {
			for _, sub := range subs {
				for _, pt := range sub.pts {
					cb.addVec(pt)
				}
			}
		} else {
			if len(cmd.stroke.Dash) > 0 {
				strokeSubs = cleanStrokeSubpaths(applyDashToSubpaths(subs, cmd.stroke.Dash, cmd.stroke.DashOffset))
			} else {
				strokeSubs = cleanStrokeSubpaths(subs)
			}
			addStrokedBoundsTransformed(&cb, strokeSubs, cmd.stroke, math2d.Identity())
		}
		if cb.has {
			r := cb.rect()
			cache.cmds[i] = graphicsCmdGeom{
				bounds:     r,
				valid:      true,
				subs:       subs,
				strokeSubs: strokeSubs,
			}
			total.addRect(r)
		}
	}
	if total.has {
		cache.bounds = total.rect()
		cache.hasBounds = true
	}
	return cache
}

func flattenPathOps(ops []graphicsPathOp) []graphicsFlatSubpath {
	var subs []graphicsFlatSubpath
	var cur []math2d.Vec2
	var penX, penY, subX, subY float64
	hasPen := false

	flush := func(closed bool) {
		if len(cur) > 0 {
			subs = append(subs, graphicsFlatSubpath{pts: cur, closed: closed})
			cur = nil
		}
	}

	for i := range ops {
		op := &ops[i]
		switch op.kind {
		case gOpMoveTo:
			flush(false)
			penX, penY = float64(op.x), float64(op.y)
			subX, subY = penX, penY
			hasPen = true
			cur = []math2d.Vec2{{X: op.x, Y: op.y}}
		case gOpLineTo:
			nx, ny := float64(op.x), float64(op.y)
			if !hasPen {
				subX, subY = nx, ny
				hasPen = true
				cur = []math2d.Vec2{{X: op.x, Y: op.y}}
			} else {
				if len(cur) == 0 {
					subX, subY = penX, penY
					cur = []math2d.Vec2{{X: float32(penX), Y: float32(penY)}}
				}
				if nx != penX || ny != penY {
					cur = append(cur, math2d.Vec2{X: op.x, Y: op.y})
				}
			}
			penX, penY = nx, ny
		case gOpQuadTo:
			c1x, c1y := float64(op.x1), float64(op.y1)
			ex, ey := float64(op.x), float64(op.y)
			if !hasPen {
				penX, penY = c1x, c1y
				subX, subY = c1x, c1y
				hasPen = true
				cur = []math2d.Vec2{{X: op.x1, Y: op.y1}}
			} else if len(cur) == 0 {
				subX, subY = penX, penY
				cur = []math2d.Vec2{{X: float32(penX), Y: float32(penY)}}
			}
			cur = flattenQuad(cur, penX, penY, c1x, c1y, ex, ey, 0)
			penX, penY = ex, ey
		case gOpCubicTo:
			c1x, c1y := float64(op.x1), float64(op.y1)
			c2x, c2y := float64(op.x2), float64(op.y2)
			ex, ey := float64(op.x), float64(op.y)
			if !hasPen {
				penX, penY = c1x, c1y
				subX, subY = c1x, c1y
				hasPen = true
				cur = []math2d.Vec2{{X: op.x1, Y: op.y1}}
			} else if len(cur) == 0 {
				subX, subY = penX, penY
				cur = []math2d.Vec2{{X: float32(penX), Y: float32(penY)}}
			}
			cur = flattenCubic(cur, penX, penY, c1x, c1y, c2x, c2y, ex, ey, 0)
			penX, penY = ex, ey
		case gOpArc:
			r := float64(op.x1)
			if !(r > 0) {
				continue
			}
			cx, cy := float64(op.x), float64(op.y)
			a0, sweep := normalizeArcSweep(float64(op.y1), float64(op.x2), op.ccw)
			// Choose angular steps so chord sagitta <= 0.15 pt (capped cleanly).
			steps := 16
			if r > 0.15 {
				maxDelta := 2 * math.Acos(max(-1.0, 1.0-0.15/r))
				if maxDelta > 1e-4 {
					steps = max(steps, int(math.Ceil(math.Abs(sweep)/maxDelta)))
				}
			}
			if steps > 256 {
				steps = 256
			}
			for s := 0; s <= steps; s++ {
				ang := a0 + sweep*float64(s)/float64(steps)
				sn, cs := math.Sincos(ang)
				px, py := cx+r*cs, cy+r*sn
				if s == 0 {
					if !hasPen {
						subX, subY = px, py
						hasPen = true
						cur = []math2d.Vec2{{X: float32(px), Y: float32(py)}}
					} else {
						if len(cur) == 0 {
							subX, subY = penX, penY
							cur = []math2d.Vec2{{X: float32(penX), Y: float32(penY)}}
						}
						if math.Abs(px-penX) > 1e-7 || math.Abs(py-penY) > 1e-7 {
							cur = append(cur, math2d.Vec2{X: float32(px), Y: float32(py)})
						}
					}
				} else if len(cur) == 0 || math.Abs(px-penX) > 1e-7 || math.Abs(py-penY) > 1e-7 {
					cur = append(cur, math2d.Vec2{X: float32(px), Y: float32(py)})
				}
				penX, penY = px, py
			}
		case gOpClose:
			if hasPen {
				flush(true)
				penX, penY = subX, subY
			}
		}
	}
	flush(false)
	return subs
}

func normalizeArcSweep(a0, a1 float64, ccw bool) (float64, float64) {
	sweep := a1 - a0
	if ccw {
		if sweep > 0 {
			sweep -= 2 * math.Pi * math.Ceil(sweep/(2*math.Pi))
		}
		if sweep < -2*math.Pi {
			sweep = -2 * math.Pi
		}
	} else {
		if sweep < 0 {
			sweep += 2 * math.Pi * math.Ceil(-sweep/(2*math.Pi))
		}
		if sweep > 2*math.Pi {
			sweep = 2 * math.Pi
		}
	}
	return a0, sweep
}

func flattenQuad(dst []math2d.Vec2, x0, y0, x1, y1, x2, y2 float64, depth int) []math2d.Vec2 {
	// Distance of control point x1,y1 from chord midpoint (x0+x2)/2.
	mx := 0.5*(x0+x2) - x1
	my := 0.5*(y0+y2) - y1
	// Maximum deviation of a quadratic Bezier from its chord is 0.5 * |mid - ctrl|.
	if depth >= maxGraphicsFlattenDepth || 0.25*(mx*mx+my*my) <= graphicsFlattenTolSq {
		return append(dst, math2d.Vec2{X: float32(x2), Y: float32(y2)})
	}
	q0x, q0y := 0.5*(x0+x1), 0.5*(y0+y1)
	q1x, q1y := 0.5*(x1+x2), 0.5*(y1+y2)
	rx, ry := 0.5*(q0x+q1x), 0.5*(q0y+q1y)
	dst = flattenQuad(dst, x0, y0, q0x, q0y, rx, ry, depth+1)
	return flattenQuad(dst, rx, ry, q1x, q1y, x2, y2, depth+1)
}

func flattenCubic(dst []math2d.Vec2, x0, y0, x1, y1, x2, y2, x3, y3 float64, depth int) []math2d.Vec2 {
	// Wang / de Casteljau flatness bound: max distance of control points to chord endpoints.
	ux := 3*x1 - 2*x0 - x3
	uy := 3*y1 - 2*y0 - y3
	vx := 3*x2 - 2*x3 - x0
	vy := 3*y2 - 2*y3 - y0
	errSq := max(ux*ux, vx*vx) + max(uy*uy, vy*vy)
	if depth >= maxGraphicsFlattenDepth || errSq <= 16*graphicsFlattenTolSq {
		return append(dst, math2d.Vec2{X: float32(x3), Y: float32(y3)})
	}
	x01, y01 := 0.5*(x0+x1), 0.5*(y0+y1)
	x12, y12 := 0.5*(x1+x2), 0.5*(y1+y2)
	x23, y23 := 0.5*(x2+x3), 0.5*(y2+y3)
	x012, y012 := 0.5*(x01+x12), 0.5*(y01+y12)
	x123, y123 := 0.5*(x12+x23), 0.5*(y12+y23)
	x0123, y0123 := 0.5*(x012+x123), 0.5*(y012+y123)
	dst = flattenCubic(dst, x0, y0, x01, y01, x012, y012, x0123, y0123, depth+1)
	return flattenCubic(dst, x0123, y0123, x123, y123, x23, y23, x3, y3, depth+1)
}

func firstSubpathAreaSign(ops []graphicsPathOp) int {
	subs := flattenPathOps(ops)
	for _, sub := range subs {
		if s := flatSubpathAreaSign(sub.pts); s != 0 {
			return s
		}
	}
	return 0
}

func subpathAreaSign(ops []graphicsPathOp) int {
	subs := flattenPathOps(ops)
	var area float64
	for _, sub := range subs {
		area += flatSubpathSignedArea2(sub.pts)
	}
	if area > 1e-9 {
		return 1
	}
	if area < -1e-9 {
		return -1
	}
	return 0
}

func flatSubpathAreaSign(pts []math2d.Vec2) int {
	area := flatSubpathSignedArea2(pts)
	if area > 1e-9 {
		return 1
	}
	if area < -1e-9 {
		return -1
	}
	return 0
}

func flatSubpathSignedArea2(pts []math2d.Vec2) float64 {
	n := len(pts)
	if n < 3 {
		return 0
	}
	var sum float64
	for i := 0; i < n; i++ {
		a := pts[i]
		b := pts[(i+1)%n]
		sum += float64(a.X)*float64(b.Y) - float64(b.X)*float64(a.Y)
	}
	return sum
}

// reverseSubpathOps reverses a single subpath's exact vector operations
// (MoveTo, LineTo, QuadTo, CubicTo, Arc, Close) so its winding flips without
// approximating curves.
func reverseSubpathOps(ops []graphicsPathOp) []graphicsPathOp {
	if len(ops) <= 1 {
		return slices.Clone(ops)
	}
	type seg struct {
		op         graphicsPathOp
		startX     float32
		startY     float32
		endX, endY float32
	}
	var segs []seg
	var penX, penY, subX, subY float32
	hasStart := false
	closed := false
	for i := range ops {
		op := ops[i]
		switch op.kind {
		case gOpMoveTo:
			penX, penY = op.x, op.y
			subX, subY = op.x, op.y
			hasStart = true
		case gOpLineTo, gOpQuadTo, gOpCubicTo:
			if !hasStart {
				penX, penY = op.x, op.y
				subX, subY = op.x, op.y
				hasStart = true
				continue
			}
			segs = append(segs, seg{op: op, startX: penX, startY: penY, endX: op.x, endY: op.y})
			penX, penY = op.x, op.y
		case gOpArc:
			if !(op.x1 > 0) {
				continue
			}
			a0, sweep := normalizeArcSweep(float64(op.y1), float64(op.x2), op.ccw)
			a1 := a0 + sweep
			s0, c0 := math.Sincos(a0)
			ax0 := float32(float64(op.x) + float64(op.x1)*c0)
			ay0 := float32(float64(op.y) + float64(op.x1)*s0)
			s1, c1 := math.Sincos(a1)
			ax1 := float32(float64(op.x) + float64(op.x1)*c1)
			ay1 := float32(float64(op.y) + float64(op.x1)*s1)
			if hasStart && (math.Abs(float64(ax0-penX)) > 1e-5 || math.Abs(float64(ay0-penY)) > 1e-5) {
				segs = append(segs, seg{
					op:     graphicsPathOp{kind: gOpLineTo, x: ax0, y: ay0},
					startX: penX, startY: penY, endX: ax0, endY: ay0,
				})
			} else if !hasStart {
				subX, subY = ax0, ay0
				hasStart = true
			}
			normOp := op
			normOp.y1 = float32(a0)
			normOp.x2 = float32(a1)
			segs = append(segs, seg{op: normOp, startX: ax0, startY: ay0, endX: ax1, endY: ay1})
			penX, penY = ax1, ay1
		case gOpClose:
			closed = true
			if hasStart && (math.Abs(float64(subX-penX)) > 1e-5 || math.Abs(float64(subY-penY)) > 1e-5) {
				segs = append(segs, seg{
					op:     graphicsPathOp{kind: gOpLineTo, x: subX, y: subY},
					startX: penX, startY: penY, endX: subX, endY: subY,
				})
				penX, penY = subX, subY
			}
		}
	}
	if len(segs) == 0 {
		return slices.Clone(ops)
	}
	out := make([]graphicsPathOp, 0, len(segs)+2)
	last := segs[len(segs)-1]
	out = append(out, graphicsPathOp{kind: gOpMoveTo, x: last.endX, y: last.endY})
	for i := len(segs) - 1; i >= 0; i-- {
		s := segs[i]
		switch s.op.kind {
		case gOpLineTo:
			out = append(out, graphicsPathOp{kind: gOpLineTo, x: s.startX, y: s.startY})
		case gOpQuadTo:
			out = append(out, graphicsPathOp{kind: gOpQuadTo, x1: s.op.x1, y1: s.op.y1, x: s.startX, y: s.startY})
		case gOpCubicTo:
			out = append(out, graphicsPathOp{kind: gOpCubicTo, x1: s.op.x2, y1: s.op.y2, x2: s.op.x1, y2: s.op.y1, x: s.startX, y: s.startY})
		case gOpArc:
			out = append(out, graphicsPathOp{
				kind: gOpArc,
				x:    s.op.x,
				y:    s.op.y,
				x1:   s.op.x1,
				y1:   s.op.x2,
				x2:   s.op.y1,
				ccw:  !s.op.ccw,
			})
		}
	}
	if closed {
		out = append(out, graphicsPathOp{kind: gOpClose})
	}
	return out
}

func pointInFilledSubpaths(p math2d.Vec2, subs []graphicsFlatSubpath, rule core.FillRule) bool {
	px, py := float64(p.X), float64(p.Y)
	if rule == core.EvenOdd {
		inside := false
		for _, sub := range subs {
			pts := sub.pts
			n := len(pts)
			if n < 3 {
				continue
			}
			for i := 0; i < n; i++ {
				a := pts[i]
				b := pts[(i+1)%n]
				ay, by := float64(a.Y), float64(b.Y)
				if (ay > py) != (by > py) {
					ax, bx := float64(a.X), float64(b.X)
					xInt := ax + (py-ay)*(bx-ax)/(by-ay)
					if px < xInt {
						inside = !inside
					}
				}
			}
		}
		return inside
	}
	// NonZero winding number rule.
	winding := 0
	for _, sub := range subs {
		pts := sub.pts
		n := len(pts)
		if n < 3 {
			continue
		}
		for i := 0; i < n; i++ {
			a := pts[i]
			b := pts[(i+1)%n]
			ax, ay := float64(a.X), float64(a.Y)
			bx, by := float64(b.X), float64(b.Y)
			if ay <= py {
				if by > py && (bx-ax)*(py-ay)-(px-ax)*(by-ay) > 0 {
					winding++
				}
			} else {
				if by <= py && (bx-ax)*(py-ay)-(px-ax)*(by-ay) < 0 {
					winding--
				}
			}
		}
	}
	return winding != 0
}

func cleanStrokePolyline(pts []math2d.Vec2, closed bool) []math2d.Vec2 {
	if len(pts) == 0 {
		return nil
	}
	const dupEps2 = 1e-10
	out := make([]math2d.Vec2, 0, len(pts))
	for _, p := range pts {
		if len(out) > 0 {
			dx := float64(p.X) - float64(out[len(out)-1].X)
			dy := float64(p.Y) - float64(out[len(out)-1].Y)
			if dx*dx+dy*dy <= dupEps2 {
				continue
			}
		}
		out = append(out, p)
	}
	if closed && len(out) >= 2 {
		dx := float64(out[0].X) - float64(out[len(out)-1].X)
		dy := float64(out[0].Y) - float64(out[len(out)-1].Y)
		if dx*dx+dy*dy <= dupEps2 {
			out = out[:len(out)-1]
		}
	}
	return out
}

func cleanStrokeSubpaths(subs []graphicsFlatSubpath) []graphicsFlatSubpath {
	if len(subs) == 0 {
		return nil
	}
	out := make([]graphicsFlatSubpath, 0, len(subs))
	for _, sub := range subs {
		pts := cleanStrokePolyline(sub.pts, sub.closed)
		if len(pts) > 0 {
			out = append(out, graphicsFlatSubpath{pts: pts, closed: sub.closed})
		}
	}
	return out
}

func applyDashToSubpaths(subs []graphicsFlatSubpath, dash []float32, offset float32) []graphicsFlatSubpath {
	if len(dash) == 0 {
		return subs
	}
	var period float64
	for _, v := range dash {
		period += float64(v)
	}
	if !(period > 1e-9) {
		return subs
	}
	// Pre-check total dash expansion budget against maxGraphicsOps so tiny dashes
	// on huge paths degrade safely to the solid stroke envelope instead of OOM/hanging.
	var totalLen float64
	for _, sub := range subs {
		n := len(sub.pts)
		if n < 2 {
			continue
		}
		segCount := n - 1
		if sub.closed {
			segCount = n
		}
		for i := 0; i < segCount; i++ {
			p0 := sub.pts[i]
			p1 := sub.pts[(i+1)%n]
			totalLen += math.Hypot(float64(p1.X)-float64(p0.X), float64(p1.Y)-float64(p0.Y))
		}
	}
	estTransitions := (totalLen / period) * float64(len(dash))
	if math.IsNaN(estTransitions) || math.IsInf(estTransitions, 0) || estTransitions > float64(maxGraphicsOps) {
		return subs
	}

	off := math.Mod(float64(offset), period)
	if off < 0 {
		off += period
	}
	startIdx := 0
	startDrawing := true
	remInit := float64(dash[0])
	// Preserve a leading zero-length dash dot at distance 0 (e.g. [0, 10] with offset 0).
	for steps := 0; steps < len(dash) && off > 1e-9 && off >= remInit-1e-9; steps++ {
		off -= remInit
		if off < 0 {
			off = 0
		}
		startIdx = (startIdx + 1) % len(dash)
		startDrawing = !startDrawing
		remInit = float64(dash[startIdx])
	}
	remInit -= off
	if remInit < 0 {
		remInit = 0
	}

	var out []graphicsFlatSubpath
	for _, sub := range subs {
		pts := cleanStrokePolyline(sub.pts, sub.closed)
		n := len(pts)
		if n < 2 {
			continue
		}
		segCount := n - 1
		if sub.closed {
			segCount = n
		}
		dashIdx := startIdx
		drawing := startDrawing
		rem := remInit
		var active []math2d.Vec2
		flush := func() bool {
			if len(active) >= 2 {
				if len(out) >= maxGraphicsOps {
					return false
				}
				out = append(out, graphicsFlatSubpath{pts: active, closed: false})
			}
			active = nil
			return true
		}
		for i := 0; i < segCount; i++ {
			p0 := pts[i]
			p1 := pts[(i+1)%n]
			dx := float64(p1.X) - float64(p0.X)
			dy := float64(p1.Y) - float64(p0.Y)
			segLen := math.Hypot(dx, dy)
			if segLen <= 1e-9 {
				continue
			}
			pos := 0.0
			for pos < segLen-1e-9 {
				step := min(rem, segLen-pos)
				t0 := pos / segLen
				t1 := (pos + step) / segLen
				a := math2d.Vec2{X: float32(float64(p0.X) + dx*t0), Y: float32(float64(p0.Y) + dy*t0)}
				b := math2d.Vec2{X: float32(float64(p0.X) + dx*t1), Y: float32(float64(p0.Y) + dy*t1)}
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
						if !flush() {
							return subs
						}
					}
					dashIdx = (dashIdx + 1) % len(dash)
					rem = float64(dash[dashIdx])
					drawing = !drawing
				}
			}
		}
		if !sub.closed && drawing && rem <= 1e-9 && len(active) == 0 {
			endPt := pts[n-1]
			active = []math2d.Vec2{endPt, endPt}
		}
		if !flush() {
			return subs
		}
	}
	return out
}

func addStrokedBoundsTransformed(bb *boundsBuilder, effectiveSubs []graphicsFlatSubpath, st GraphicsStroke, m math2d.Affine) {
	hw := float64(st.Width) * 0.5
	if !(hw > 0) || math.IsInf(hw, 0) {
		return
	}
	miterLimit := float64(st.effectiveMiterLimit())
	addLocal := func(lx, ly float64) {
		tp := m.TransformPoint(math2d.Vec2{X: float32(lx), Y: float32(ly)})
		bb.addVec(tp)
	}
	// Axis-aligned circle extremes around (cx, cy) with radius r under affine m:
	// transformed half-extents are (r*hypot(a, c), r*hypot(b, d)).
	radX := hw * math.Hypot(float64(m.A), float64(m.C))
	radY := hw * math.Hypot(float64(m.B), float64(m.D))
	addDisc := func(cx, cy float64) {
		tp := m.TransformPoint(math2d.Vec2{X: float32(cx), Y: float32(cy)})
		bb.add(float64(tp.X)-radX, float64(tp.Y)-radY)
		bb.add(float64(tp.X)+radX, float64(tp.Y)+radY)
	}

	for _, sub := range effectiveSubs {
		pts := sub.pts
		n := len(pts)
		if n < 2 {
			if n == 1 && st.Cap == core.CapRound {
				addDisc(float64(pts[0].X), float64(pts[0].Y))
			}
			continue
		}
		segCount := n - 1
		if sub.closed {
			segCount = n
		}
		segDir := func(idx int) (dx, dy, sl float64) {
			a := pts[idx]
			b := pts[(idx+1)%n]
			vx := float64(b.X) - float64(a.X)
			vy := float64(b.Y) - float64(a.Y)
			sl = math.Hypot(vx, vy)
			if sl <= 1e-9 {
				return 1, 0, 0
			}
			return vx / sl, vy / sl, sl
		}
		for i := 0; i < segCount; i++ {
			dx, dy, sl := segDir(i)
			if sl <= 0 {
				continue
			}
			nx, ny := -dy*hw, dx*hw
			a, b := pts[i], pts[(i+1)%n]
			ax, ay := float64(a.X), float64(a.Y)
			bx, by := float64(b.X), float64(b.Y)
			addLocal(ax+nx, ay+ny)
			addLocal(ax-nx, ay-ny)
			addLocal(bx+nx, by+ny)
			addLocal(bx-nx, by-ny)
		}
		// Caps for open subpaths.
		if !sub.closed {
			if st.Cap == core.CapRound {
				addDisc(float64(pts[0].X), float64(pts[0].Y))
				addDisc(float64(pts[n-1].X), float64(pts[n-1].Y))
			} else if st.Cap == core.CapSquare {
				if dx, dy, sl := segDir(0); sl > 0 {
					px, py := float64(pts[0].X)-dx*hw, float64(pts[0].Y)-dy*hw
					addLocal(px-dy*hw, py+dx*hw)
					addLocal(px+dy*hw, py-dx*hw)
				}
				if dx, dy, sl := segDir(segCount - 1); sl > 0 {
					px, py := float64(pts[n-1].X)+dx*hw, float64(pts[n-1].Y)+dy*hw
					addLocal(px-dy*hw, py+dx*hw)
					addLocal(px+dy*hw, py-dx*hw)
				}
			}
		}
		// Joins.
		jStart, jEnd := 1, n-1
		if sub.closed {
			jStart, jEnd = 0, n
		}
		for i := jStart; i < jEnd; i++ {
			d0x, d0y, l0 := segDir((i - 1 + segCount) % segCount)
			d1x, d1y, l1 := segDir(i % segCount)
			if l0 <= 0 || l1 <= 0 {
				continue
			}
			px, py := float64(pts[i].X), float64(pts[i].Y)
			switch st.Join {
			case core.JoinRound:
				addDisc(px, py)
			case core.JoinMiter:
				cross := d0x*d1y - d0y*d1x
				if math.Abs(cross) < 1e-6 {
					continue
				}
				var n0x, n0y, n1x, n1y float64
				if cross > 0 {
					n0x, n0y = d0y, -d0x
					n1x, n1y = d1y, -d1x
				} else {
					n0x, n0y = -d0y, d0x
					n1x, n1y = -d1y, d1x
				}
				bx, by := n0x+n1x, n0y+n1y
				blen := math.Hypot(bx, by)
				if blen > 1e-6 {
					bx /= blen
					by /= blen
					cosHalf := bx*n0x + by*n0y
					if cosHalf > 1e-4 && 1.0/cosHalf <= miterLimit {
						ml := hw / cosHalf
						addLocal(px+bx*ml, py+by*ml)
					}
				}
			}
		}
	}
}

func pointInStrokedSubpaths(p math2d.Vec2, effectiveSubs []graphicsFlatSubpath, st GraphicsStroke) bool {
	hw := float64(st.Width) * 0.5
	if !(hw > 0) {
		return false
	}
	hwSq := hw * hw
	miterLimit := float64(st.effectiveMiterLimit())
	px, py := float64(p.X), float64(p.Y)

	for _, sub := range effectiveSubs {
		pts := sub.pts
		n := len(pts)
		if n < 2 {
			if n == 1 && st.Cap == core.CapRound {
				dx, dy := px-float64(pts[0].X), py-float64(pts[0].Y)
				if dx*dx+dy*dy <= hwSq {
					return true
				}
			}
			continue
		}
		segCount := n - 1
		if sub.closed {
			segCount = n
		}
		segDir := func(idx int) (dx, dy, sl float64) {
			a := pts[idx]
			b := pts[(idx+1)%n]
			vx := float64(b.X) - float64(a.X)
			vy := float64(b.Y) - float64(a.Y)
			sl = math.Hypot(vx, vy)
			if sl <= 1e-9 {
				return 1, 0, 0
			}
			return vx / sl, vy / sl, sl
		}
		// 1. Segment ribbon interior (exact rectangle [0, segLen] x [-hw, hw]).
		for i := 0; i < segCount; i++ {
			dx, dy, sl := segDir(i)
			if sl <= 0 {
				continue
			}
			rx := px - float64(pts[i].X)
			ry := py - float64(pts[i].Y)
			along := rx*dx + ry*dy
			if along < 0 || along > sl {
				continue
			}
			perp := math.Abs(rx*(-dy) + ry*dx)
			if perp <= hw {
				return true
			}
		}
		// 2. Open endpoint caps.
		if !sub.closed {
			testCap := func(endPt math2d.Vec2, outX, outY float64) bool {
				rx := px - float64(endPt.X)
				ry := py - float64(endPt.Y)
				switch st.Cap {
				case core.CapRound:
					return rx*rx+ry*ry <= hwSq
				case core.CapSquare:
					along := rx*outX + ry*outY
					if along < 0 || along > hw {
						return false
					}
					perp := math.Abs(rx*(-outY) + ry*outX)
					return perp <= hw
				default:
					return false
				}
			}
			if dx, dy, sl := segDir(0); sl > 0 && testCap(pts[0], -dx, -dy) {
				return true
			}
			if dx, dy, sl := segDir(segCount - 1); sl > 0 && testCap(pts[n-1], dx, dy) {
				return true
			}
		}
		// 3. Interior joins (and vertex 0 for closed loops).
		jStart, jEnd := 1, n-1
		if sub.closed {
			jStart, jEnd = 0, n
		}
		for i := jStart; i < jEnd; i++ {
			d0x, d0y, l0 := segDir((i - 1 + segCount) % segCount)
			d1x, d1y, l1 := segDir(i % segCount)
			if l0 <= 0 || l1 <= 0 {
				continue
			}
			vx, vy := float64(pts[i].X), float64(pts[i].Y)
			if st.Join == core.JoinRound {
				dx, dy := px-vx, py-vy
				if dx*dx+dy*dy <= hwSq {
					return true
				}
				continue
			}
			cross := d0x*d1y - d0y*d1x
			if math.Abs(cross) < 1e-6 {
				continue
			}
			var n0x, n0y, n1x, n1y float64
			if cross > 0 {
				n0x, n0y = d0y, -d0x
				n1x, n1y = d1y, -d1x
			} else {
				n0x, n0y = -d0y, d0x
				n1x, n1y = -d1y, d1x
			}
			o0x, o0y := vx+n0x*hw, vy+n0y*hw
			o1x, o1y := vx+n1x*hw, vy+n1y*hw
			if st.Join == core.JoinMiter {
				bx, by := n0x+n1x, n0y+n1y
				blen := math.Hypot(bx, by)
				if blen > 1e-6 {
					bx /= blen
					by /= blen
					cosHalf := bx*n0x + by*n0y
					if cosHalf > 1e-4 && 1.0/cosHalf <= miterLimit {
						ml := hw / cosHalf
						mx, my := vx+bx*ml, vy+by*ml
						if pointInTri64(px, py, vx, vy, o0x, o0y, mx, my) ||
							pointInTri64(px, py, vx, vy, mx, my, o1x, o1y) {
							return true
						}
						continue
					}
				}
			}
			if pointInTri64(px, py, vx, vy, o0x, o0y, o1x, o1y) {
				return true
			}
		}
	}
	return false
}

func pointInTri64(px, py, ax, ay, bx, by, cx, cy float64) bool {
	d1 := (px-bx)*(ay-by) - (ax-bx)*(py-by)
	d2 := (px-cx)*(by-cy) - (bx-cx)*(py-cy)
	d3 := (px-ax)*(cy-ay) - (cx-ax)*(py-ay)
	hasNeg := d1 < 0 || d2 < 0 || d3 < 0
	hasPos := d1 > 0 || d2 > 0 || d3 > 0
	return !(hasNeg && hasPos)
}

func maskContainsPoint(m Mask, p math2d.Vec2) bool {
	switch m.state() {
	case maskUnmasked:
		return true
	case maskEmpty:
		return false
	}
	switch m.kind {
	case maskRect:
		return p.X >= m.x && p.X <= m.x+m.w && p.Y >= m.y && p.Y <= m.y+m.h
	case maskCircle:
		dx := float64(p.X) - float64(m.x)
		dy := float64(p.Y) - float64(m.y)
		r := float64(m.w)
		return dx*dx+dy*dy <= r*r
	case maskEllipse:
		dx := (float64(p.X) - float64(m.x)) / float64(m.w)
		dy := (float64(p.Y) - float64(m.y)) / float64(m.h)
		return dx*dx+dy*dy <= 1
	case maskPolygon:
		pts := make([]math2d.Vec2, len(m.points))
		for i, mp := range m.points {
			pts[i] = math2d.Vec2{X: float32(mp.X), Y: float32(mp.Y)}
		}
		return pointInFilledSubpaths(p, []graphicsFlatSubpath{{pts: pts, closed: true}}, core.NonZero)
	default:
		return false
	}
}

func cloneCanvasGradient(g *core.CanvasGradient) *core.CanvasGradient {
	if g == nil {
		return nil
	}
	cp := *g
	if len(g.Stops) > 0 {
		n := min(len(g.Stops), maxGraphicsGradientStops)
		cp.Stops = make([]core.GradientStop, n)
		copy(cp.Stops, g.Stops[:n])
	} else {
		cp.Stops = nil
	}
	return &cp
}

func sanitizeDash(dash []float32) []float32 {
	if len(dash) == 0 {
		return nil
	}
	n := min(len(dash), maxGraphicsDashEntries)
	out := make([]float32, 0, n)
	hasPositive := false
	for i := 0; i < n; i++ {
		v := dash[i]
		if !finite(v) || v < 0 {
			return nil
		}
		if v > 0 {
			hasPositive = true
		}
		out = append(out, v)
	}
	if !hasPositive {
		return nil
	}
	if len(out)%2 == 1 {
		out = append(out, out...)
	}
	return out
}

func tintGraphicsColor(c, tint core.Color) core.Color {
	if tint == 0 || tint == untinted {
		return c
	}
	cr, cg, cb, ca := uint32(c>>24&0xff), uint32(c>>16&0xff), uint32(c>>8&0xff), uint32(c&0xff)
	tr, tg, tb, ta := uint32(tint>>24&0xff), uint32(tint>>16&0xff), uint32(tint>>8&0xff), uint32(tint&0xff)
	return core.Color(((cr*tr+127)/255)<<24 | ((cg*tg+127)/255)<<16 | ((cb*tb+127)/255)<<8 | ((ca*ta + 127) / 255))
}

func tintGraphicsGradient(g *core.CanvasGradient, tint core.Color) *core.CanvasGradient {
	if g == nil || tint == 0 || tint == untinted {
		return g
	}
	cp := cloneCanvasGradient(g)
	for i := range cp.Stops {
		cp.Stops[i].Color = tintGraphicsColor(cp.Stops[i].Color, tint)
	}
	return cp
}

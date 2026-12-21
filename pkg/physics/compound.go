package physics

import (
	"math"

	"github.com/nsgo-dev/nsgo-game/internal/detmath"
	"github.com/nsgo-dev/nsgo/core"
)

const (
	// MaxCompoundDepth is the maximum nesting depth flattened by CompoundShape.
	MaxCompoundDepth = 8
	// MaxCompoundChildren is the maximum number of flattened child fixtures in a Compound.
	MaxCompoundChildren = 256
)

// Compound holds the child fixtures of a ShapeCompound shape.
type Compound struct {
	Children []CompoundChild
}

// Empty reports whether c is nil or holds no non-empty child shape.
func (c *Compound) Empty() bool {
	if c == nil {
		return true
	}
	for i := range c.Children {
		if !c.Children[i].Shape.Empty() {
			return false
		}
	}
	return true
}

// Bounds returns the tightest axis-aligned Box enclosing every non-empty child
// of c, or a zero Box when c is empty.
func (c *Compound) Bounds() Box {
	if c == nil || len(c.Children) == 0 {
		return Box{}
	}
	hasAny := false
	minX, minY := math.Inf(1), math.Inf(1)
	maxX, maxY := math.Inf(-1), math.Inf(-1)
	for i := range c.Children {
		ch := &c.Children[i]
		if ch.Shape.Empty() {
			continue
		}
		b := ch.LocalShape().Bounds()
		if !hasAny {
			minX, minY = float64(b.X), float64(b.Y)
			maxX, maxY = float64(b.X)+float64(b.W), float64(b.Y)+float64(b.H)
			hasAny = true
			continue
		}
		minX = min(minX, float64(b.X))
		minY = min(minY, float64(b.Y))
		maxX = max(maxX, float64(b.X)+float64(b.W))
		maxY = max(maxY, float64(b.Y)+float64(b.H))
	}
	if !hasAny {
		return Box{}
	}
	return boxFromExtents(minX, minY, maxX, maxY)
}

// Translated returns a new Compound with every child shifted by (dx, dy).
func (c *Compound) Translated(dx, dy float32) *Compound {
	if c == nil {
		return nil
	}
	out := &Compound{Children: make([]CompoundChild, len(c.Children))}
	for i, ch := range c.Children {
		ch.Shape = cloneShape(ch.Shape)
		ch.OffsetX += dx
		ch.OffsetY += dy
		out.Children[i] = ch
	}
	return out
}

// CompoundChild is one child fixture inside a compound Shape, positioned in the
// compound's local coordinate frame by OffsetX, OffsetY and Angle (radians,
// clockwise in NSGo's +X right, +Y down screen space).
type CompoundChild struct {
	// Shape is the child fixture geometry (Box, Circle, Polygon, Capsule,
	// Segment, Chain, or nested ShapeCompound when passed to CompoundShape).
	Shape Shape `json:"shape"`
	// OffsetX and OffsetY translate Shape in the compound's local frame.
	OffsetX float32 `json:"offsetX,omitempty"`
	OffsetY float32 `json:"offsetY,omitempty"`
	// Angle rotates Shape about its local origin by radians (clockwise on
	// screen) before translating by (OffsetX, OffsetY).
	Angle float32 `json:"angle,omitempty"`
	// Mass is an optional explicit mass for this child. When Mass <= 0 and
	// Density > 0, mass is Density * area(Shape). Sensor children never
	// contribute to body mass, center of mass, or rotational inertia.
	Mass float32 `json:"mass,omitempty"`
	// Density is an optional mass per unit area used when Mass <= 0.
	Density float32 `json:"density,omitempty"`
	// Friction overrides the parent RigidBody.Friction when HasFriction is
	// true, allowing explicit zero friction.
	Friction    float32 `json:"friction,omitempty"`
	HasFriction bool    `json:"hasFriction,omitempty"`
	// Restitution overrides the parent RigidBody.Restitution when
	// HasRestitution is true, allowing explicit zero restitution.
	Restitution    float32 `json:"restitution,omitempty"`
	HasRestitution bool    `json:"hasRestitution,omitempty"`
	// Sensor marks this child as a non-solid sensor volume that emits
	// SensorEvents without resolving collision impulses or adding mass/inertia.
	Sensor bool `json:"sensor,omitempty"`
	// Layer is an optional collision layer bitmask for this child; zero
	// inherits the parent body's Layer.
	Layer LayerMask `json:"layer,omitempty"`
	// Mask is an optional collision mask bitmask for this child; zero inherits
	// the parent body's Mask.
	Mask LayerMask `json:"mask,omitempty"`
}

// CompoundMassProperties holds the combined mass, local center of mass,
// rotational moment of inertia (about CenterOfMass), and total solid area
// computed from a compound shape's non-sensor children via the parallel-axis
// theorem.
type CompoundMassProperties struct {
	Mass         float32
	CenterOfMass core.Point
	Inertia      float32
	Area         float32
}

// CompoundShape returns a Shape of kind ShapeCompound containing a flattened,
// validated copy of children. Nested ShapeCompound children are flattened up to
// MaxCompoundDepth levels and capped at MaxCompoundChildren total children;
// empty, negative-parameter, or non-finite children are dropped. If no valid
// children remain, the returned Shape reports Empty() == true.
func CompoundShape(children ...CompoundChild) Shape {
	if len(children) == 0 {
		return Shape{Kind: ShapeCompound}
	}
	var flat []CompoundChild
	flattenCompoundChildren(children, 0, 0, 0, false, 0, 0, false, 0, false, 0, 0, 0, &flat)
	if len(flat) == 0 {
		return Shape{Kind: ShapeCompound}
	}
	return Shape{Kind: ShapeCompound, Compound: &Compound{Children: flat}}
}

func flattenCompoundChildren(
	children []CompoundChild,
	pOffX, pOffY, pAngle float64,
	pSensor bool,
	pLayer, pMask LayerMask,
	pHasFric bool, pFric float32,
	pHasRest bool, pRest float32,
	pDensity float32,
	depth int,
	dst *[]CompoundChild,
) {
	if depth > MaxCompoundDepth || len(*dst) >= MaxCompoundChildren {
		return
	}
	sn, cs := detmath.Sincos(pAngle)
	for _, c := range children {
		if len(*dst) >= MaxCompoundChildren {
			return
		}
		if !compoundChildMetaValid(c) {
			continue
		}
		cx, cy := float64(c.OffsetX), float64(c.OffsetY)
		offX := pOffX + float64(cx*cs) - float64(cy*sn)
		offY := pOffY + float64(cx*sn) + float64(cy*cs)
		ang := pAngle + float64(c.Angle)
		if !isFinite64(offX) || !isFinite64(offY) || !isFinite64(ang) {
			continue
		}
		sensor := pSensor || c.Sensor
		layer := c.Layer
		if layer == 0 {
			layer = pLayer
		}
		mask := c.Mask
		if mask == 0 {
			mask = pMask
		}
		hasFric, fric := c.HasFriction, c.Friction
		if !hasFric && pHasFric {
			hasFric, fric = true, pFric
		}
		hasRest, rest := c.HasRestitution, c.Restitution
		if !hasRest && pHasRest {
			hasRest, rest = true, pRest
		}
		density := c.Density
		if c.Mass <= 0 && density <= 0 && pDensity > 0 {
			density = pDensity
		}
		if c.Shape.Kind == ShapeCompound {
			if c.Shape.Compound == nil || len(c.Shape.Compound.Children) == 0 {
				continue
			}
			if c.Mass > 0 {
				if subArea := compoundSolidArea(c.Shape.Compound.Children, depth+1); subArea > 0 {
					density = float32(float64(c.Mass) / subArea)
				}
			}
			flattenCompoundChildren(
				c.Shape.Compound.Children,
				offX, offY, ang,
				sensor, layer, mask,
				hasFric, fric, hasRest, rest,
				density, depth+1, dst,
			)
			continue
		}
		if c.Shape.Empty() || !primitiveShapeFinite(c.Shape) {
			continue
		}
		*dst = append(*dst, CompoundChild{
			Shape:          cloneShape(c.Shape),
			OffsetX:        float32(offX),
			OffsetY:        float32(offY),
			Angle:          float32(ang),
			Mass:           c.Mass,
			Density:        density,
			Friction:       fric,
			HasFriction:    hasFric,
			Restitution:    rest,
			HasRestitution: hasRest,
			Sensor:         sensor,
			Layer:          layer,
			Mask:           mask,
		})
	}
}

func compoundChildMetaValid(c CompoundChild) bool {
	if !allFinite32(c.OffsetX, c.OffsetY, c.Angle, c.Mass, c.Density) {
		return false
	}
	if c.Mass < 0 || c.Density < 0 {
		return false
	}
	if c.HasFriction && (!isFinite32(c.Friction) || c.Friction < 0) {
		return false
	}
	if c.HasRestitution && (!isFinite32(c.Restitution) || c.Restitution < 0) {
		return false
	}
	return true
}

func primitiveShapeFinite(s Shape) bool {
	switch s.Kind {
	case ShapeBox:
		return allFinite32(s.Box.X, s.Box.Y, s.Box.W, s.Box.H)
	case ShapeCircle:
		return allFinite32(s.Circle.X, s.Circle.Y, s.Circle.R)
	case ShapePolygon:
		if s.Polygon.Empty() || !isFinite32(s.Polygon.Radius) {
			return false
		}
		for i := range s.Polygon.Count {
			v := s.Polygon.Vertices[i]
			if !isFinite32(float32(v.X)) || !isFinite32(float32(v.Y)) {
				return false
			}
		}
		return true
	case ShapeCapsule:
		return allFinite32(s.Capsule.X1, s.Capsule.Y1, s.Capsule.X2, s.Capsule.Y2, s.Capsule.R)
	case ShapeSegment:
		return allFinite32(s.Segment.X1, s.Segment.Y1, s.Segment.X2, s.Segment.Y2)
	case ShapeChain:
		if s.Chain == nil {
			return false
		}
		for _, p := range s.Chain.Points {
			if !isFinite32(float32(p.X)) || !isFinite32(float32(p.Y)) {
				return false
			}
		}
		return true
	default:
		return false
	}
}

// primitiveShapeFieldsFinite checks finiteness of all numeric fields on a
// primitive Shape even when the shape reports Empty() == true (for example,
// Box{X: NaN, W: 0} or a 1-point Chain with NaN coordinates).
func primitiveShapeFieldsFinite(s Shape) bool {
	switch s.Kind {
	case ShapeNone:
		return true
	case ShapeBox:
		return allFinite32(s.Box.X, s.Box.Y, s.Box.W, s.Box.H)
	case ShapeCircle:
		return allFinite32(s.Circle.X, s.Circle.Y, s.Circle.R)
	case ShapePolygon:
		if s.Polygon.Count < 0 || s.Polygon.Count > MaxPolygonVertices || !isFinite32(s.Polygon.Radius) || s.Polygon.Radius < 0 {
			return false
		}
		for i := range s.Polygon.Vertices {
			v := s.Polygon.Vertices[i]
			if !isFinite32(float32(v.X)) || !isFinite32(float32(v.Y)) {
				return false
			}
		}
		return true
	case ShapeCapsule:
		return allFinite32(s.Capsule.X1, s.Capsule.Y1, s.Capsule.X2, s.Capsule.Y2, s.Capsule.R)
	case ShapeSegment:
		return allFinite32(s.Segment.X1, s.Segment.Y1, s.Segment.X2, s.Segment.Y2)
	case ShapeChain:
		if s.Chain == nil {
			return true
		}
		for _, p := range s.Chain.Points {
			if !isFinite32(float32(p.X)) || !isFinite32(float32(p.Y)) {
				return false
			}
		}
		return true
	default:
		return false
	}
}

// LocalShape returns c.Shape transformed into the compound's local frame by
// c.Angle about the local origin followed by translation by (c.OffsetX, c.OffsetY).
func (c CompoundChild) LocalShape() Shape {
	return transformChildShape(c.Shape, float64(c.OffsetX), float64(c.OffsetY), float64(c.Angle))
}

// WorldShape returns c.Shape transformed first by c's local pose
// (c.OffsetX, c.OffsetY, c.Angle) and then by the parent pose (px, py, pAngle).
func (c CompoundChild) WorldShape(px, py, pAngle float32) Shape {
	wx, wy, wa := composeChildPose(float64(px), float64(py), float64(pAngle), float64(c.OffsetX), float64(c.OffsetY), float64(c.Angle))
	return transformChildShape(c.Shape, wx, wy, wa)
}

// EffectiveLayer returns c's collision layer, inheriting parentLayer when
// c.Layer is zero (defaulting to LayerAll when both are zero).
func (c CompoundChild) EffectiveLayer(parentLayer LayerMask) LayerMask {
	return childEffectiveLayer(c.Layer, parentLayer)
}

// EffectiveMask returns c's collision mask, inheriting parentMask when c.Mask
// is zero (defaulting to LayerAll when both are zero).
func (c CompoundChild) EffectiveMask(parentMask LayerMask) LayerMask {
	return childEffectiveMask(c.Mask, parentMask)
}

func childEffectiveLayer(childLayer, parentLayer LayerMask) LayerMask {
	if childLayer != 0 {
		return childLayer
	}
	return effectiveLayer(parentLayer)
}

func childEffectiveMask(childMask, parentMask LayerMask) LayerMask {
	if childMask != 0 {
		return childMask
	}
	return effectiveLayer(parentMask)
}

func composeChildPose(px, py, pAngle, cx, cy, cAngle float64) (wx, wy, wa float64) {
	if pAngle == 0 {
		return px + cx, py + cy, cAngle
	}
	sn, cs := detmath.Sincos(pAngle)
	wx = px + float64(cx*cs) - float64(cy*sn)
	wy = py + float64(cx*sn) + float64(cy*cs)
	wa = pAngle + cAngle
	return wx, wy, wa
}

func transformChildShape(s Shape, x, y, angle float64) Shape {
	if x == 0 && y == 0 && angle == 0 {
		return s
	}
	switch s.Kind {
	case ShapeBox:
		if s.Box.Empty() {
			return s
		}
		if angle == 0 {
			return BoxShape(Box{
				X: float32(float64(s.Box.X) + x),
				Y: float32(float64(s.Box.Y) + y),
				W: s.Box.W,
				H: s.Box.H,
			})
		}
		return PolygonShape(boxTransformedPolygon(s.Box, x, y, angle))
	case ShapeCircle:
		if s.Circle.Empty() {
			return s
		}
		if angle == 0 {
			return CircleShape(Circle{
				X: float32(float64(s.Circle.X) + x),
				Y: float32(float64(s.Circle.Y) + y),
				R: s.Circle.R,
			})
		}
		sn, cs := detmath.Sincos(angle)
		cx, cy := float64(s.Circle.X), float64(s.Circle.Y)
		wx := x + float64(cx*cs) - float64(cy*sn)
		wy := y + float64(cx*sn) + float64(cy*cs)
		return CircleShape(Circle{X: float32(wx), Y: float32(wy), R: s.Circle.R})
	case ShapePolygon, ShapeCapsule, ShapeSegment, ShapeChain:
		return s.transformed(x, y, angle)
	case ShapeCompound:
		return s.transformed(x, y, angle)
	default:
		return s
	}
}

func boxTransformedPolygon(b Box, x, y, angle float64) Polygon {
	sn, cs := detmath.Sincos(angle)
	minX, minY := float64(b.X), float64(b.Y)
	maxX, maxY := minX+float64(b.W), minY+float64(b.H)
	corners := [4]vec2{
		{minX, minY},
		{maxX, minY},
		{maxX, maxY},
		{minX, maxY},
	}
	p := Polygon{Count: 4}
	for i, pt := range corners {
		wx := x + float64(pt.x*cs) - float64(pt.y*sn)
		wy := y + float64(pt.x*sn) + float64(pt.y*cs)
		p.Vertices[i] = core.Point{X: core.Points(wx), Y: core.Points(wy)}
	}
	return p
}

// childHullAt computes the rounded hull for non-chain child c at parent pose
// (px, py, pAngle) without heap allocations.
func childHullAt(c CompoundChild, px, py, pAngle float64) (hull, bool) {
	wx, wy, wa := composeChildPose(px, py, pAngle, float64(c.OffsetX), float64(c.OffsetY), float64(c.Angle))
	s := c.Shape
	if s.Empty() {
		return hull{}, false
	}
	switch s.Kind {
	case ShapeBox:
		b := s.Box
		hw := float64(float64(b.W) * 0.5)
		hh := float64(float64(b.H) * 0.5)
		lcx := float64(b.X) + float64(hw)
		lcy := float64(b.Y) + float64(hh)
		sn, cs := detmath.Sincos(wa)
		cx := wx + float64(lcx*cs) - float64(lcy*sn)
		cy := wy + float64(lcx*sn) + float64(lcy*cs)
		h := orientedBoxHull(cx, cy, hw, hh, wa)
		return h, h.finite()
	case ShapeCircle:
		sn, cs := detmath.Sincos(wa)
		lcx, lcy := float64(s.Circle.X), float64(s.Circle.Y)
		cx := wx + float64(lcx*cs) - float64(lcy*sn)
		cy := wy + float64(lcx*sn) + float64(lcy*cs)
		h := pointHull(cx, cy, float64(s.Circle.R))
		return h, h.finite()
	case ShapePolygon, ShapeCapsule, ShapeSegment:
		return shapeHull(s.transformed(wx, wy, wa))
	default:
		return hull{}, false
	}
}

// childBoundsAt returns the tight world-space AABB of child c at parent pose
// (px, py, pAngle) without heap allocations.
func childBoundsAt(c CompoundChild, px, py, pAngle float64) (minX, minY, maxX, maxY float64, ok bool) {
	if c.Shape.Empty() {
		return 0, 0, 0, 0, false
	}
	if c.Shape.Kind == ShapeChain {
		wx, wy, wa := composeChildPose(px, py, pAngle, float64(c.OffsetX), float64(c.OffsetY), float64(c.Angle))
		sn, cs := detmath.Sincos(wa)
		minX, minY = math.Inf(1), math.Inf(1)
		maxX, maxY = math.Inf(-1), math.Inf(-1)
		for _, p := range c.Shape.Chain.Points {
			lx, ly := float64(p.X), float64(p.Y)
			x := wx + float64(lx*cs) - float64(ly*sn)
			y := wy + float64(lx*sn) + float64(ly*cs)
			minX, maxX = min(minX, x), max(maxX, x)
			minY, maxY = min(minY, y), max(maxY, y)
		}
		return minX, minY, maxX, maxY, true
	}
	h, valid := childHullAt(c, px, py, pAngle)
	if !valid {
		return 0, 0, 0, 0, false
	}
	minX, minY, maxX, maxY = h.bounds()
	return minX, minY, maxX, maxY, true
}

type solidLeaf2D struct {
	area   float64
	cx, cy float64
	// unitI is inertia about (cx, cy) for unit mass (i.e. I / m), so I_i = m_i * unitI.
	unitI        float64
	explicitMass float64
	explicitDens float64
	hasMass      bool
	hasDens      bool
}

func compoundSolidArea(children []CompoundChild, depth int) float64 {
	if depth > MaxCompoundDepth {
		return 0
	}
	var sum float64
	for _, c := range children {
		if c.Sensor || !compoundChildMetaValid(c) {
			continue
		}
		if c.Shape.Kind == ShapeCompound {
			if c.Shape.Compound != nil {
				sum += compoundSolidArea(c.Shape.Compound.Children, depth+1)
			}
			continue
		}
		if c.Shape.Empty() || !primitiveShapeFinite(c.Shape) {
			continue
		}
		if a, _, _, _, ok := primitiveUnitMassProps(c.Shape); ok && a > 0 {
			sum += a
		}
	}
	return sum
}

func primitiveUnitMassProps(s Shape) (area, cx, cy, unitI float64, ok bool) {
	if s.Empty() {
		return 0, 0, 0, 0, false
	}
	switch s.Kind {
	case ShapeBox:
		w, h := float64(s.Box.W), float64(s.Box.H)
		area = float64(w * h)
		cx = float64(s.Box.X) + float64(w*0.5)
		cy = float64(s.Box.Y) + float64(h*0.5)
		unitI = (float64(w*w) + float64(h*h)) / 12.0
		return area, cx, cy, unitI, area > 0
	case ShapeCircle:
		r := float64(s.Circle.R)
		rr := float64(r * r)
		area = float64(math.Pi * rr)
		cx = float64(s.Circle.X)
		cy = float64(s.Circle.Y)
		unitI = float64(0.5 * rr)
		return area, cx, cy, unitI, area > 0
	case ShapePolygon, ShapeCapsule:
		a, x, y, iAtUnitDens := s.massProperties()
		if !(a > 0) {
			return 0, 0, 0, 0, false
		}
		return a, x, y, iAtUnitDens / a, true
	case ShapeSegment:
		x1, y1 := float64(s.Segment.X1), float64(s.Segment.Y1)
		x2, y2 := float64(s.Segment.X2), float64(s.Segment.Y2)
		dx, dy := x2-x1, y2-y1
		lenSq := float64(dx*dx) + float64(dy*dy)
		cx = float64((x1 + x2) * 0.5)
		cy = float64((y1 + y2) * 0.5)
		return 0, cx, cy, lenSq / 12.0, true
	case ShapeChain:
		if s.Chain == nil || len(s.Chain.Points) < 2 {
			return 0, 0, 0, 0, false
		}
		var sumL, sx, sy float64
		nSeg := s.Chain.SegmentCount()
		for i := range nSeg {
			seg := s.Chain.Segment(i)
			x1, y1 := float64(seg.X1), float64(seg.Y1)
			x2, y2 := float64(seg.X2), float64(seg.Y2)
			l := detmath.Hypot(x2-x1, y2-y1)
			if !(l > 0) {
				continue
			}
			mx := float64((x1 + x2) * 0.5)
			my := float64((y1 + y2) * 0.5)
			sumL += l
			sx += float64(l * mx)
			sy += float64(l * my)
		}
		if !(sumL > 0) {
			p := s.Chain.Points[0]
			return 0, float64(p.X), float64(p.Y), 0, true
		}
		cx = sx / sumL
		cy = sy / sumL
		var chainUnitI float64
		for i := range nSeg {
			seg := s.Chain.Segment(i)
			x1, y1 := float64(seg.X1), float64(seg.Y1)
			x2, y2 := float64(seg.X2), float64(seg.Y2)
			dx, dy := x2-x1, y2-y1
			l := detmath.Hypot(dx, dy)
			if !(l > 0) {
				continue
			}
			lenSq := float64(dx*dx) + float64(dy*dy)
			mx := float64((x1 + x2) * 0.5)
			my := float64((y1 + y2) * 0.5)
			rx, ry := mx-cx, my-cy
			distSq := float64(rx*rx) + float64(ry*ry)
			frac := l / sumL
			chainUnitI += float64(frac * (lenSq/12.0 + distSq))
		}
		return 0, cx, cy, chainUnitI, true
	default:
		return 0, 0, 0, 0, false
	}
}

func collectSolidLeaves2D(children []CompoundChild, pOffX, pOffY, pAngle float64, pDensity float32, depth int, dst []solidLeaf2D) []solidLeaf2D {
	if depth > MaxCompoundDepth {
		return dst
	}
	sn, cs := detmath.Sincos(pAngle)
	for _, c := range children {
		if c.Sensor || !compoundChildMetaValid(c) {
			continue
		}
		cx, cy := float64(c.OffsetX), float64(c.OffsetY)
		offX := pOffX + float64(cx*cs) - float64(cy*sn)
		offY := pOffY + float64(cx*sn) + float64(cy*cs)
		ang := pAngle + float64(c.Angle)
		if !isFinite64(offX) || !isFinite64(offY) || !isFinite64(ang) {
			continue
		}
		dens := c.Density
		if c.Mass <= 0 && dens <= 0 && pDensity > 0 {
			dens = pDensity
		}
		if c.Shape.Kind == ShapeCompound {
			if c.Shape.Compound == nil {
				continue
			}
			if c.Mass > 0 {
				if subArea := compoundSolidArea(c.Shape.Compound.Children, depth+1); subArea > 0 {
					dens = float32(float64(c.Mass) / subArea)
				}
			}
			dst = collectSolidLeaves2D(c.Shape.Compound.Children, offX, offY, ang, dens, depth+1, dst)
			continue
		}
		if c.Shape.Empty() || !primitiveShapeFinite(c.Shape) {
			continue
		}
		ls := transformChildShape(c.Shape, offX, offY, ang)
		area, lx, ly, unitI, ok := primitiveUnitMassProps(ls)
		if !ok {
			continue
		}
		if area <= 0 && !(c.Mass > 0) {
			continue
		}
		dst = append(dst, solidLeaf2D{
			area:         area,
			cx:           lx,
			cy:           ly,
			unitI:        unitI,
			explicitMass: float64(c.Mass),
			explicitDens: float64(dens),
			hasMass:      c.Mass > 0,
			hasDens:      dens > 0,
		})
	}
	return dst
}

// ComputeCompoundMassProperties computes the exact combined mass, local center
// of mass, rotational inertia (about CenterOfMass via the parallel-axis theorem
// I = sum(I_i + m_i * |c_i - C|^2)), and solid area of children.
//
// Children with Sensor == true are strictly excluded from mass, centroid,
// inertia, and area. For each solid child, mass is resolved in order:
// explicit Mass > 0, then Density * area when Density > 0, then
// defaultDensity * area when defaultDensity > 0.
func ComputeCompoundMassProperties(children []CompoundChild, defaultDensity float32) CompoundMassProperties {
	if len(children) == 0 {
		return CompoundMassProperties{}
	}
	defDens := float64(defaultDensity)
	if !isFinite32(defaultDensity) || defDens < 0 {
		defDens = 0
	}
	leaves := collectSolidLeaves2D(children, 0, 0, 0, 0, 0, nil)
	if len(leaves) == 0 {
		return CompoundMassProperties{}
	}

	var totalArea, totalMass, sumX, sumY float64
	masses := make([]float64, len(leaves))
	for i, lf := range leaves {
		totalArea += lf.area
		var m float64
		switch {
		case lf.hasMass:
			m = lf.explicitMass
		case lf.hasDens && lf.area > 0:
			m = float64(lf.explicitDens * lf.area)
		case defDens > 0 && lf.area > 0:
			m = float64(defDens * lf.area)
		}
		if !(m > 0) {
			continue
		}
		masses[i] = m
		totalMass += m
		sumX += float64(m * lf.cx)
		sumY += float64(m * lf.cy)
	}
	if !(totalMass > 0) {
		return CompoundMassProperties{Area: float32(totalArea)}
	}
	comX := sumX / totalMass
	comY := sumY / totalMass

	var totalI float64
	for i, lf := range leaves {
		m := masses[i]
		if !(m > 0) {
			continue
		}
		localI := float64(m * lf.unitI)
		dx := lf.cx - comX
		dy := lf.cy - comY
		distSq := float64(dx*dx) + float64(dy*dy)
		totalI += localI + float64(m*distSq)
	}
	return CompoundMassProperties{
		Mass:         float32(totalMass),
		CenterOfMass: core.Point{X: core.Points(comX), Y: core.Points(comY)},
		Inertia:      float32(totalI),
		Area:         float32(totalArea),
	}
}

// compoundMassForBody resolves mass properties for a ShapeCompound when
// constructing a RigidBody or evaluating Shape.Centroid / Shape.MomentOfInertia:
// if any solid child carries explicit Mass or Density, those values are used
// (with average explicit density filling unspecified solid children, or unit
// density if none carry explicit mass/density).
func compoundResolvedMassProps(children []CompoundChild) CompoundMassProperties {
	if len(children) == 0 {
		return CompoundMassProperties{}
	}
	props := ComputeCompoundMassProperties(children, 0)
	if props.Mass > 0 {
		// Check whether some solid children had neither Mass nor Density; if so,
		// fill them using the average density of the explicit children so their
		// geometry still contributes naturally when uniform density is intended,
		// unless all solid children were already weighted.
		leaves := collectSolidLeaves2D(children, 0, 0, 0, 0, 0, nil)
		hasUnspec := false
		var expMass, expArea float64
		for _, lf := range leaves {
			switch {
			case lf.hasMass:
				expMass += lf.explicitMass
				expArea += lf.area
			case lf.hasDens && lf.area > 0:
				expMass += float64(lf.explicitDens * lf.area)
				expArea += lf.area
			case lf.area > 0:
				hasUnspec = true
			}
		}
		if hasUnspec && expArea > 0 {
			return ComputeCompoundMassProperties(children, float32(expMass/expArea))
		}
		return props
	}
	return ComputeCompoundMassProperties(children, 1)
}

func compoundHasExplicitWeight(children []CompoundChild) bool {
	return ComputeCompoundMassProperties(children, 0).Mass > 0
}

func compoundHasSolidMass(s Shape) bool {
	if s.Kind != ShapeCompound || s.Compound == nil {
		return false
	}
	return compoundResolvedMassProps(s.Compound.Children).Mass > 0
}

// shapeOverlapsTriggerPair reports whether two triggers overlap while respecting
// their Layer/Mask compatibility, including per-child Layer/Mask overrides on
// ShapeCompound trigger shapes.
func shapeOverlapsTriggerPair(aShape Shape, aLayer, aMask LayerMask, bShape Shape, bLayer, bMask LayerMask) bool {
	if aShape.Empty() || bShape.Empty() {
		return false
	}
	if aShape.Kind != ShapeCompound && bShape.Kind != ShapeCompound {
		return layersInteract(aLayer, aMask, bLayer, bMask) && TestShapes(aShape, bShape).Hit
	}
	if aShape.Kind == ShapeCompound {
		if aShape.Compound == nil {
			return false
		}
		for i := range aShape.Compound.Children {
			c := aShape.Compound.Children[i]
			if c.Shape.Empty() {
				continue
			}
			cl := childEffectiveLayer(c.Layer, aLayer)
			cm := childEffectiveMask(c.Mask, aMask)
			if shapeOverlapsTriggerPair(c.LocalShape(), cl, cm, bShape, bLayer, bMask) {
				return true
			}
		}
		return false
	}
	if bShape.Compound == nil {
		return false
	}
	for i := range bShape.Compound.Children {
		c := bShape.Compound.Children[i]
		if c.Shape.Empty() {
			continue
		}
		cl := childEffectiveLayer(c.Layer, bLayer)
		cm := childEffectiveMask(c.Mask, bMask)
		if shapeOverlapsTriggerPair(aShape, aLayer, aMask, c.LocalShape(), cl, cm) {
			return true
		}
	}
	return false
}

// shapeOverlapsTriggerFiltered reports whether bShape (with base layer/mask)
// overlaps trShape (with trLayer/trMask). For ShapeCompound, Sensor children
// are skipped and each solid child's effective layer/mask override is honored.
func shapeOverlapsTriggerFiltered(trShape Shape, trLayer, trMask LayerMask, bShape Shape, bLayer, bMask LayerMask) bool {
	if bShape.Kind != ShapeCompound {
		return layersInteract(trLayer, trMask, bLayer, bMask) && TestShapes(trShape, bShape).Hit
	}
	if bShape.Compound == nil {
		return false
	}
	for i := range bShape.Compound.Children {
		c := bShape.Compound.Children[i]
		if c.Sensor || c.Shape.Empty() {
			continue
		}
		cl := childEffectiveLayer(c.Layer, bLayer)
		cm := childEffectiveMask(c.Mask, bMask)
		if !layersInteract(trLayer, trMask, cl, cm) {
			continue
		}
		if TestShapes(trShape, c.LocalShape()).Hit {
			return true
		}
	}
	return false
}

func shapeHasSensorChild(s Shape) bool {
	if s.Kind != ShapeCompound || s.Compound == nil {
		return false
	}
	for i := range s.Compound.Children {
		c := &s.Compound.Children[i]
		if c.Shape.Empty() {
			continue
		}
		if c.Sensor || shapeHasSensorChild(c.Shape) {
			return true
		}
	}
	return false
}

func shapeHasSolidChild(s Shape) bool {
	if s.Kind != ShapeCompound {
		return !s.Empty()
	}
	if s.Compound == nil {
		return false
	}
	for i := range s.Compound.Children {
		c := &s.Compound.Children[i]
		if c.Sensor || c.Shape.Empty() {
			continue
		}
		if shapeHasSolidChild(c.Shape) {
			return true
		}
	}
	return false
}

func (b *RigidBody) hasAnySensor() bool {
	if b == nil || b.Shape.Empty() {
		return false
	}
	return b.Sensor || shapeHasSensorChild(b.Shape)
}

func (b *RigidBody) hasAnySolid() bool {
	if b == nil || b.Sensor || b.Shape.Empty() {
		return false
	}
	return shapeHasSolidChild(b.Shape)
}

func bodyAggregateLayers(b *RigidBody) (layer, mask LayerMask) {
	if b == nil {
		return 0, 0
	}
	if b.Shape.Kind != ShapeCompound || b.Shape.Compound == nil || len(b.Shape.Compound.Children) == 0 {
		return effectiveLayer(b.Layer), effectiveLayer(b.Mask)
	}
	var ul, um LayerMask
	for i := range b.Shape.Compound.Children {
		c := &b.Shape.Compound.Children[i]
		if c.Shape.Empty() {
			continue
		}
		ul |= childEffectiveLayer(c.Layer, b.Layer)
		um |= childEffectiveMask(c.Mask, b.Mask)
	}
	return ul, um
}

// bodiesMayCollide reports whether any fixture of a may interact with any
// fixture of b according to their effective layers and masks.
func bodiesMayCollide(a, b *RigidBody) bool {
	if a == nil || b == nil {
		return false
	}
	if a.Shape.Kind != ShapeCompound && b.Shape.Kind != ShapeCompound {
		return layersInteract(a.Layer, a.Mask, b.Layer, b.Mask)
	}
	la, ma := bodyAggregateLayers(a)
	lb, mb := bodyAggregateLayers(b)
	return (la&mb) != 0 && (lb&ma) != 0
}

func testCompoundShapes(a, b Shape) Contact {
	var best Contact
	if a.Kind == ShapeCompound {
		if a.Compound == nil {
			return Contact{}
		}
		for i := range a.Compound.Children {
			c := TestShapes(a.Compound.Children[i].LocalShape(), b)
			if c.Hit && (!best.Hit || c.Depth > best.Depth) {
				best = c
			}
		}
		return best
	}
	if b.Kind == ShapeCompound {
		if b.Compound == nil {
			return Contact{}
		}
		for i := range b.Compound.Children {
			c := TestShapes(a, b.Compound.Children[i].LocalShape())
			if c.Hit && (!best.Hit || c.Depth > best.Depth) {
				best = c
			}
		}
		return best
	}
	return Contact{}
}

func raycastCompound(fx, fy, dx, dy float64, c *Compound) (RaycastHit, bool) {
	return raycastCompoundOpt(fx, fy, dx, dy, c, true)
}

func raycastCompoundOpt(fx, fy, dx, dy float64, c *Compound, hitFromInside bool) (RaycastHit, bool) {
	if c == nil || len(c.Children) == 0 {
		return RaycastHit{}, false
	}
	var best RaycastHit
	found := false
	for i := range c.Children {
		if h, ok := raycastShapeOpt(fx, fy, dx, dy, c.Children[i].LocalShape(), hitFromInside); ok {
			if !found || h.T < best.T {
				best = h
				found = true
			}
		}
	}
	return best, found
}

// rigidCompoundChildren returns the local-space children of b if b holds a
// compound shape, along with the pose (px, py, pAngle) that maps them to world
// space.
func (b *RigidBody) rigidCompoundChildren() (children []CompoundChild, px, py, pAngle float64, ok bool) {
	if b == nil || b.Shape.Kind != ShapeCompound {
		return nil, 0, 0, 0, false
	}
	if b.hasLocal && b.Shape == b.synced && b.local.Kind == ShapeCompound && b.local.Compound != nil {
		return b.local.Compound.Children, float64(b.X), float64(b.Y), float64(b.Angle), true
	}
	if b.Shape.Compound != nil {
		return b.Shape.Compound.Children, 0, 0, 0, true
	}
	return nil, 0, 0, 0, false
}

// collideRigidCompoundPair appends solid contact manifolds for all solid child
// pairs of a and b, honoring per-child layers, masks, sensor flags, and
// material overrides, and tagging each manifold with (childA, childB).
func collideRigidCompoundPair(a, b *RigidBody, out []rigidManifold) []rigidManifold {
	if a.Sensor || b.Sensor {
		return out
	}
	var singleA, singleB [1]CompoundChild
	var childrenA, childrenB []CompoundChild
	var pxA, pyA, angA, pxB, pyB, angB float64
	isCompA := a.Shape.Kind == ShapeCompound
	isCompB := b.Shape.Kind == ShapeCompound

	if isCompA {
		var ok bool
		childrenA, pxA, pyA, angA, ok = a.rigidCompoundChildren()
		if !ok || len(childrenA) == 0 {
			return out
		}
	} else {
		childrenA = singleA[:]
	}
	if isCompB {
		var ok bool
		childrenB, pxB, pyB, angB, ok = b.rigidCompoundChildren()
		if !ok || len(childrenB) == 0 {
			return out
		}
	} else {
		childrenB = singleB[:]
	}

	var bodyHullA, bodyHullB hull
	var hasBodyHullA, hasBodyHullB bool
	var bodyChainA, bodyChainB *Chain
	if !isCompA {
		if a.Shape.Kind == ShapeChain {
			if a.hasLocal {
				s, _ := a.poseShape()
				bodyChainA = s.Chain
			} else {
				bodyChainA = a.Shape.Chain
			}
		} else {
			bodyHullA, hasBodyHullA = a.rigidHull()
		}
	}
	if !isCompB {
		if b.Shape.Kind == ShapeChain {
			if b.hasLocal {
				s, _ := b.poseShape()
				bodyChainB = s.Chain
			} else {
				bodyChainB = b.Shape.Chain
			}
		} else {
			bodyHullB, hasBodyHullB = b.rigidHull()
		}
	}

	for ia := range childrenA {
		var ca CompoundChild
		var la, ma LayerMask
		var ha hull
		var chainA *Chain
		if isCompA {
			ca = childrenA[ia]
			if ca.Sensor || ca.Shape.Empty() {
				continue
			}
			la = childEffectiveLayer(ca.Layer, a.Layer)
			ma = childEffectiveMask(ca.Mask, a.Mask)
			if ca.Shape.Kind == ShapeChain {
				wx, wy, wa := composeChildPose(pxA, pyA, angA, float64(ca.OffsetX), float64(ca.OffsetY), float64(ca.Angle))
				chainA = ca.Shape.transformed(wx, wy, wa).Chain
				if chainA.Empty() {
					continue
				}
			} else {
				var ok bool
				ha, ok = childHullAt(ca, pxA, pyA, angA)
				if !ok {
					continue
				}
			}
		} else {
			la = effectiveLayer(a.Layer)
			ma = effectiveLayer(a.Mask)
			if bodyChainA != nil {
				chainA = bodyChainA
			} else if hasBodyHullA {
				ha = bodyHullA
			} else {
				continue
			}
		}

		for ib := range childrenB {
			var cb CompoundChild
			var lb, mb LayerMask
			var hb hull
			var chainB *Chain
			if isCompB {
				cb = childrenB[ib]
				if cb.Sensor || cb.Shape.Empty() {
					continue
				}
				lb = childEffectiveLayer(cb.Layer, b.Layer)
				mb = childEffectiveMask(cb.Mask, b.Mask)
				if (la&mb) == 0 || (lb&ma) == 0 {
					continue
				}
				if cb.Shape.Kind == ShapeChain {
					wx, wy, wa := composeChildPose(pxB, pyB, angB, float64(cb.OffsetX), float64(cb.OffsetY), float64(cb.Angle))
					chainB = cb.Shape.transformed(wx, wy, wa).Chain
					if chainB.Empty() {
						continue
					}
				} else {
					var ok bool
					hb, ok = childHullAt(cb, pxB, pyB, angB)
					if !ok {
						continue
					}
				}
			} else {
				lb = effectiveLayer(b.Layer)
				mb = effectiveLayer(b.Mask)
				if (la&mb) == 0 || (lb&ma) == 0 {
					continue
				}
				if bodyChainB != nil {
					chainB = bodyChainB
				} else if hasBodyHullB {
					hb = bodyHullB
				} else {
					continue
				}
			}

			first := len(out)
			switch {
			case chainA != nil && chainB != nil:
				continue
			case chainA != nil:
				var buf [8]hullManifold
				for _, m := range chainManifolds(chainA, &hb, buf[:0], speculativeDistance) {
					out = append(out, rigidManifoldFrom(m, a, b))
				}
			case chainB != nil:
				var buf [8]hullManifold
				for _, m := range chainManifolds(chainB, &ha, buf[:0], speculativeDistance) {
					m.nx, m.ny = -m.nx, -m.ny
					out = append(out, rigidManifoldFrom(m, a, b))
				}
			default:
				aMinX, aMinY, aMaxX, aMaxY := ha.bounds()
				bMinX, bMinY, bMaxX, bMaxY := hb.bounds()
				if aMaxX < bMinX || bMaxX < aMinX || aMaxY < bMinY || bMaxY < aMinY {
					continue
				}
				if m := collideHullsWithin(&ha, &hb, speculativeDistance); m.count > 0 {
					out = append(out, rigidManifoldFrom(m, a, b))
				}
			}
			for k := first; k < len(out); k++ {
				rm := &out[k]
				rm.childA = ia
				rm.childB = ib
				if isCompA {
					if ca.HasFriction && isFinite32(ca.Friction) {
						rm.hasFrictionA = true
						rm.frictionA = max(0, float64(ca.Friction))
					}
					if ca.HasRestitution && isFinite32(ca.Restitution) {
						rm.hasRestitutionA = true
						rm.restitutionA = max(0, float64(ca.Restitution))
					}
				}
				if isCompB {
					if cb.HasFriction && isFinite32(cb.Friction) {
						rm.hasFrictionB = true
						rm.frictionB = max(0, float64(cb.Friction))
					}
					if cb.HasRestitution && isFinite32(cb.Restitution) {
						rm.hasRestitutionB = true
						rm.restitutionB = max(0, float64(cb.Restitution))
					}
				}
			}
		}
	}
	return out
}

// rigidSensorOverlaps reports whether any sensor fixture of sensorBody overlaps
// any qualifying fixture of visitorBody (non-sensor solid fixtures always, plus
// sensor fixtures when sensorBody.DetectSensors is true), respecting per-child
// layers and masks.
func rigidSensorOverlaps(sensorBody, visitorBody *RigidBody) bool {
	if sensorBody == nil || visitorBody == nil {
		return false
	}
	allowVisitorSensors := sensorBody.DetectSensors
	if !allowVisitorSensors && visitorBody.Sensor {
		return false
	}
	if !sensorBody.hasAnySensor() {
		return false
	}
	if !visitorBody.hasAnySolid() && !(allowVisitorSensors && visitorBody.hasAnySensor()) {
		return false
	}
	if sensorBody.Shape.Kind != ShapeCompound && visitorBody.Shape.Kind != ShapeCompound {
		if !CanCollideRigid(sensorBody, visitorBody) {
			return false
		}
		var buf [4]rigidManifold
		return len(collideRigidPair(sensorBody, visitorBody, buf[:0])) > 0
	}

	var singleS, singleV [1]CompoundChild
	var childrenS, childrenV []CompoundChild
	var pxS, pyS, angS, pxV, pyV, angV float64
	isCompS := sensorBody.Shape.Kind == ShapeCompound
	isCompV := visitorBody.Shape.Kind == ShapeCompound
	if isCompS {
		var ok bool
		childrenS, pxS, pyS, angS, ok = sensorBody.rigidCompoundChildren()
		if !ok {
			return false
		}
	} else {
		childrenS = singleS[:]
	}
	if isCompV {
		var ok bool
		childrenV, pxV, pyV, angV, ok = visitorBody.rigidCompoundChildren()
		if !ok {
			return false
		}
	} else {
		childrenV = singleV[:]
	}

	for is := range childrenS {
		var ls, ms LayerMask
		var wsS Shape
		if isCompS {
			cs := childrenS[is]
			if (!sensorBody.Sensor && !cs.Sensor) || cs.Shape.Empty() {
				continue
			}
			ls = childEffectiveLayer(cs.Layer, sensorBody.Layer)
			ms = childEffectiveMask(cs.Mask, sensorBody.Mask)
			wsS = cs.WorldShape(float32(pxS), float32(pyS), float32(angS))
		} else {
			ls = effectiveLayer(sensorBody.Layer)
			ms = effectiveLayer(sensorBody.Mask)
			wsS = sensorBody.WorldShape()
		}
		if wsS.Empty() {
			continue
		}
		for iv := range childrenV {
			var lv, mv LayerMask
			var wsV Shape
			if isCompV {
				cv := childrenV[iv]
				if (!allowVisitorSensors && (visitorBody.Sensor || cv.Sensor)) || cv.Shape.Empty() {
					continue
				}
				lv = childEffectiveLayer(cv.Layer, visitorBody.Layer)
				mv = childEffectiveMask(cv.Mask, visitorBody.Mask)
				if (ls&mv) == 0 || (lv&ms) == 0 {
					continue
				}
				wsV = cv.WorldShape(float32(pxV), float32(pyV), float32(angV))
			} else {
				lv = effectiveLayer(visitorBody.Layer)
				mv = effectiveLayer(visitorBody.Mask)
				if (ls&mv) == 0 || (lv&ms) == 0 {
					continue
				}
				wsV = visitorBody.WorldShape()
			}
			if !wsV.Empty() && TestShapes(wsS, wsV).Hit {
				return true
			}
		}
	}
	return false
}

package spawn

import (
	"math"

	"github.com/nsgo-dev/nsgo-game/internal/detmath"
	"github.com/nsgo-dev/nsgo-game/pkg/random"
)

// RingPosition chooses a deterministic point on a circle around target that lies outside view:
// its radius is the distance from target to view's farthest corner plus margin, so a margin
// above 0 keeps the point off view's edge. A negative margin counts as 0. It draws one value from s.
func RingPosition(s *random.Stream, target Vec2, view Rect, margin float64) Vec2 {
	if margin < 0 {
		margin = 0
	}
	far := math.Max(math.Abs(view.Min.X-target.X), math.Abs(view.Max.X-target.X))
	farY := math.Max(math.Abs(view.Min.Y-target.Y), math.Abs(view.Max.Y-target.Y))
	r := detmath.Hypot(far, farY) + margin
	a := s.Range(0, 2*math.Pi)
	return Vec2{
		X: detmath.MulAdd64(detmath.Cos(a), r, target.X),
		Y: detmath.MulAdd64(detmath.Sin(a), r, target.Y),
	}
}

// RectEdgePosition chooses a deterministic point on the perimeter of rect expanded by margin.
// edge restricts placement to "top" (Min.Y - margin), "bottom" (Max.Y + margin),
// "left" (Min.X - margin), or "right" (Max.X + margin); "" or "any" picks uniformly by
// perimeter length. A negative margin counts as 0. It draws one value from s.
func RectEdgePosition(s *random.Stream, rect Rect, margin float64, edge string) Vec2 {
	if !(margin > 0) || math.IsInf(margin, 0) {
		margin = 0
	}
	minX, maxX := rect.Min.X, rect.Max.X
	if minX > maxX {
		minX, maxX = maxX, minX
	}
	minY, maxY := rect.Min.Y, rect.Max.Y
	if minY > maxY {
		minY, maxY = maxY, minY
	}
	minX -= margin
	maxX += margin
	minY -= margin
	maxY += margin

	switch edge {
	case "top":
		return Vec2{X: s.Range(minX, maxX), Y: minY}
	case "bottom":
		return Vec2{X: s.Range(minX, maxX), Y: maxY}
	case "left":
		return Vec2{X: minX, Y: s.Range(minY, maxY)}
	case "right":
		return Vec2{X: maxX, Y: s.Range(minY, maxY)}
	default:
		w := maxX - minX
		h := maxY - minY
		e1 := w
		e2 := e1 + h
		e3 := e2 + w
		perim := e3 + h
		d := s.Range(0, perim)
		switch {
		case d < e1:
			return Vec2{X: minX + d, Y: minY}
		case d < e2:
			return Vec2{X: maxX, Y: minY + (d - e1)}
		case d < e3:
			return Vec2{X: maxX - (d - e2), Y: maxY}
		default:
			return Vec2{X: minX, Y: maxY - (d - e3)}
		}
	}
}

func (d *Director) resolvePosition(at *SpawnAt, ringRadius float64, spawnIndex int, view Rect, target Vec2) (Vec2, string) {
	if at == nil {
		return RingPosition(d.stream, target, view, ringRadius), ""
	}
	switch at.Kind {
	case ShapeRing:
		return RingPosition(d.stream, target, view, at.Margin), ""
	case ShapePoint:
		var base Vec2
		if at.Name != "" {
			base = d.doc.Points[at.Name]
		} else if at.Point != nil {
			base = *at.Point
		}
		if at.Step != nil && spawnIndex != 0 {
			k := float64(spawnIndex)
			base.X = detmath.MulAdd64(k, at.Step.X, base.X)
			base.Y = detmath.MulAdd64(k, at.Step.Y, base.Y)
		}
		return base, at.Name
	case ShapePath:
		if pts := d.doc.Paths[at.Name]; len(pts) > 0 {
			return pts[0], at.Name
		}
		return Vec2{}, at.Name
	case ShapeRectEdge:
		r := view
		if at.Rect != nil {
			r = *at.Rect
		}
		return RectEdgePosition(d.stream, r, at.Margin, at.Edge), ""
	default:
		return RingPosition(d.stream, target, view, ringRadius), ""
	}
}

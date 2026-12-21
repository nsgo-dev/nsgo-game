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

// resolvePosition places the spawnIndex-th spawn of a group or curve and returns its position, the named point or path it used, and the path's waypoints for kind "path".
func (d *Director) resolvePosition(at *SpawnAt, ringRadius float64, spawnIndex int, view Rect, target Vec2) (Vec2, string, []Vec2) {
	if at == nil {
		return RingPosition(d.stream, target, view, ringRadius), "", nil
	}
	switch at.Kind {
	case ShapeRing:
		return RingPosition(d.stream, target, view, at.Margin), "", nil
	case ShapePoint:
		if len(at.Names) > 0 {
			name := d.pickName(at, spawnIndex)
			return d.doc.Points[name], name, nil
		}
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
		return base, at.Name, nil
	case ShapePath:
		name := at.Name
		if len(at.Names) > 0 {
			name = d.pickName(at, spawnIndex)
		}
		pts := d.doc.Paths[name]
		if len(pts) == 0 {
			return Vec2{}, name, nil
		}
		// The full slice expression keeps an append by the game from writing into the director's copy.
		return pts[0], name, pts[:len(pts):len(pts)]
	case ShapeRectEdge:
		r := view
		if at.Rect != nil {
			r = *at.Rect
		}
		return RectEdgePosition(d.stream, r, at.Margin, at.Edge), "", nil
	default:
		return RingPosition(d.stream, target, view, ringRadius), "", nil
	}
}

// pickName chooses the entry of at.Names for the spawnIndex-th spawn: in turn for PickCycle, or one draw from the director's stream for PickRandom.
func (d *Director) pickName(at *SpawnAt, spawnIndex int) string {
	if at.Pick == PickRandom {
		return at.Names[d.stream.Intn(len(at.Names))]
	}
	return at.Names[spawnIndex%len(at.Names)]
}

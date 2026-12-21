package cards

import (
	"math"

	"github.com/nsgo-dev/nsgo-game/pkg/math2d"
)

// Pose places a card: Pos is its center in board coordinates and Rot its rotation in radians around that center, turning from +X toward +Y (clockwise on NSGo's Y-down canvas).
type Pose struct {
	Pos math2d.Vec2
	Rot float32
}

// Lerp returns the pose t of the way from p to q, interpolating the center and the rotation linearly.
func (p Pose) Lerp(q Pose, t float32) Pose {
	return Pose{Pos: p.Pos.Lerp(q.Pos, t), Rot: p.Rot + (q.Rot-p.Rot)*t}
}

// Layout arranges the cards of a slot inside the slot's rectangle. Fan, Stack and Grid implement it; a game may supply its own.
type Layout interface {
	// Arrange appends the poses of n cards of size card laid out in area to dst, first card first, and returns the extended slice. It must append exactly n poses (none for n <= 0) and depend only on its arguments.
	Arrange(area math2d.Rect, card math2d.Vec2, n int, dst []Pose) []Pose
	// InsertIndex returns where, in [0, n], a card dropped with its center at p goes among the n cards already laid out in area.
	InsertIndex(area math2d.Rect, card math2d.Vec2, n int, p math2d.Vec2) int
}

// Fan lays a hand out in a row centered in the slot, tilting and dropping the cards toward its ends as a hand held in a fan.
//
// Cards sit Spacing apart, closer when the row would not fit the slot's width. A card's tilt and drop grow with its distance from the middle relative to half the room the slot has, so a full-width hand reaches ±Arc/2 at its ends and a short hand stays nearly flat.
//
// The hand keeps its cards' rotated corners inside the slot: the room for the cards' centers leaves space for a card's bounding box at any tilt up to Arc/2, the drop is cut to the height the slot has left over the tallest tilted card, and the row is centered vertically on what it actually drops. A slot narrower or shorter than a tilted card cannot hold one, so there the cards sit upright at the slot's center or keep no drop.
type Fan struct {
	// Spacing is the distance in points between neighboring cards' centers; 0 uses 60% of the card's width.
	Spacing float32
	// Arc is the rotation in degrees from the leftmost to the rightmost card of a full-width hand; 0 keeps every card upright.
	Arc float32
	// Sag is how many points the end cards of a full-width hand sit below the middle one (negative raises them), cut to the height the slot leaves over a tilted card.
	Sag float32
}

// fanGeometry returns the center-to-center step, the half width the cards' centers can use and the end cards' tilt in radians. The half width leaves room on each side for a card's bounding box at any tilt up to the end cards' one.
func (f Fan) fanGeometry(area math2d.Rect, card math2d.Vec2, n int) (step, half, tilt float32) {
	tilt = f.Arc / 2 * math.Pi / 180
	step = f.Spacing
	if step <= 0 {
		step = card.X * 0.6
	}
	hx, _ := tiltedHalfExtents(card, tilt)
	half = max(area.W/2-hx, 0)
	if n > 1 && step*float32(n-1)/2 > half {
		step = 2 * half / float32(n-1)
	}
	return step, half, tilt
}

// Arrange implements Layout.
func (f Fan) Arrange(area math2d.Rect, card math2d.Vec2, n int, dst []Pose) []Pose {
	if n <= 0 {
		return dst
	}
	step, half, tilt := f.fanGeometry(area, card, n)
	// The drop is capped by what the slot's height leaves over the tallest tilted card, keeping its sign.
	_, hy := tiltedHalfExtents(card, tilt)
	room := max(area.H-2*hy, 0)
	sag := max(min(f.Sag, room), -room)
	// end is how far, relative to half, the end cards sit from the middle; centering the row on the drop it reaches keeps both the middle and the end cards inside.
	var end float32
	if half > 0 {
		end = min(step*float32(n-1)/2/half, 1)
	}
	c := area.Center()
	y0 := c.Y - sag*end*end/2
	for i := range n {
		off := (float32(i) - float32(n-1)/2) * step
		var u float32
		if half > 0 {
			u = off / half
		}
		dst = append(dst, Pose{Pos: math2d.Vec2{X: c.X + off, Y: y0 + sag*u*u}, Rot: u * tilt})
	}
	return dst
}

// InsertIndex implements Layout: the place in the row, once it holds n+1 cards, nearest to p horizontally.
func (f Fan) InsertIndex(area math2d.Rect, card math2d.Vec2, n int, p math2d.Vec2) int {
	if n <= 0 {
		return 0
	}
	step, _, _ := f.fanGeometry(area, card, n+1)
	if step <= 0 {
		return n
	}
	pos := (p.X-area.Center().X)/step + float32(n)/2
	return clampIndex(roundHalfUp(pos), n)
}

// Stack piles cards from a corner of the slot, each Offset from the one below it: a small offset makes a deck, a card-height fraction makes a pile whose cards all show, as a solitaire column.
//
// The first card sits against the slot's left edge, or its right edge when Offset.X is negative, and against its top edge, or its bottom edge when Offset.Y is negative, so the pile grows into the slot whichever way it points and stays inside it while it fits.
type Stack struct {
	// Offset moves each card from the one before it, in points.
	Offset math2d.Vec2
	// Depth caps how many distinct offsets show: cards past the first Depth sit where the Depth-th does, so a tall deck keeps its footprint. 0 means no cap.
	Depth int
}

// Arrange implements Layout.
func (s Stack) Arrange(area math2d.Rect, card math2d.Vec2, n int, dst []Pose) []Pose {
	base := math2d.Vec2{X: area.X + card.X/2, Y: area.Y + card.Y/2}
	if s.Offset.X < 0 {
		base.X = area.X + area.W - card.X/2
	}
	if s.Offset.Y < 0 {
		base.Y = area.Y + area.H - card.Y/2
	}
	for i := range max(n, 0) {
		k := i
		if s.Depth > 0 {
			k = min(k, s.Depth-1)
		}
		dst = append(dst, Pose{Pos: base.Add(s.Offset.Scale(float32(k)))})
	}
	return dst
}

// InsertIndex implements Layout: a stack only grows on top.
func (s Stack) InsertIndex(_ math2d.Rect, _ math2d.Vec2, n int, _ math2d.Vec2) int {
	return max(n, 0)
}

// Grid lays cards out in rows from the slot's top-left corner, left to right and then top to bottom, as a board of cells or an inventory.
type Grid struct {
	// Columns is how many cards fill a row; 0 fits as many as the slot's width holds (at least one).
	Columns int
	// Gap is the space in points between neighboring cards, across (X) and down (Y).
	Gap math2d.Vec2
}

func (g Grid) columns(area math2d.Rect, card math2d.Vec2) int {
	if g.Columns > 0 {
		return g.Columns
	}
	cell := card.X + g.Gap.X
	if cell <= 0 {
		return 1
	}
	return max(floorClamp((area.W+g.Gap.X)/cell, math.MaxInt32), 1)
}

// Arrange implements Layout.
func (g Grid) Arrange(area math2d.Rect, card math2d.Vec2, n int, dst []Pose) []Pose {
	cols := g.columns(area, card)
	for i := range max(n, 0) {
		col, row := i%cols, i/cols
		dst = append(dst, Pose{Pos: math2d.Vec2{
			X: area.X + card.X/2 + float32(col)*(card.X+g.Gap.X),
			Y: area.Y + card.Y/2 + float32(row)*(card.Y+g.Gap.Y),
		}})
	}
	return dst
}

// InsertIndex implements Layout: the cell under p, kept within the n+1 cells the slot then fills.
func (g Grid) InsertIndex(area math2d.Rect, card math2d.Vec2, n int, p math2d.Vec2) int {
	if n <= 0 {
		return 0
	}
	cols := g.columns(area, card)
	col, row := 0, 0
	if w := card.X + g.Gap.X; w > 0 {
		col = min(floorClamp((p.X-area.X)/w, cols-1), cols-1)
	}
	if h := card.Y + g.Gap.Y; h > 0 {
		row = floorClamp((p.Y-area.Y)/h, n)
	}
	if row > 0 && cols > n {
		return n
	}
	return clampIndex(row*cols+col, n)
}

// Bounds returns the smallest rectangle holding every card l lays out when n cards of size card are arranged in area, each card's rotation included, or the zero Rect for n <= 0. A tool can use it to size a slot or to check that a layout keeps its cards inside the slot.
func Bounds(l Layout, area math2d.Rect, card math2d.Vec2, n int) math2d.Rect {
	poses := l.Arrange(area, card, n, nil)
	if len(poses) == 0 {
		return math2d.Rect{}
	}
	lo := math2d.Vec2{X: float32(math.Inf(1)), Y: float32(math.Inf(1))}
	hi := math2d.Vec2{X: float32(math.Inf(-1)), Y: float32(math.Inf(-1))}
	for _, p := range poses {
		hx, hy := rotatedHalfExtents(card, p.Rot)
		lo = math2d.Vec2{X: min(lo.X, p.Pos.X-hx), Y: min(lo.Y, p.Pos.Y-hy)}
		hi = math2d.Vec2{X: max(hi.X, p.Pos.X+hx), Y: max(hi.Y, p.Pos.Y+hy)}
	}
	return math2d.Rect{X: lo.X, Y: lo.Y, W: hi.X - lo.X, H: hi.Y - lo.Y}
}

// rotatedHalfExtents returns the half width and half height of the bounding box of a card of size card turned by rot radians around its center.
func rotatedHalfExtents(card math2d.Vec2, rot float32) (hx, hy float32) {
	w, h := math.Abs(float64(card.X)), math.Abs(float64(card.Y))
	c, s := math.Abs(math.Cos(float64(rot))), math.Abs(math.Sin(float64(rot)))
	return float32((w*c + h*s) / 2), float32((w*s + h*c) / 2)
}

// tiltedHalfExtents returns the largest half width and half height the bounding box of a card of size card reaches at any rotation within ±tilt radians. Each grows with the rotation until the card's diagonal lies along its axis, so past that angle it is half the diagonal.
func tiltedHalfExtents(card math2d.Vec2, tilt float32) (hx, hy float32) {
	w, h := math.Abs(float64(card.X)), math.Abs(float64(card.Y))
	t := math.Abs(float64(tilt))
	diag := float32(math.Hypot(w, h) / 2)
	hx, hy = diag, diag
	if t < math.Atan2(h, w) {
		hx = float32((w*math.Cos(t) + h*math.Sin(t)) / 2)
	}
	if t < math.Atan2(w, h) {
		hy = float32((w*math.Sin(t) + h*math.Cos(t)) / 2)
	}
	return hx, hy
}

func roundHalfUp(v float32) int {
	if v != v {
		return 0
	}
	f := math.Floor(float64(v) + 0.5)
	if f > math.MaxInt32 {
		return math.MaxInt32
	}
	if f < math.MinInt32 {
		return math.MinInt32
	}
	return int(f)
}

// floorClamp returns v rounded down and kept within [0, hi], NaN giving 0. Converting a NaN, infinite or out-of-range float to int is implementation-defined in Go, so the clamp happens before the conversion.
func floorClamp(v float32, hi int) int {
	f := math.Floor(float64(v))
	switch {
	case f != f || f <= 0:
		return 0
	case f >= float64(hi):
		return hi
	}
	return int(f)
}

func clampIndex(i, n int) int { return min(max(i, 0), n) }

package main

import (
	"math"

	"github.com/nsgo-dev/nsgo-game/pkg/match3"
	"github.com/nsgo-dev/nsgo/core"
)

const (
	// hudReserve and barReserve are the heights the native controls cover at the top and bottom of the board view, which the board stays clear of.
	hudReserve = 124
	barReserve = 76
	// boardMargin is the least space beside the board.
	boardMargin = 12
	// maxCell is the largest a cell is drawn, in points.
	maxCell = 64
)

// The board's colors.
var (
	colorBackground = core.RGB(0x1a1033)
	colorTile       = core.RGB(0x2a1d4f)
	colorTileAlt    = core.RGB(0x312259)
	colorJelly      = core.RGBA(0xf472b6, 0.55)
	colorIce        = core.RGBA(0xbae6fd, 0.55)
	colorIceEdge    = core.RGB(0xe0f2fe)
	colorCrate      = core.RGB(0x92400e)
	colorCrateEdge  = core.RGB(0xfbbf24)
	colorChain      = core.RGB(0x94a3b8)
	colorCursor     = core.RGB(0xfef08a)
	colorSelected   = core.RGB(0xffffff)
	colorBurst      = core.RGB(0xfffbeb)
)

// gemColors are the colors of a level's gems, by color ID less one; each also has its own shape, so gems differ without color.
var gemColors = []core.Color{
	core.RGB(0xef4444), // ruby: circle
	core.RGB(0xf59e0b), // amber: diamond
	core.RGB(0x22c55e), // emerald: square
	core.RGB(0x3b82f6), // sapphire: triangle
	core.RGB(0xa855f7), // amethyst: hexagon
	core.RGB(0xf8fafc), // pearl: star
}

// boardLayout places a board's cells in its view: the top left corner of cell (0, 0) and the size of a cell.
type boardLayout struct {
	x, y, cell float32
}

// layoutFor centers a w by h board in a view of size, in the space between the native controls, with square cells as large as fit up to maxCell.
func layoutFor(size core.Size, w, h int) boardLayout {
	vw, vh := float32(size.Width), float32(size.Height)
	cell := min((vw-2*boardMargin)/float32(w), (vh-hudReserve-barReserve)/float32(h), maxCell)
	cell = max(cell, 1)
	return boardLayout{
		x:    (vw - cell*float32(w)) / 2,
		y:    hudReserve + (vh-hudReserve-barReserve-cell*float32(h))/2,
		cell: cell,
	}
}

// cellAt returns the cell under the view point p, if it is on the board.
func (l boardLayout) cellAt(p core.Point, w, h int) (match3.Point, bool) {
	if l.cell <= 0 {
		return match3.Point{}, false
	}
	fx, fy := (float32(p.X)-l.x)/l.cell, (float32(p.Y)-l.y)/l.cell
	if fx < 0 || fy < 0 || fx >= float32(w) || fy >= float32(h) {
		return match3.Point{}, false
	}
	return match3.Point{X: int(fx), Y: int(fy)}, true
}

// center returns the view position of the middle of cell c.
func (l boardLayout) center(c match3.Point) core.Point {
	return core.Point{X: core.Points(l.x + (float32(c.X)+0.5)*l.cell), Y: core.Points(l.y + (float32(c.Y)+0.5)*l.cell)}
}

// draw paints the board into a view of size: the tiles, jelly under them, the gems where the animation has them, the blockers over them, and the cursor, selection and hint.
func (g *gemGame) draw(d *core.Drawing, size core.Size) {
	frame := g.frame.Get() // redraws on every frame the loop draws
	w, h := float32(size.Width), float32(size.Height)
	d.SetFillColor(colorBackground).FillRect(0, 0, w, h)
	if g.play == nil {
		return
	}
	b := g.play.board
	bw, bh := b.Width(), b.Height()
	l := layoutFor(size, bw, bh)
	cells := b.Snapshot().Cells
	var offset []core.Point
	var scale []float32
	if g.anim != nil {
		cells, offset, scale = g.anim.cells, g.anim.offset, g.anim.scale
	}
	pad := l.cell * 0.04
	for y := range bh {
		for x := range bw {
			c := cells[y*bw+x]
			if c.Hole {
				continue
			}
			px, py := l.x+float32(x)*l.cell, l.y+float32(y)*l.cell
			tile := colorTile
			if (x+y)%2 == 1 {
				tile = colorTileAlt
			}
			d.SetFillColor(tile).BeginPath().RoundRect(px+pad, py+pad, l.cell-2*pad, l.cell-2*pad, l.cell*0.12).Fill()
			if c.Jelly > 0 {
				d.SetFillColor(colorJelly).BeginPath().RoundRect(px+pad*2, py+pad*2, l.cell-4*pad, l.cell-4*pad, l.cell*0.2).Fill()
			}
		}
	}
	// Gems draw clipped to the board's top edge, so new ones drop in from above it.
	d.Save().BeginPath().Rect(0, l.y, w, h-l.y).Clip()
	for y := range bh {
		for x := range bw {
			i := y*bw + x
			c := cells[i]
			if c.Hole || c.Piece.Empty() {
				continue
			}
			s := float32(1)
			var off core.Point
			if offset != nil {
				off, s = offset[i], scale[i]
			}
			cx := l.x + (float32(x)+0.5+float32(off.X))*l.cell
			cy := l.y + (float32(y)+0.5+float32(off.Y))*l.cell
			drawGem(d, c.Piece, cx, cy, l.cell*0.38*s)
		}
	}
	d.Restore()
	for y := range bh {
		for x := range bw {
			c := cells[y*bw+x]
			if c.Blocker.HP > 0 {
				drawBlocker(d, c.Blocker, l.x+float32(x)*l.cell, l.y+float32(y)*l.cell, l.cell)
			}
		}
	}
	if g.anim != nil {
		for _, p := range g.anim.bursts {
			cx, cy := l.x+(float32(p.X)+0.5)*l.cell, l.y+(float32(p.Y)+0.5)*l.cell
			r := l.cell * (0.2 + 0.5*g.anim.popping)
			d.SetAlpha(1-g.anim.popping).SetStrokeColor(colorBurst).SetLineWidth(max(l.cell*0.06, 1)).BeginPath().Ellipse(cx, cy, r, r).Stroke().SetAlpha(1)
		}
		return
	}
	pulse := 0.5 + 0.5*float32(math.Sin(float64(frame)*0.15))
	if g.hint != nil {
		for _, p := range []match3.Point{g.hint.A, g.hint.B} {
			g.outline(d, l, p, colorCursor, 0.25+0.55*pulse)
		}
	}
	if g.selected != nil {
		g.outline(d, l, *g.selected, colorSelected, 1)
	}
	if g.dialog.GetUntracked() == dialogNone {
		g.outline(d, l, g.cursor, colorCursor, 0.5)
	}
}

// outline strokes a rounded square around cell p.
func (g *gemGame) outline(d *core.Drawing, l boardLayout, p match3.Point, c core.Color, alpha float32) {
	px, py := l.x+float32(p.X)*l.cell, l.y+float32(p.Y)*l.cell
	inset := l.cell * 0.06
	d.SetAlpha(alpha).SetStrokeColor(c).SetLineWidth(max(l.cell*0.06, 1.5)).BeginPath().
		RoundRect(px+inset, py+inset, l.cell-2*inset, l.cell-2*inset, l.cell*0.14).Stroke().SetAlpha(1)
}

// drawGem paints piece p centered on cx, cy with radius r: its color's shape, and the special's mark over it.
func drawGem(d *core.Drawing, p match3.Piece, cx, cy, r float32) {
	if r <= 0 {
		return
	}
	if p.Special == match3.SpecialColor {
		// A color gem has no color of its own: a white orb ringed with every gem color.
		for i, c := range gemColors[:5] {
			a := float32(i) * 2 * math.Pi / 5
			d.SetFillColor(c).BeginPath().Ellipse(cx+r*0.62*cos(a), cy+r*0.62*sin(a), r*0.3, r*0.3).Fill()
		}
		d.SetFillColor(colorSelected).BeginPath().Ellipse(cx, cy, r*0.45, r*0.45).Fill()
		return
	}
	col := colorSelected
	if p.Color >= 1 && p.Color <= len(gemColors) {
		col = gemColors[p.Color-1]
	}
	d.SetFillColor(col)
	shapePath(d, p.Color, cx, cy, r)
	d.Fill()
	d.SetAlpha(0.35).SetFillColor(colorSelected).BeginPath().Ellipse(cx-r*0.3, cy-r*0.35, r*0.22, r*0.16).Fill().SetAlpha(1)
	switch p.Special {
	case match3.SpecialLineH, match3.SpecialLineV:
		d.SetStrokeColor(colorSelected).SetLineWidth(max(r*0.16, 1))
		for _, k := range []float32{-0.35, 0, 0.35} {
			d.BeginPath()
			if p.Special == match3.SpecialLineH {
				d.MoveTo(cx-r*0.7, cy+r*k).LineTo(cx+r*0.7, cy+r*k)
			} else {
				d.MoveTo(cx+r*k, cy-r*0.7).LineTo(cx+r*k, cy+r*0.7)
			}
			d.Stroke()
		}
	case match3.SpecialArea:
		d.SetStrokeColor(colorSelected).SetLineWidth(max(r*0.18, 1)).BeginPath().Ellipse(cx, cy, r*1.05, r*1.05).Stroke()
		d.SetFillColor(colorSelected).BeginPath().Ellipse(cx, cy, r*0.25, r*0.25).Fill()
	}
}

// shapePath starts a path of color's shape: a circle, diamond, square, triangle, hexagon or star.
func shapePath(d *core.Drawing, color int, cx, cy, r float32) {
	d.BeginPath()
	poly := func(n int, rot float32, radius func(int) float32) {
		for i := range n {
			a := rot + float32(i)*2*math.Pi/float32(n)
			x, y := cx+radius(i)*cos(a), cy+radius(i)*sin(a)
			if i == 0 {
				d.MoveTo(x, y)
			} else {
				d.LineTo(x, y)
			}
		}
		d.ClosePath()
	}
	full := func(int) float32 { return r }
	switch color {
	case 2:
		poly(4, -math.Pi/2, full)
	case 3:
		d.RoundRect(cx-r*0.82, cy-r*0.82, r*1.64, r*1.64, r*0.25)
	case 4:
		poly(3, -math.Pi/2, func(int) float32 { return r * 1.1 })
	case 5:
		poly(6, 0, full)
	case 6:
		poly(10, -math.Pi/2, func(i int) float32 {
			if i%2 == 1 {
				return r * 0.5
			}
			return r
		})
	default:
		d.Ellipse(cx, cy, r, r)
	}
}

// drawBlocker paints a blocker over the cell at px, py: ice as a frosted pane, a crate as planks, a chain as crossed links. A blocker with more than one hit left shows a mark per extra hit.
func drawBlocker(d *core.Drawing, b match3.Blocker, px, py, cell float32) {
	pad := cell * 0.06
	x, y, s := px+pad, py+pad, cell-2*pad
	switch b.Kind {
	case match3.BlockerIce:
		d.SetFillColor(colorIce).BeginPath().RoundRect(x, y, s, s, cell*0.12).Fill()
		d.SetStrokeColor(colorIceEdge).SetLineWidth(max(cell*0.04, 1)).BeginPath().RoundRect(x, y, s, s, cell*0.12).Stroke()
	case match3.BlockerCrate:
		d.SetFillColor(colorCrate).BeginPath().RoundRect(x, y, s, s, cell*0.08).Fill()
		d.SetStrokeColor(colorCrateEdge).SetLineWidth(max(cell*0.05, 1)).BeginPath().
			MoveTo(x, y).LineTo(x+s, y+s).MoveTo(x+s, y).LineTo(x, y+s).Stroke().
			BeginPath().RoundRect(x, y, s, s, cell*0.08).Stroke()
	case match3.BlockerChain:
		d.SetStrokeColor(colorChain).SetLineWidth(max(cell*0.07, 1)).BeginPath().
			MoveTo(x, y).LineTo(x+s, y+s).MoveTo(x+s, y).LineTo(x, y+s).Stroke()
	}
	for i := range b.HP - 1 {
		d.SetFillColor(colorSelected).BeginPath().Ellipse(x+s-cell*0.12-float32(i)*cell*0.14, y+cell*0.12, cell*0.05, cell*0.05).Fill()
	}
}

func cos(a float32) float32 { return float32(math.Cos(float64(a))) }
func sin(a float32) float32 { return float32(math.Sin(float64(a))) }

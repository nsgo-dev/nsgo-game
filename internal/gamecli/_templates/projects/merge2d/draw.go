package main

import (
	"fmt"
	"math"

	"github.com/nsgo-dev/nsgo-game/pkg/mergegame"
	"github.com/nsgo-dev/nsgo/core"
)

const (
	// boardMargin is the least space beside the board in its view.
	boardMargin = 8
	// maxCell is the largest a cell is drawn, in points.
	maxCell = 96
)

// The board's colors.
var (
	colorBackground = core.RGB(0x16241a)
	colorTile       = core.RGB(0x24382a)
	colorTileAlt    = core.RGB(0x2a4130)
	colorLocked     = core.RGB(0x111a14)
	colorLockedText = core.RGB(0x6b8f73)
	colorCursor     = core.RGB(0xfde68a)
	colorHeld       = core.RGB(0xffffff)
	colorMark       = core.RGB(0xffffff)
	colorShade      = core.RGBA(0x000000, 0.35)
)

// chainColors are the colors of the chains, in data/chains.yaml's order: flowers, bread, tea, and the two generators' chains.
var chainColors = []core.Color{
	core.RGB(0xec4899),
	core.RGB(0xf59e0b),
	core.RGB(0x22c55e),
	core.RGB(0xa16207),
	core.RGB(0x64748b),
	core.RGB(0x3b82f6),
}

// boardLayout places a board's cells in its view: the top left corner of cell (0, 0) and the size of a cell.
type boardLayout struct {
	x, y, cell float32
}

// layoutFor centers a w by h board in a view of size, with square cells as large as fit up to maxCell.
func layoutFor(size core.Size, w, h int) boardLayout {
	vw, vh := float32(size.Width), float32(size.Height)
	cell := max(min((vw-2*boardMargin)/float32(w), (vh-2*boardMargin)/float32(h), maxCell), 1)
	return boardLayout{x: (vw - cell*float32(w)) / 2, y: (vh - cell*float32(h)) / 2, cell: cell}
}

// cellAt returns the cell under the view point p, if it is on the board.
func (l boardLayout) cellAt(p core.Point, w, h int) (mergegame.Cell, bool) {
	fx, fy := (float32(p.X)-l.x)/l.cell, (float32(p.Y)-l.y)/l.cell
	if fx < 0 || fy < 0 || fx >= float32(w) || fy >= float32(h) {
		return mergegame.Cell{}, false
	}
	return mergegame.Cell{X: int(fx), Y: int(fy)}, true
}

// center returns the view position of the middle of cell c.
func (l boardLayout) center(c mergegame.Cell) core.Point {
	return core.Point{X: core.Points(l.x + (float32(c.X)+0.5)*l.cell), Y: core.Points(l.y + (float32(c.Y)+0.5)*l.cell)}
}

// draw paints the board into a view of size: the tiles, locked cells with the level that opens them, the items, the generators' charges, the cursor and the item held by a finger, the mouse or the cursor.
func (g *marketGame) draw(d *core.Drawing, size core.Size) {
	_ = g.frame.Get() // redraws on every frame the loop draws
	w, h := float32(size.Width), float32(size.Height)
	d.SetFillColor(colorBackground).FillRect(0, 0, w, h)
	gd := g.garden
	b := gd.board
	l := layoutFor(size, b.Width(), b.Height())
	pad := l.cell * 0.04
	lockedAt := g.data.Levels.lockedAt()
	now := g.now()
	for y := range b.Height() {
		for x := range b.Width() {
			c := mergegame.Cell{X: x, Y: y}
			px, py := l.x+float32(x)*l.cell, l.y+float32(y)*l.cell
			if b.IsLocked(c) {
				d.SetFillColor(colorLocked).BeginPath().RoundRect(px+pad, py+pad, l.cell-2*pad, l.cell-2*pad, l.cell*0.12).Fill()
				d.SetFillColor(colorLockedText).SetTextAlign(core.TextAlignCenter).SetTextBaseline(core.BaselineMiddle).
					FillText(fmt.Sprintf("Lv %d", lockedAt[c]), px+l.cell/2, py+l.cell/2, core.Font{Size: core.Points(l.cell * 0.24), Weight: core.FontWeightSemibold})
				continue
			}
			tile := colorTile
			if (x+y)%2 == 1 {
				tile = colorTileAlt
			}
			d.SetFillColor(tile).BeginPath().RoundRect(px+pad, py+pad, l.cell-2*pad, l.cell-2*pad, l.cell*0.12).Fill()
		}
	}
	for y := range b.Height() {
		for x := range b.Width() {
			c := mergegame.Cell{X: x, Y: y}
			it := b.At(c)
			if it.IsZero() {
				continue
			}
			ctr := l.center(c)
			r := l.cell * 0.42
			if left, ok := g.pops[c]; ok {
				r *= 1 + 0.25*float32(left)/float32(popTime)
			}
			alpha := float32(1)
			if g.drag != nil && g.drag.moved && g.drag.from == c || g.held != nil && *g.held == c {
				alpha = 0.35
			}
			d.SetAlpha(alpha)
			g.drawItem(d, it, float32(ctr.X), float32(ctr.Y), r)
			if m, ok := gd.charges[c]; ok {
				drawCharges(d, m.Value(now), m.Max, float32(ctr.X), float32(ctr.Y), r)
			}
			d.SetAlpha(1)
		}
	}
	outline(d, l, g.cursor, colorCursor)
	if g.held != nil {
		outline(d, l, *g.held, colorHeld)
		ctr := l.center(g.cursor)
		g.drawItem(d, b.At(*g.held), float32(ctr.X), float32(ctr.Y)-l.cell*0.18, l.cell*0.42)
	}
	if g.drag != nil && g.drag.moved {
		g.drawItem(d, b.At(g.drag.from), float32(g.drag.at.X), float32(g.drag.at.Y), l.cell*0.48)
	}
}

// outline strokes a rounded square around cell c.
func outline(d *core.Drawing, l boardLayout, c mergegame.Cell, col core.Color) {
	px, py := l.x+float32(c.X)*l.cell, l.y+float32(c.Y)*l.cell
	inset := l.cell * 0.05
	d.SetStrokeColor(col).SetLineWidth(max(l.cell*0.06, 1.5)).BeginPath().
		RoundRect(px+inset, py+inset, l.cell-2*inset, l.cell-2*inset, l.cell*0.14).Stroke()
}

// drawItem paints it centered on cx, cy with radius r. A chain's items share its color and grow with their tier, which a star with one point more per tier and the tier's number tell apart; a generator is a rounded square.
func (g *marketGame) drawItem(d *core.Drawing, it mergegame.Item, cx, cy, r float32) {
	if it.IsZero() || r <= 0 {
		return
	}
	col := chainColors[g.data.chainIndex(it.Chain)%len(chainColors)]
	tier, tiers := g.data.tierIndex(it)
	font := core.Font{Size: core.Points(r * 0.62), Weight: core.FontWeightBold}
	if g.data.isGenerator(it) {
		s := r * (0.82 + 0.12*float32(tier))
		d.SetFillColor(col).BeginPath().RoundRect(cx-s, cy-s, 2*s, 2*s, s*0.3).Fill()
		d.SetFillColor(colorShade).BeginPath().RoundRect(cx-s*0.6, cy-s*0.2, s*1.2, s*0.8, s*0.16).Fill()
		d.SetFillColor(colorMark).SetTextAlign(core.TextAlignCenter).SetTextBaseline(core.BaselineMiddle).
			FillText(string([]rune(itemName(it))[0]), cx, cy-s*0.45, font)
		return
	}
	scale := 0.62 + 0.38*float32(tier)/float32(max(tiers-1, 1))
	rr := r * scale
	d.SetFillColor(col).BeginPath().Ellipse(cx, cy, rr, rr).Fill()
	points := tier + 3
	d.SetAlpha(0.3).SetFillColor(colorMark).BeginPath()
	for i := range 2 * points {
		rad := rr * 0.85
		if i%2 == 1 {
			rad = rr * 0.45
		}
		a := -math.Pi/2 + float64(i)*math.Pi/float64(points)
		x, y := cx+rad*float32(math.Cos(a)), cy+rad*float32(math.Sin(a))
		if i == 0 {
			d.MoveTo(x, y)
		} else {
			d.LineTo(x, y)
		}
	}
	d.ClosePath().Fill().SetAlpha(1)
	d.SetFillColor(colorMark).SetTextAlign(core.TextAlignCenter).SetTextBaseline(core.BaselineMiddle).
		FillText(fmt.Sprint(tier+1), cx, cy, font)
}

// drawCharges paints a generator's charges under it: the count left out of its maximum.
func drawCharges(d *core.Drawing, n, maxCharges int, cx, cy, r float32) {
	y := cy + r*0.55
	d.SetFillColor(colorMark).SetTextAlign(core.TextAlignCenter).SetTextBaseline(core.BaselineMiddle).
		FillText(fmt.Sprintf("%d/%d", n, maxCharges), cx, y, core.Font{Size: core.Points(r * 0.42), Weight: core.FontWeightSemibold})
}

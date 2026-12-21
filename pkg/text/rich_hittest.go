package text

import (
	"math"

	"github.com/nsgo-dev/nsgo/core"
)

type richBgRect struct {
	x, y, w, h float32
	color      core.Color
	unitIndex  int
}

type richLinkRect struct {
	linkIndex int
	line      int
	bounds    core.Bounds
}

type richGlyphCell struct {
	runeStart int
	runeEnd   int
	line      int
	bounds    core.Bounds
	rtl       bool
}

func nearCoord32(a, b float32) bool {
	return math.Abs(float64(a-b)) <= 1.0
}

func appendRichBgRect(dst *[]richBgRect, x, y, w, h float32, color core.Color, unitIndex int) {
	if color == 0 || color == core.Transparent || w <= 0 || h <= 0 {
		return
	}
	*dst = append(*dst, richBgRect{
		x:         x,
		y:         y,
		w:         w,
		h:         h,
		color:     color,
		unitIndex: unitIndex,
	})
}

func appendRichLinkRect(dst *[]richLinkRect, linkIdx, line int, vertical bool, x, y, w, h float32) {
	if linkIdx < 0 || w <= 0 || h <= 0 {
		return
	}
	if n := len(*dst); n > 0 {
		last := &(*dst)[n-1]
		if last.linkIndex == linkIdx && last.line == line {
			lx := float32(last.bounds.Origin.X)
			ly := float32(last.bounds.Origin.Y)
			lw := float32(last.bounds.Size.Width)
			lh := float32(last.bounds.Size.Height)
			if vertical {
				if nearCoord32(lx, x) && nearCoord32(lw, w) {
					lb := ly + lh
					if y <= lb+1.0 && y+h >= ly-1.0 {
						minY := min(ly, y)
						maxY := max(lb, y+h)
						last.bounds.Origin.Y = core.Points(minY)
						last.bounds.Size.Height = core.Points(maxY - minY)
						return
					}
				}
			} else if nearCoord32(ly, y) && nearCoord32(lh, h) {
				lr := lx + lw
				if x <= lr+1.0 && x+w >= lx-1.0 {
					minX := min(lx, x)
					maxX := max(lr, x+w)
					last.bounds.Origin.X = core.Points(minX)
					last.bounds.Size.Width = core.Points(maxX - minX)
					return
				}
			}
		}
	}
	*dst = append(*dst, richLinkRect{
		linkIndex: linkIdx,
		line:      line,
		bounds: core.Bounds{
			Origin: core.Point{X: core.Points(x), Y: core.Points(y)},
			Size:   core.Size{Width: core.Points(w), Height: core.Points(h)},
		},
	})
}

func drawRichBgRects(d *core.Drawing, rects []richBgRect, ox, oy, alpha float32, visibleLimit int) {
	if d == nil || len(rects) == 0 || alpha <= 0 {
		return
	}
	d.Save()
	if alpha < 1 {
		d.SetAlpha(alpha)
	}
	var curX, curY, curR, curH float32
	var curCol core.Color
	hasCur := false

	flush := func() {
		if !hasCur {
			return
		}
		if curR > curX && curH > 0 {
			d.SetFillColor(curCol).FillRect(ox+curX, oy+curY, curR-curX, curH)
		}
		hasCur = false
	}

	for _, r := range rects {
		if visibleLimit >= 0 && r.unitIndex >= 0 && r.unitIndex >= visibleLimit {
			continue
		}
		if hasCur && r.color == curCol && nearCoord32(r.y, curY) && nearCoord32(r.h, curH) && r.x <= curR+0.5 && r.x+r.w >= curX-0.5 {
			if r.x < curX {
				curX = r.x
			}
			if r.x+r.w > curR {
				curR = r.x + r.w
			}
			continue
		}
		flush()
		curX = r.x
		curY = r.y
		curR = r.x + r.w
		curH = r.h
		curCol = r.color
		hasCur = true
	}
	flush()
	d.Restore()
}

// LinkBounds returns the layout-local bounding rectangle(s) of link index.
//
// A link that wraps across multiple lines or splits across bidirectional runs
// produces one rectangle per visual segment. Returns nil when index is out of
// range or the link has no laid-out geometry.
func (l RichLayout) LinkBounds(index int) []core.Bounds {
	if index < 0 || index >= len(l.Links) || len(l.linkRects) == 0 {
		return nil
	}
	var out []core.Bounds
	for _, r := range l.linkRects {
		if r.linkIndex == index {
			out = append(out, r.bounds)
		}
	}
	return out
}

// LinkAt returns the zero-based index into l.Links of the link containing
// layout-local point pos, or (-1, false) when no link covers pos.
func (l RichLayout) LinkAt(pos core.Point) (int, bool) {
	if !finite32(float32(pos.X)) || !finite32(float32(pos.Y)) {
		return -1, false
	}
	for _, r := range l.linkRects {
		if r.bounds.Contains(pos) {
			return r.linkIndex, true
		}
	}
	return -1, false
}

// GlyphAt returns the grapheme-aligned plain-text rune offset of the glyph
// cluster containing layout-local point pos, or (-1, false) when pos falls
// outside all laid-out glyphs.
func (l RichLayout) GlyphAt(pos core.Point) (int, bool) {
	if !finite32(float32(pos.X)) || !finite32(float32(pos.Y)) {
		return -1, false
	}
	for _, c := range l.glyphCells {
		if c.bounds.Contains(pos) {
			return c.runeStart, true
		}
	}
	return -1, false
}

// CaretAt returns the nearest grapheme-cluster boundary rune offset in
// [0, len([]rune(PlainText))] for layout-local point pos, suitable for drag
// text selection across wrapped lines, bidirectional runs, and tables.
func (l RichLayout) CaretAt(pos core.Point) int {
	if len(l.glyphCells) == 0 || !finite32(float32(pos.X)) || !finite32(float32(pos.Y)) {
		return 0
	}
	px, py := float32(pos.X), float32(pos.Y)
	if l.vertical {
		return l.caretAtVertical(px, py)
	}

	// Find vertical bounds of all cells to clamp above-first / below-last.
	minY := float32(l.glyphCells[0].bounds.Origin.Y)
	maxBottom := minY + float32(l.glyphCells[0].bounds.Size.Height)
	for _, c := range l.glyphCells[1:] {
		cy := float32(c.bounds.Origin.Y)
		cb := cy + float32(c.bounds.Size.Height)
		if cy < minY {
			minY = cy
		}
		if cb > maxBottom {
			maxBottom = cb
		}
	}
	if py < minY {
		return 0
	}
	if py >= maxBottom {
		return l.plainRuneCount
	}

	// Select cells whose vertical band contains py, or else the vertically closest row.
	var rowCells []richGlyphCell
	for _, c := range l.glyphCells {
		cy := float32(c.bounds.Origin.Y)
		cb := cy + float32(c.bounds.Size.Height)
		if py >= cy && py < cb {
			rowCells = append(rowCells, c)
		}
	}
	if len(rowCells) == 0 {
		bestDist := float32(math.Inf(1))
		bestY := float32(0)
		for _, c := range l.glyphCells {
			cy := float32(c.bounds.Origin.Y)
			ch := float32(c.bounds.Size.Height)
			midY := cy + ch/2
			dist := float32(math.Abs(float64(py - midY)))
			if dist < bestDist {
				bestDist = dist
				bestY = cy
			}
		}
		for _, c := range l.glyphCells {
			if nearCoord32(float32(c.bounds.Origin.Y), bestY) {
				rowCells = append(rowCells, c)
			}
		}
	}
	if len(rowCells) == 0 {
		return 0
	}

	// Pick the cell containing px, or the horizontally closest cell on the row.
	best := rowCells[0]
	bestDist := float32(math.Inf(1))
	for _, c := range rowCells {
		cx := float32(c.bounds.Origin.X)
		cr := cx + float32(c.bounds.Size.Width)
		if px >= cx && px < cr {
			mid := cx + float32(c.bounds.Size.Width)/2
			if c.rtl {
				if px >= mid {
					return c.runeStart
				}
				return c.runeEnd
			}
			if px < mid {
				return c.runeStart
			}
			return c.runeEnd
		}
		var dist float32
		if px < cx {
			dist = cx - px
		} else {
			dist = px - cr
		}
		if dist < bestDist {
			bestDist = dist
			best = c
		}
	}
	cx := float32(best.bounds.Origin.X)
	if px < cx {
		if best.rtl {
			return best.runeEnd
		}
		return best.runeStart
	}
	if best.rtl {
		return best.runeStart
	}
	return best.runeEnd
}

func (l RichLayout) caretAtVertical(px, py float32) int {
	// Columns run right-to-left (column 0 has the largest X).
	minX := float32(l.glyphCells[0].bounds.Origin.X)
	maxRight := minX + float32(l.glyphCells[0].bounds.Size.Width)
	for _, c := range l.glyphCells[1:] {
		cx := float32(c.bounds.Origin.X)
		cr := cx + float32(c.bounds.Size.Width)
		if cx < minX {
			minX = cx
		}
		if cr > maxRight {
			maxRight = cr
		}
	}
	if px > maxRight {
		return 0
	}
	if px < minX {
		return l.plainRuneCount
	}

	var colCells []richGlyphCell
	for _, c := range l.glyphCells {
		cx := float32(c.bounds.Origin.X)
		cr := cx + float32(c.bounds.Size.Width)
		if px >= cx && px < cr {
			colCells = append(colCells, c)
		}
	}
	if len(colCells) == 0 {
		bestDist := float32(math.Inf(1))
		bestX := float32(0)
		for _, c := range l.glyphCells {
			cx := float32(c.bounds.Origin.X)
			cw := float32(c.bounds.Size.Width)
			dist := float32(math.Abs(float64(px - (cx + cw*0.5))))
			if dist < bestDist {
				bestDist = dist
				bestX = cx
			}
		}
		for _, c := range l.glyphCells {
			if nearCoord32(float32(c.bounds.Origin.X), bestX) {
				colCells = append(colCells, c)
			}
		}
	}
	if len(colCells) == 0 {
		return 0
	}
	best := colCells[0]
	bestDist := float32(math.Inf(1))
	for _, c := range colCells {
		cy := float32(c.bounds.Origin.Y)
		cb := cy + float32(c.bounds.Size.Height)
		if py >= cy && py < cb {
			mid := cy + float32(c.bounds.Size.Height)*0.5
			if py < mid {
				return c.runeStart
			}
			return c.runeEnd
		}
		var dist float32
		if py < cy {
			dist = cy - py
		} else {
			dist = py - cb
		}
		if dist < bestDist {
			bestDist = dist
			best = c
		}
	}
	cy := float32(best.bounds.Origin.Y)
	if py < cy {
		return best.runeStart
	}
	return best.runeEnd
}

// SelectionBounds returns the layout-local highlight rectangles covering the
// plain-text rune range [start, end). Contiguous selected clusters on the same
// line are merged into one rectangle.
func (l RichLayout) SelectionBounds(start, end int) []core.Bounds {
	if start > end {
		start, end = end, start
	}
	if start == end || len(l.glyphCells) == 0 {
		return nil
	}
	var out []core.Bounds
	var outLines []int
	for _, c := range l.glyphCells {
		if c.runeEnd <= start || c.runeStart >= end {
			continue
		}
		b := c.bounds
		if b.Size.Width <= 0 || b.Size.Height <= 0 {
			continue
		}
		if n := len(out); n > 0 && outLines[n-1] == c.line {
			last := &out[n-1]
			lx := float32(last.Origin.X)
			ly := float32(last.Origin.Y)
			lw := float32(last.Size.Width)
			lh := float32(last.Size.Height)
			cx := float32(b.Origin.X)
			cy := float32(b.Origin.Y)
			cw := float32(b.Size.Width)
			ch := float32(b.Size.Height)
			if l.vertical {
				if nearCoord32(lx, cx) && nearCoord32(lw, cw) {
					lb := ly + lh
					cb := cy + ch
					if cy <= lb+1.0 && cb >= ly-1.0 {
						minY := min(ly, cy)
						maxY := max(lb, cb)
						last.Origin.Y = core.Points(minY)
						last.Size.Height = core.Points(maxY - minY)
						continue
					}
				}
			} else if nearCoord32(ly, cy) && nearCoord32(lh, ch) {
				lr := lx + lw
				cr := cx + cw
				if cx <= lr+1.0 && cr >= lx-1.0 {
					minX := min(lx, cx)
					maxX := max(lr, cr)
					last.Origin.X = core.Points(minX)
					last.Size.Width = core.Points(maxX - minX)
					continue
				}
			}
		}
		out = append(out, b)
		outLines = append(outLines, c.line)
	}
	return out
}
